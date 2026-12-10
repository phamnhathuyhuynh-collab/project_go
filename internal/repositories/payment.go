package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"dropzone/internal/models"
)

// PaymentRepository ne modifie pas l'interface utilisée par les anciennes commandes.
type PaymentRepository interface {
	BeginPayment(context.Context, int64, int64) (*models.Order, error)
	PendingPayments(context.Context, int) ([]int64, error)
	FinishPayment(context.Context, int64, bool) (bool, error)
}

// BeginPayment rend la demande durable avant la réponse HTTP 202.
func (r *SQLOrderRepository) BeginPayment(ctx context.Context, orderID, buyerID int64) (*models.Order, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var owner, dropID int64
	err = tx.QueryRowContext(ctx, `SELECT buyer_id, drop_id FROM orders WHERE id=$1`, orderID).Scan(&owner, &dropID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	if owner != buyerID {
		return nil, ErrOrderNotOwner
	}
	// Toujours drop puis commande, comme Reserve et Cancel.
	var locked int64
	if err = tx.QueryRowContext(ctx, `SELECT id FROM drops WHERE id=$1 FOR UPDATE`, dropID).Scan(&locked); err != nil {
		return nil, err
	}
	order, err := scanOrder(tx.QueryRowContext(ctx, `UPDATE orders SET status='payment_pending'
 WHERE id=$1 AND buyer_id=$2 AND status='reserved'
 AND reserved_at > clock_timestamp() - ($3::bigint * interval '1 microsecond')
 RETURNING `+orderColumns, orderID, buyerID, r.reservationTTL.Microseconds()))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrOrderNotReserved
	}
	if err != nil {
		return nil, fmt.Errorf("lancer le paiement : %w", err)
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return order, nil
}

func (r *SQLOrderRepository) PendingPayments(ctx context.Context, limit int) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id FROM orders WHERE status='payment_pending' ORDER BY id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// FinishPayment est idempotent : seul le premier passage depuis payment_pending
// modifie la commande et, en cas de refus, restitue la paire.
func (r *SQLOrderRepository) FinishPayment(ctx context.Context, orderID int64, accepted bool) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var dropID, locked int64
	err = tx.QueryRowContext(ctx, `SELECT drop_id FROM orders WHERE id=$1`, orderID).Scan(&dropID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrOrderNotFound
	}
	if err != nil {
		return false, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT id FROM drops WHERE id=$1 FOR UPDATE`, dropID).Scan(&locked); err != nil {
		return false, err
	}
	status := models.OrderPaymentFailed
	if accepted {
		status = models.OrderPaid
	}
	result, err := tx.ExecContext(ctx, `UPDATE orders SET status=$2, paid_at=CASE WHEN $2='paid' THEN clock_timestamp() ELSE NULL END
 WHERE id=$1 AND status='payment_pending'`, orderID, status)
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
	if !accepted {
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
			return false, errors.New("stock incohérent lors du refus du paiement")
		}
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
