package repositories

import (
	"context"
	"database/sql"
	"fmt"

	"dropzone/internal/models"
)

type DropRepository interface {
	Create(context.Context, *models.Drop) error
	FindByID(context.Context, int64) (*models.Drop, error)
}

type SQLDropRepository struct{ db *sql.DB }

func NewDropRepository(db *sql.DB) *SQLDropRepository { return &SQLDropRepository{db: db} }

func (r *SQLDropRepository) Create(ctx context.Context, drop *models.Drop) error {
	err := r.db.QueryRowContext(ctx,
		`INSERT INTO drops(seller_id, product, description, price_cents, initial_stock,
		 available_stock, opens_at) VALUES ($1, $2, $3, $4, $5, $6, $7)
		 RETURNING id, created_at, updated_at`,
		drop.SellerID, drop.Product, drop.Description, drop.PriceCents,
		drop.InitialStock, drop.AvailableStock, drop.OpensAt,
	).Scan(&drop.ID, &drop.CreatedAt, &drop.UpdatedAt)
	if err != nil {
		return fmt.Errorf("créer le drop : %w", err)
	}
	return nil
}

func (r *SQLDropRepository) FindByID(ctx context.Context, id int64) (*models.Drop, error) {
	drop := new(models.Drop)
	err := r.db.QueryRowContext(ctx,
		`SELECT id, seller_id, product, description, price_cents, initial_stock,
		 available_stock, opens_at, created_at, updated_at FROM drops WHERE id = $1`, id,
	).Scan(&drop.ID, &drop.SellerID, &drop.Product, &drop.Description,
		&drop.PriceCents, &drop.InitialStock, &drop.AvailableStock,
		&drop.OpensAt, &drop.CreatedAt, &drop.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("rechercher le drop : %w", err)
	}
	return drop, nil
}
