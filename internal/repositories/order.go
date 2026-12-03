package repositories

import (
	"context"
	"database/sql"
	"fmt"

	"dropzone/internal/models"
)

type OrderRepository interface {
	FindByID(context.Context, int64) (*models.Order, error)
}

type SQLOrderRepository struct{ db *sql.DB }

func NewOrderRepository(db *sql.DB) *SQLOrderRepository { return &SQLOrderRepository{db: db} }

func (r *SQLOrderRepository) FindByID(ctx context.Context, id int64) (*models.Order, error) {
	order := new(models.Order)
	err := r.db.QueryRowContext(ctx,
		`SELECT id, drop_id, buyer_id, status, reserved_at, paid_at FROM orders WHERE id = $1`, id,
	).Scan(&order.ID, &order.DropID, &order.BuyerID, &order.Status, &order.ReservedAt, &order.PaidAt)
	if err != nil {
		return nil, fmt.Errorf("rechercher la commande : %w", err)
	}
	return order, nil
}
