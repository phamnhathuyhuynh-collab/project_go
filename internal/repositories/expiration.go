package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ExpirationRepository sépare le travail périodique des opérations HTTP.
type ExpirationRepository interface {
	ExpirationCandidates(context.Context, int) ([]int64, error)
	Expire(context.Context, int64) (bool, error)
}

// Cette lecture ne verrouille rien. Chaque expiration revérifie les conditions
// dans sa transaction, après acquisition du verrou du drop.
func (r *SQLOrderRepository) ExpirationCandidates(ctx context.Context, limit int) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id FROM orders
        WHERE status='reserved' AND reserved_at <= clock_timestamp() - ($1::bigint * interval '1 microsecond')
        ORDER BY reserved_at, id LIMIT $2`, r.reservationTTL.Microseconds(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Expire est idempotent : une seule transition reserved -> expired restitue le stock.
func (r *SQLOrderRepository) Expire(ctx context.Context, orderID int64) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var dropID, locked int64
	err = tx.QueryRowContext(ctx, `SELECT drop_id FROM orders WHERE id=$1`, orderID).Scan(&dropID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Même ordre de verrouillage que Reserve, Cancel et BeginPayment.
	if err := tx.QueryRowContext(ctx, `SELECT id FROM drops WHERE id=$1 FOR UPDATE`, dropID).Scan(&locked); err != nil {
		return false, fmt.Errorf("verrouiller le drop avant expiration : %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE orders SET status='expired'
        WHERE id=$1 AND status='reserved' AND reserved_at <= clock_timestamp() - ($2::bigint * interval '1 microsecond')`, orderID, r.reservationTTL.Microseconds())
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if count == 0 {
		return false, nil
	}
	result, err = tx.ExecContext(ctx, `UPDATE drops SET available_stock=available_stock+1, updated_at=clock_timestamp()
        WHERE id=$1 AND available_stock<initial_stock`, dropID)
	if err != nil {
		return false, err
	}
	count, err = result.RowsAffected()
	if err != nil {
		return false, err
	}
	if count != 1 {
		return false, errors.New("stock incohérent lors de l'expiration")
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
