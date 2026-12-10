package services

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"dropzone/internal/models"
	"dropzone/internal/repositories"
)

type fakeDropRepository struct {
	drop         models.Drop
	created      bool
	updated      bool
	deleted      bool
	listStatus   models.DropStatus
	listPage     int
	listLimit    int
	listDrops    []models.Drop
	listTotal    int64
	stats        models.DropStats
	statsOwnerID int64
}

func (r *fakeDropRepository) Create(_ context.Context, drop *models.Drop) error {
	r.created = true
	drop.ID = 9
	drop.AvailableStock = drop.InitialStock
	drop.CreatedAt = time.Now()
	drop.UpdatedAt = drop.CreatedAt
	r.drop = *drop
	return nil
}

func (r *fakeDropRepository) FindByID(_ context.Context, id int64) (*models.Drop, error) {
	if r.drop.ID != id {
		return nil, sql.ErrNoRows
	}
	copy := r.drop
	return &copy, nil
}

func (r *fakeDropRepository) List(_ context.Context, status models.DropStatus, _ time.Time, page, limit int) ([]models.Drop, int64, error) {
	r.listStatus, r.listPage, r.listLimit = status, page, limit
	return r.listDrops, r.listTotal, nil
}

func (r *fakeDropRepository) Update(_ context.Context, id, sellerID int64, patch models.DropUpdate, _ time.Time) error {
	if id != r.drop.ID {
		return repositories.ErrDropNotFound
	}
	if sellerID != r.drop.SellerID {
		return repositories.ErrDropNotOwner
	}
	allocated := r.drop.InitialStock - r.drop.AvailableStock
	if patch.Product != nil {
		r.drop.Product = *patch.Product
	}
	if patch.Description != nil {
		r.drop.Description = *patch.Description
	}
	if patch.PriceCents != nil {
		r.drop.PriceCents = *patch.PriceCents
	}
	if patch.InitialStock != nil {
		r.drop.InitialStock = *patch.InitialStock
	}
	if patch.OpensAt != nil {
		r.drop.OpensAt = *patch.OpensAt
	}
	if patch.ClosesAtSet {
		r.drop.ClosesAt = patch.ClosesAt
	}
	if r.drop.InitialStock < allocated {
		return repositories.ErrDropStockConflict
	}
	r.drop.AvailableStock = r.drop.InitialStock - allocated
	r.updated = true
	return nil
}

func (r *fakeDropRepository) Delete(_ context.Context, id, sellerID int64, _ time.Time) error {
	if id != r.drop.ID {
		return repositories.ErrDropNotFound
	}
	if sellerID != r.drop.SellerID {
		return repositories.ErrDropNotOwner
	}
	r.deleted = true
	return nil
}

func (r *fakeDropRepository) Stats(_ context.Context, _ int64) (models.DropStats, int64, error) {
	return r.stats, r.statsOwnerID, nil
}

func TestDropStatusAt(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	closesAt := now.Add(-time.Hour)
	tests := []struct {
		name string
		drop models.Drop
		want models.DropStatus
	}{
		{name: "upcoming", drop: models.Drop{OpensAt: now.Add(time.Hour), AvailableStock: 1}, want: models.DropUpcoming},
		{name: "live", drop: models.Drop{OpensAt: now.Add(-time.Hour), AvailableStock: 1}, want: models.DropLive},
		{name: "sold out", drop: models.Drop{OpensAt: now.Add(-time.Hour), AvailableStock: 0}, want: models.DropSoldOut},
		{name: "closed", drop: models.Drop{OpensAt: now.Add(-2 * time.Hour), ClosesAt: &closesAt, AvailableStock: 1}, want: models.DropClosed},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.drop.StatusAt(now); got != test.want {
				t.Fatalf("StatusAt() = %q, attendu %q", got, test.want)
			}
		})
	}
}

func TestCreateDrop(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	repository := &fakeDropRepository{}
	service := NewDropService(repository)
	service.now = func() time.Time { return now }
	drop, err := service.Create(context.Background(), 55, DropInput{
		Product: "  Sneakers  ", PriceCents: 12500, InitialStock: 8, OpensAt: now.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if drop.SellerID != 55 || drop.Product != "Sneakers" || drop.AvailableStock != 8 || drop.Status != models.DropUpcoming {
		t.Fatalf("drop créé incorrect : %#v", drop)
	}
	if !repository.created {
		t.Fatal("le repository n'a pas reçu la création")
	}
}

func TestCreateDropValidation(t *testing.T) {
	now := time.Now().UTC()
	invalidClose := now
	tests := []struct {
		name  string
		input DropInput
	}{
		{name: "empty product", input: DropInput{Product: " ", PriceCents: 1, OpensAt: now}},
		{name: "nonpositive price", input: DropInput{Product: "Paire", OpensAt: now}},
		{name: "revenue overflow", input: DropInput{Product: "Paire", PriceCents: int64(^uint64(0) >> 1), InitialStock: 2, OpensAt: now}},
		{name: "negative stock", input: DropInput{Product: "Paire", PriceCents: 1, InitialStock: -1, OpensAt: now}},
		{name: "missing opening date", input: DropInput{Product: "Paire", PriceCents: 1}},
		{name: "close before opening", input: DropInput{Product: "Paire", PriceCents: 1, OpensAt: now, ClosesAt: &invalidClose}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repository := &fakeDropRepository{}
			_, err := NewDropService(repository).Create(context.Background(), 2, test.input)
			if !errors.Is(err, ErrInvalidDrop) || repository.created {
				t.Fatalf("Create() err=%v, created=%v", err, repository.created)
			}
		})
	}
}

func TestListDropsValidationAndForwarding(t *testing.T) {
	tests := []struct {
		name      string
		status    models.DropStatus
		page      int
		limit     int
		wantError bool
	}{
		{name: "valid status", status: models.DropLive, page: 2, limit: 10},
		{name: "single item", page: 1, limit: 1},
		{name: "single item max page", page: int(^uint(0) >> 1), limit: 1},
		{name: "offset overflow", page: int(^uint(0) >> 1), limit: 2, wantError: true},
		{name: "unknown status", status: "unknown", page: 1, limit: 20, wantError: true},
		{name: "page zero", page: 0, limit: 20, wantError: true},
		{name: "limit too high", page: 1, limit: 101, wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repository := &fakeDropRepository{listTotal: 21}
			page, err := NewDropService(repository).List(context.Background(), test.status, test.page, test.limit)
			if test.wantError {
				if !errors.Is(err, ErrInvalidDrop) {
					t.Fatalf("erreur = %v, attendu ErrInvalidDrop", err)
				}
				return
			}
			if err != nil || repository.listStatus != test.status || repository.listPage != test.page || repository.listLimit != test.limit || page.Total != 21 {
				t.Fatalf("page=%#v, err=%v, repo=%#v", page, err, repository)
			}
		})
	}
}

func TestUpdateDropPreservesAllocatedStockAndChecksOwner(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	repository := &fakeDropRepository{drop: models.Drop{
		ID: 9, SellerID: 55, Product: "Paire", PriceCents: 1000,
		InitialStock: 5, AvailableStock: 3, OpensAt: now.Add(time.Hour),
	}}
	service := NewDropService(repository)
	service.now = func() time.Time { return now }
	product := " Nouvelle paire "
	newStock := int64(7)
	updated, err := service.Update(context.Background(), 9, 55, DropPatch{Product: &product, InitialStock: &newStock})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Product != "Nouvelle paire" || updated.InitialStock != 7 || updated.AvailableStock != 5 {
		t.Fatalf("stock ou produit incohérent après modification : %#v", updated)
	}
	if _, err := service.Update(context.Background(), 9, 99, DropPatch{Product: &product}); !errors.Is(err, repositories.ErrDropNotOwner) {
		t.Fatalf("un autre vendeur doit être refusé : %v", err)
	}

	repository.drop.OpensAt = now
	if _, err := service.Update(context.Background(), 9, 55, DropPatch{Product: &product}); !errors.Is(err, repositories.ErrDropAlreadyOpen) {
		t.Fatalf("un drop ouvert doit être immuable : %v", err)
	}
}
