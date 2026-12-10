package repositories_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"dropzone/internal/models"
	"dropzone/internal/repositories"
)

func TestPostgresDropChecksAfterLock(t *testing.T) {
	db := orderTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var seller int64
	if err := db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash,role) VALUES ('finalisation@example.test','test','seller') RETURNING id`).Scan(&seller); err != nil {
		t.Fatal(err)
	}
	repo := repositories.NewDropRepository(db)
	var now time.Time
	if err := db.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	live := &models.Drop{SellerID: seller, Product: "Déjà ouvert", PriceCents: 1000, InitialStock: 1, OpensAt: now.Add(-time.Minute)}
	if err := repo.Create(ctx, live); err != nil {
		t.Fatal(err)
	}
	oldTime := now.Add(-time.Hour)
	product := "Interdit"
	if err := repo.Update(ctx, live.ID, seller, models.DropUpdate{Product: &product}, oldTime); !errors.Is(err, repositories.ErrDropAlreadyOpen) {
		t.Fatalf("PATCH après ouverture : %v", err)
	}
	if err := repo.Delete(ctx, live.ID, seller, oldTime); !errors.Is(err, repositories.ErrDropAlreadyOpen) {
		t.Fatalf("DELETE après ouverture : %v", err)
	}
	closes := now.Add(3 * time.Hour)
	future := &models.Drop{SellerID: seller, Product: "À venir", PriceCents: 1000, InitialStock: 1, OpensAt: now.Add(time.Hour), ClosesAt: &closes}
	if err := repo.Create(ctx, future); err != nil {
		t.Fatal(err)
	}
	// Deux modifications compatibles avec un état ancien ne le sont pas forcément ensemble.
	newClose := now.Add(90 * time.Minute)
	if err := repo.Update(ctx, future.ID, seller, models.DropUpdate{ClosesAtSet: true, ClosesAt: &newClose}, now); err != nil {
		t.Fatal(err)
	}
	newOpen := now.Add(2 * time.Hour)
	if err := repo.Update(ctx, future.ID, seller, models.DropUpdate{OpensAt: &newOpen}, now); !errors.Is(err, repositories.ErrDropInvalidState) {
		t.Fatalf("dates incompatibles : %v", err)
	}
	got, err := repo.FindByID(ctx, future.ID)
	if err != nil || !got.OpensAt.Equal(future.OpensAt) {
		t.Fatalf("modification invalide non annulée : %+v %v", got, err)
	}
}
