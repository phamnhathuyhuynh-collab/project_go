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
	ErrDropNotFound      = errors.New("drop introuvable")
	ErrDropNotOwner      = errors.New("le vendeur n'est pas propriétaire du drop")
	ErrDropAlreadyOpen   = errors.New("le drop est déjà ouvert")
	ErrDropInvalidState  = errors.New("les dates ou le montant total du drop sont invalides")
	ErrDropStockConflict = errors.New("le nouveau stock initial est inférieur au stock réservé ou vendu")
)

type DropRepository interface {
	Create(context.Context, *models.Drop) error
	FindByID(context.Context, int64) (*models.Drop, error)
	List(context.Context, models.DropStatus, time.Time, int, int) ([]models.Drop, int64, error)
	Update(context.Context, int64, int64, models.DropUpdate, time.Time) error
	Delete(context.Context, int64, int64, time.Time) error
	Stats(context.Context, int64) (models.DropStats, int64, error)
}

type SQLDropRepository struct{ db *sql.DB }

func NewDropRepository(db *sql.DB) *SQLDropRepository { return &SQLDropRepository{db: db} }

func (r *SQLDropRepository) Create(ctx context.Context, drop *models.Drop) error {
	err := r.db.QueryRowContext(ctx,
		`INSERT INTO drops(seller_id, product, description, price_cents, initial_stock,
		 available_stock, opens_at, closes_at)
		 VALUES ($1, $2, $3, $4, $5, $5, $6, $7)
		 RETURNING id, available_stock, created_at, updated_at`,
		drop.SellerID, drop.Product, drop.Description, drop.PriceCents,
		drop.InitialStock, drop.OpensAt, drop.ClosesAt,
	).Scan(&drop.ID, &drop.AvailableStock, &drop.CreatedAt, &drop.UpdatedAt)
	if err != nil {
		return fmt.Errorf("créer le drop : %w", err)
	}
	return nil
}

func (r *SQLDropRepository) FindByID(ctx context.Context, id int64) (*models.Drop, error) {
	drop := new(models.Drop)
	err := r.db.QueryRowContext(ctx,
		`SELECT id, seller_id, product, description, price_cents, initial_stock,
		 available_stock, opens_at, closes_at, created_at, updated_at
		 FROM drops WHERE id = $1`, id,
	).Scan(&drop.ID, &drop.SellerID, &drop.Product, &drop.Description,
		&drop.PriceCents, &drop.InitialStock, &drop.AvailableStock,
		&drop.OpensAt, &drop.ClosesAt, &drop.CreatedAt, &drop.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("rechercher le drop : %w", err)
	}
	return drop, nil
}

const dropStatusSQL = `CASE
	WHEN opens_at > $1 THEN 'upcoming'
	WHEN closes_at IS NOT NULL AND closes_at <= $1 THEN 'closed'
	WHEN available_stock = 0 THEN 'sold_out'
	ELSE 'live'
END`

func (r *SQLDropRepository) List(ctx context.Context, status models.DropStatus, now time.Time, page, limit int) ([]models.Drop, int64, error) {
	countQuery := `SELECT COUNT(*) FROM drops WHERE ($2 = '' OR ` + dropStatusSQL + ` = $2)`
	var total int64
	if err := r.db.QueryRowContext(ctx, countQuery, now, string(status)).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("compter les drops : %w", err)
	}

	query := `SELECT id, seller_id, product, description, price_cents, initial_stock,
		available_stock, opens_at, closes_at, created_at, updated_at, ` + dropStatusSQL + ` AS status
		FROM drops
		WHERE ($2 = '' OR ` + dropStatusSQL + ` = $2)
		ORDER BY created_at DESC, id DESC
		LIMIT $3 OFFSET $4`
	offset := (page - 1) * limit
	rows, err := r.db.QueryContext(ctx, query, now, string(status), limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("lister les drops : %w", err)
	}
	defer rows.Close()

	drops := make([]models.Drop, 0)
	for rows.Next() {
		drop, err := scanDrop(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("lire un drop : %w", err)
		}
		drops = append(drops, *drop)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("parcourir les drops : %w", err)
	}
	return drops, total, nil
}

type rowScanner interface {
	Scan(...any) error
}

func scanDrop(row rowScanner) (*models.Drop, error) {
	drop := new(models.Drop)
	err := row.Scan(&drop.ID, &drop.SellerID, &drop.Product, &drop.Description,
		&drop.PriceCents, &drop.InitialStock, &drop.AvailableStock,
		&drop.OpensAt, &drop.ClosesAt, &drop.CreatedAt, &drop.UpdatedAt, &drop.Status)
	if err != nil {
		return nil, err
	}
	return drop, nil
}

func (r *SQLDropRepository) Update(ctx context.Context, dropID, sellerID int64, patch models.DropUpdate, now time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("démarrer la mise à jour du drop : %w", err)
	}
	defer tx.Rollback()

	var current models.Drop
	if err := tx.QueryRowContext(ctx,
		`SELECT seller_id, product, description, price_cents, initial_stock,
		 available_stock, opens_at, closes_at
		 FROM drops WHERE id = $1 FOR UPDATE`, dropID,
	).Scan(&current.SellerID, &current.Product, &current.Description, &current.PriceCents,
		&current.InitialStock, &current.AvailableStock, &current.OpensAt, &current.ClosesAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrDropNotFound
		}
		return fmt.Errorf("verrouiller le drop : %w", err)
	}
	if current.SellerID != sellerID {
		return ErrDropNotOwner
	}
	// L’heure de décision doit être lue après acquisition du verrou.
	if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return fmt.Errorf("lire l’heure du serveur : %w", err)
	}
	if !current.OpensAt.After(now) {
		return ErrDropAlreadyOpen
	}

	allocated := current.InitialStock - current.AvailableStock
	if patch.Product != nil {
		current.Product = *patch.Product
	}
	if patch.Description != nil {
		current.Description = *patch.Description
	}
	if patch.PriceCents != nil {
		current.PriceCents = *patch.PriceCents
	}
	if patch.InitialStock != nil {
		current.InitialStock = *patch.InitialStock
	}
	if patch.OpensAt != nil {
		current.OpensAt = *patch.OpensAt
	}
	if patch.ClosesAtSet {
		current.ClosesAt = patch.ClosesAt
	}
	if current.InitialStock < allocated {
		return ErrDropStockConflict
	}
	// Deux PATCH concurrents peuvent avoir été validés sur un ancien état.
	// Vérifier les champs interdépendants sur la version réellement verrouillée.
	if current.ClosesAt != nil && !current.ClosesAt.After(current.OpensAt) {
		return ErrDropInvalidState
	}
	if current.PriceCents <= 0 || current.InitialStock < 0 || (current.InitialStock > 0 && current.PriceCents > int64(^uint64(0)>>1)/current.InitialStock) {
		return ErrDropInvalidState
	}
	current.AvailableStock = current.InitialStock - allocated
	if _, err := tx.ExecContext(ctx,
		`UPDATE drops SET product = $1, description = $2, price_cents = $3,
		 initial_stock = $4, available_stock = $5, opens_at = $6, closes_at = $7, updated_at = $8
		 WHERE id = $9`,
		current.Product, current.Description, current.PriceCents, current.InitialStock,
		current.AvailableStock, current.OpensAt, current.ClosesAt, now, dropID,
	); err != nil {
		return fmt.Errorf("mettre à jour le drop : %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("valider la mise à jour du drop : %w", err)
	}
	return nil
}

func (r *SQLDropRepository) Delete(ctx context.Context, dropID, sellerID int64, now time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("démarrer la suppression du drop : %w", err)
	}
	defer tx.Rollback()

	var ownerID int64
	var opensAt time.Time
	if err := tx.QueryRowContext(ctx,
		`SELECT seller_id, opens_at FROM drops WHERE id = $1 FOR UPDATE`, dropID,
	).Scan(&ownerID, &opensAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrDropNotFound
		}
		return fmt.Errorf("verrouiller le drop avant suppression : %w", err)
	}
	if ownerID != sellerID {
		return ErrDropNotOwner
	}
	if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return fmt.Errorf("lire l’heure du serveur : %w", err)
	}
	if !opensAt.After(now) {
		return ErrDropAlreadyOpen
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM drops WHERE id = $1`, dropID); err != nil {
		return fmt.Errorf("supprimer le drop : %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("valider la suppression du drop : %w", err)
	}
	return nil
}

func (r *SQLDropRepository) Stats(ctx context.Context, dropID int64) (models.DropStats, int64, error) {
	var stats models.DropStats
	var sellerID int64
	err := r.db.QueryRowContext(ctx,
		`SELECT d.seller_id, d.initial_stock,
		 COUNT(o.id) FILTER (WHERE o.status = 'reserved'),
		 COUNT(o.id) FILTER (WHERE o.status = 'payment_pending'),
		 COUNT(o.id) FILTER (WHERE o.status = 'paid'),
	 d.available_stock,
	 COALESCE(SUM(d.price_cents) FILTER (WHERE o.status = 'paid'), 0)
	 FROM drops AS d
	 LEFT JOIN orders AS o ON o.drop_id = d.id
	 WHERE d.id = $1
	 GROUP BY d.id`, dropID,
	).Scan(&sellerID, &stats.InitialStock, &stats.Reserved, &stats.PaymentPending,
		&stats.Paid, &stats.Remaining, &stats.RevenueCents)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.DropStats{}, 0, ErrDropNotFound
		}
		return models.DropStats{}, 0, fmt.Errorf("lire les statistiques du drop : %w", err)
	}
	return stats, sellerID, nil
}
