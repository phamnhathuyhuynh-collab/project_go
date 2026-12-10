package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"dropzone/internal/models"
)

var (
	ErrOrderNotFound        = errors.New("commande introuvable")
	ErrOrderNotOwner        = errors.New("vous n'êtes pas propriétaire de cette commande")
	ErrOrderNotReserved     = errors.New("la commande n'est plus réservée")
	ErrOrderAlreadyExists   = errors.New("vous avez déjà une commande pour ce drop")
	ErrOrderDropUnavailable = errors.New("le drop n'est pas disponible")
)

type OrderRepository interface {
	FindByID(context.Context, int64) (*models.Order, error)
	Reserve(context.Context, int64, int64) (*models.Order, error)
	ListByBuyer(context.Context, int64, int, int) ([]models.Order, int64, error)
	Cancel(context.Context, int64, int64) (*models.Order, error)
}

type SQLOrderRepository struct {
	db             *sql.DB
	reservationTTL time.Duration
}

func NewOrderRepository(db *sql.DB) *SQLOrderRepository {
	return NewOrderRepositoryWithTTL(db, 5*time.Minute)
}

func NewOrderRepositoryWithTTL(db *sql.DB, ttl time.Duration) *SQLOrderRepository {
	return &SQLOrderRepository{db: db, reservationTTL: ttl}
}

const orderColumns = `id, drop_id, buyer_id, status, reserved_at, paid_at`

func scanOrder(row rowScanner) (*models.Order, error) {
	order := new(models.Order)
	err := row.Scan(&order.ID, &order.DropID, &order.BuyerID, &order.Status, &order.ReservedAt, &order.PaidAt)
	if err != nil {
		return nil, err
	}
	return order, nil
}

func (r *SQLOrderRepository) FindByID(ctx context.Context, id int64) (*models.Order, error) {
	order, err := scanOrder(r.db.QueryRowContext(ctx,
		`SELECT `+orderColumns+` FROM orders WHERE id = $1`, id))
	if err != nil {
		return nil, fmt.Errorf("rechercher la commande : %w", err)
	}
	return order, nil
}

// Reserve verrouille le drop avant de lire son stock. Le stock et la commande
// sont modifiés dans la même transaction, ou aucun des deux ne l'est.
func (r *SQLOrderRepository) Reserve(ctx context.Context, dropID, buyerID int64) (*models.Order, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("démarrer la réservation : %w", err)
	}
	defer tx.Rollback()

	var drop models.Drop
	err = tx.QueryRowContext(ctx, `SELECT available_stock, opens_at, closes_at
		FROM drops WHERE id = $1 FOR UPDATE`, dropID).
		Scan(&drop.AvailableStock, &drop.OpensAt, &drop.ClosesAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrDropNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("verrouiller le drop : %w", err)
	}

	// L'heure est lue après l'acquisition du verrou, pas avant l'attente.
	var now time.Time
	if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return nil, fmt.Errorf("lire l'heure de réservation : %w", err)
	}
	if drop.StatusAt(now) != models.DropLive {
		return nil, ErrOrderDropUnavailable
	}

	order, err := scanOrder(tx.QueryRowContext(ctx, `INSERT INTO orders
		(drop_id, buyer_id, status, reserved_at) VALUES ($1, $2, 'reserved', $3)
		ON CONFLICT (drop_id, buyer_id) DO NOTHING RETURNING `+orderColumns,
		dropID, buyerID, now))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrOrderAlreadyExists
	}
	if err != nil {
		return nil, fmt.Errorf("créer la commande : %w", err)
	}

	result, err := tx.ExecContext(ctx, `UPDATE drops SET available_stock = available_stock - 1,
		updated_at = $2 WHERE id = $1 AND available_stock > 0`, dropID, now)
	if err != nil {
		return nil, fmt.Errorf("réserver une paire : %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("vérifier le stock : %w", err)
	}
	if count != 1 {
		return nil, ErrOrderDropUnavailable
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("valider la réservation : %w", err)
	}
	return order, nil
}

func (r *SQLOrderRepository) ListByBuyer(ctx context.Context, buyerID int64, page, limit int) ([]models.Order, int64, error) {
	var total int64
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM orders WHERE buyer_id = $1`, buyerID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("compter les commandes : %w", err)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+orderColumns+` FROM orders WHERE buyer_id = $1
		ORDER BY reserved_at DESC, id DESC LIMIT $2 OFFSET $3`, buyerID, limit, (page-1)*limit)
	if err != nil {
		return nil, 0, fmt.Errorf("lister les commandes : %w", err)
	}
	defer rows.Close()
	orders := make([]models.Order, 0)
	for rows.Next() {
		order, err := scanOrder(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("lire une commande : %w", err)
		}
		orders = append(orders, *order)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("parcourir les commandes : %w", err)
	}
	return orders, total, nil
}

// Cancel prend les verrous dans le même ordre que Reserve : drop, puis commande.
// La condition sur status empêche de rendre deux fois la même paire.
func (r *SQLOrderRepository) Cancel(ctx context.Context, orderID, buyerID int64) (*models.Order, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("démarrer l'annulation : %w", err)
	}
	defer tx.Rollback()

	var dropID, ownerID int64
	err = tx.QueryRowContext(ctx, `SELECT drop_id, buyer_id FROM orders WHERE id = $1`, orderID).Scan(&dropID, &ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("rechercher la commande à annuler : %w", err)
	}
	if ownerID != buyerID {
		return nil, ErrOrderNotOwner
	}
	var lockedID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM drops WHERE id = $1 FOR UPDATE`, dropID).Scan(&lockedID); err != nil {
		return nil, fmt.Errorf("verrouiller le drop avant annulation : %w", err)
	}

	order, err := scanOrder(tx.QueryRowContext(ctx, `UPDATE orders SET status = 'cancelled'
		WHERE id = $1 AND buyer_id = $2 AND status = 'reserved'
          AND reserved_at > clock_timestamp() - ($3::bigint * interval '1 microsecond')
          RETURNING `+orderColumns, orderID, buyerID, r.reservationTTL.Microseconds()))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrOrderNotReserved
	}
	if err != nil {
		return nil, fmt.Errorf("annuler la commande : %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE drops SET available_stock = available_stock + 1,
		updated_at = clock_timestamp() WHERE id = $1 AND available_stock < initial_stock`, dropID)
	if err != nil {
		return nil, fmt.Errorf("restituer la paire : %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("vérifier la restitution : %w", err)
	}
	if count != 1 {
		return nil, errors.New("stock incohérent lors de l'annulation")
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("valider l'annulation : %w", err)
	}
	return order, nil
}
