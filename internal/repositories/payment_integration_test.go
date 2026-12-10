package repositories_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dropzone/internal/models"
	"dropzone/internal/repositories"
	"dropzone/internal/services"
)

func TestPostgresPayments(t *testing.T) {
	db := orderTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	user := func(email, role string) int64 {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash,role) VALUES($1,'test',$2) RETURNING id`, email, role).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	seller := user("payment-seller@test.invalid", "seller")
	buyers := make([]int64, 4)
	for i := range buyers {
		buyers[i] = user(fmt.Sprintf("payment-%d@test.invalid", i), "buyer")
	}
	drops := repositories.NewDropRepository(db)
	repo := repositories.NewOrderRepository(db)
	now := time.Now()
	end := now.Add(time.Hour)
	drop := &models.Drop{SellerID: seller, Product: "Payment", PriceCents: 1000, InitialStock: 4, OpensAt: now.Add(-time.Hour), ClosesAt: &end}
	if err := drops.Create(ctx, drop); err != nil {
		t.Fatal(err)
	}
	orders := make([]*models.Order, 4)
	for i, buyer := range buyers {
		o, err := repo.Reserve(ctx, drop.ID, buyer)
		if err != nil {
			t.Fatal(err)
		}
		orders[i] = o
	}
	if _, err := repo.BeginPayment(ctx, orders[0].ID, buyers[1]); !errors.Is(err, repositories.ErrOrderNotOwner) {
		t.Fatal(err)
	}
	var successes atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := repo.BeginPayment(ctx, orders[0].ID, buyers[0])
			if err == nil {
				successes.Add(1)
			} else if !errors.Is(err, repositories.ErrOrderNotReserved) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatal(successes.Load())
	}
	if _, err := repo.Cancel(ctx, orders[0].ID, buyers[0]); !errors.Is(err, repositories.ErrOrderNotReserved) {
		t.Fatal(err)
	}
	// Refus concurrent : une seule restitution.
	successes.Store(0)
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := repo.FinishPayment(ctx, orders[0].ID, false)
			if err != nil {
				t.Error(err)
			}
			if ok {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatal(successes.Load())
	}
	if _, err := repo.BeginPayment(ctx, orders[1].ID, buyers[1]); err != nil {
		t.Fatal(err)
	}
	// Paiement et annulation concurrents : une seule transition depuis reserved.
	successes.Store(0)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := repo.BeginPayment(ctx, orders[2].ID, buyers[2])
		if err == nil {
			successes.Add(1)
		} else if !errors.Is(err, repositories.ErrOrderNotReserved) {
			t.Error(err)
		}
	}()
	go func() {
		defer wg.Done()
		_, err := repo.Cancel(ctx, orders[2].ID, buyers[2])
		if err == nil {
			successes.Add(1)
		} else if !errors.Is(err, repositories.ErrOrderNotReserved) {
			t.Error(err)
		}
	}()
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatal(successes.Load())
	}
	// Reprise au démarrage, avec résultat déterministe injecté.
	s := services.NewPaymentService(repo, 2, 1, func() bool { return true })
	defer s.Shutdown()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ids, err := repo.PendingPayments(ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("paiements non repris", ids)
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.Shutdown()
	paid, err := repo.FindByID(ctx, orders[1].ID)
	if err != nil || paid.Status != models.OrderPaid || paid.PaidAt == nil {
		t.Fatalf("payée : %+v %v", paid, err)
	}
	failed, err := repo.FindByID(ctx, orders[0].ID)
	if err != nil || failed.Status != models.OrderPaymentFailed || failed.PaidAt != nil {
		t.Fatalf("refusée : %+v %v", failed, err)
	}
	stats, _, err := drops.Stats(ctx, drop.ID)
	if err != nil || stats.PaymentPending != 0 || stats.Reserved != 1 || stats.Reserved+stats.Paid+stats.Remaining != 4 || stats.RevenueCents != stats.Paid*1000 || stats.Remaining < 1 {
		t.Fatalf("stock incohérent : %+v %v", stats, err)
	}
	t.Logf("paiements : %+v", stats)
}
