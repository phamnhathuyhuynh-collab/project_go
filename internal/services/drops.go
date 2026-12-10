package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"dropzone/internal/models"
	"dropzone/internal/repositories"
)

var ErrInvalidDrop = errors.New("données du drop invalides")

type DropInput struct {
	Product      string
	Description  string
	PriceCents   int64
	InitialStock int64
	OpensAt      time.Time
	ClosesAt     *time.Time
}

type DropPatch = models.DropUpdate

type DropPage struct {
	Items []models.Drop `json:"items"`
	Page  int           `json:"page"`
	Limit int           `json:"limit"`
	Total int64         `json:"total"`
}

type DropService struct {
	drops repositories.DropRepository
	now   func() time.Time
}

func NewDropService(drops repositories.DropRepository) *DropService {
	return &DropService{drops: drops, now: time.Now}
}

func (s *DropService) Create(ctx context.Context, sellerID int64, input DropInput) (*models.Drop, error) {
	product, err := validateDrop(input.Product, input.Description, input.PriceCents, input.InitialStock, input.OpensAt, input.ClosesAt)
	if err != nil {
		return nil, err
	}
	drop := &models.Drop{
		SellerID: sellerID, Product: product, Description: input.Description,
		PriceCents: input.PriceCents, InitialStock: input.InitialStock,
		AvailableStock: input.InitialStock, OpensAt: input.OpensAt, ClosesAt: input.ClosesAt,
	}
	if err := s.drops.Create(ctx, drop); err != nil {
		return nil, fmt.Errorf("créer le drop : %w", err)
	}
	drop.Status = drop.StatusAt(s.now())
	return drop, nil
}

func (s *DropService) Get(ctx context.Context, id int64) (*models.Drop, error) {
	drop, err := s.drops.FindByID(ctx, id)
	if err != nil {
		return nil, mapDropReadError(err)
	}
	drop.Status = drop.StatusAt(s.now())
	return drop, nil
}

func (s *DropService) List(ctx context.Context, status models.DropStatus, page, limit int) (DropPage, error) {
	if status != "" && status != models.DropUpcoming && status != models.DropLive && status != models.DropSoldOut && status != models.DropClosed {
		return DropPage{}, fmt.Errorf("%w : statut inconnu", ErrInvalidDrop)
	}
	maxInt := int(^uint(0) >> 1)
	if page < 1 || limit < 1 || limit > 100 || (page-1) > maxInt/limit {
		return DropPage{}, fmt.Errorf("%w : pagination invalide", ErrInvalidDrop)
	}
	items, total, err := s.drops.List(ctx, status, s.now(), page, limit)
	if err != nil {
		return DropPage{}, fmt.Errorf("lister les drops : %w", err)
	}
	return DropPage{Items: items, Page: page, Limit: limit, Total: total}, nil
}

func (s *DropService) Update(ctx context.Context, id, sellerID int64, patch DropPatch) (*models.Drop, error) {
	if patch.Product == nil && patch.Description == nil && patch.PriceCents == nil &&
		patch.InitialStock == nil && patch.OpensAt == nil && !patch.ClosesAtSet {
		return nil, fmt.Errorf("%w : aucun champ à modifier", ErrInvalidDrop)
	}

	drop, err := s.drops.FindByID(ctx, id)
	if err != nil {
		return nil, mapDropReadError(err)
	}
	if drop.SellerID != sellerID {
		return nil, repositories.ErrDropNotOwner
	}
	now := s.now()
	if !drop.OpensAt.After(now) {
		return nil, repositories.ErrDropAlreadyOpen
	}

	if patch.Product != nil {
		drop.Product = *patch.Product
	}
	if patch.Description != nil {
		drop.Description = *patch.Description
	}
	if patch.PriceCents != nil {
		drop.PriceCents = *patch.PriceCents
	}
	if patch.InitialStock != nil {
		drop.InitialStock = *patch.InitialStock
	}
	if patch.OpensAt != nil {
		drop.OpensAt = *patch.OpensAt
	}
	if patch.ClosesAtSet {
		drop.ClosesAt = patch.ClosesAt
	}
	product, err := validateDrop(drop.Product, drop.Description, drop.PriceCents, drop.InitialStock, drop.OpensAt, drop.ClosesAt)
	if err != nil {
		return nil, err
	}
	if patch.Product != nil {
		patch.Product = &product
	}
	if err := s.drops.Update(ctx, id, sellerID, patch, now); err != nil {
		return nil, err
	}
	updated, err := s.drops.FindByID(ctx, id)
	if err != nil {
		return nil, mapDropReadError(err)
	}
	updated.Status = updated.StatusAt(s.now())
	return updated, nil
}

func (s *DropService) Delete(ctx context.Context, id, sellerID int64) error {
	return s.drops.Delete(ctx, id, sellerID, s.now())
}

func (s *DropService) Stats(ctx context.Context, id, sellerID int64) (models.DropStats, error) {
	stats, ownerID, err := s.drops.Stats(ctx, id)
	if err != nil {
		return models.DropStats{}, err
	}
	if ownerID != sellerID {
		return models.DropStats{}, repositories.ErrDropNotOwner
	}
	return stats, nil
}

func validateDrop(product, description string, priceCents, initialStock int64, opensAt time.Time, closesAt *time.Time) (string, error) {
	product = strings.TrimSpace(product)
	if product == "" || utf8.RuneCountInString(product) > 200 {
		return "", fmt.Errorf("%w : le nom du produit doit contenir de 1 à 200 caractères", ErrInvalidDrop)
	}
	if utf8.RuneCountInString(description) > 2000 {
		return "", fmt.Errorf("%w : la description ne peut pas dépasser 2000 caractères", ErrInvalidDrop)
	}
	if priceCents <= 0 {
		return "", fmt.Errorf("%w : le prix doit être strictement positif", ErrInvalidDrop)
	}
	if initialStock < 0 {
		return "", fmt.Errorf("%w : le stock initial ne peut pas être négatif", ErrInvalidDrop)
	}
	if initialStock > 0 && priceCents > int64(^uint64(0)>>1)/initialStock {
		return "", fmt.Errorf("%w : le chiffre d’affaires maximal dépasse la capacité int64", ErrInvalidDrop)
	}
	if opensAt.IsZero() {
		return "", fmt.Errorf("%w : opens_at est obligatoire", ErrInvalidDrop)
	}
	if closesAt != nil && !closesAt.After(opensAt) {
		return "", fmt.Errorf("%w : closes_at doit être postérieur à opens_at", ErrInvalidDrop)
	}
	return product, nil
}

func mapDropReadError(err error) error {
	if errors.Is(err, repositories.ErrDropNotFound) || errors.Is(err, sql.ErrNoRows) {
		return repositories.ErrDropNotFound
	}
	return err
}
