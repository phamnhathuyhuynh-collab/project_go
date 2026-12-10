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

func TestPostgresExpiration(t *testing.T) {
	db := orderTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var seller int64
	if err := db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash,role) VALUES ('seller@expire.invalid','test','seller') RETURNING id`).Scan(&seller); err != nil {
		t.Fatal(err)
	}
	buyers := make([]int64, 5)
	for i := range buyers {
		if err := db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash,role) VALUES ($1,'test','buyer') RETURNING id`, fmt.Sprintf("buyer%d@expire.invalid", i)).Scan(&buyers[i]); err != nil {
			t.Fatal(err)
		}
	}
	drops := repositories.NewDropRepository(db)
	now := time.Now()
	drop := &models.Drop{SellerID: seller, Product: "Expiration", PriceCents: 1000, InitialStock: 4, OpensAt: now.Add(-time.Hour)}
	if err := drops.Create(ctx, drop); err != nil {
		t.Fatal(err)
	}
	repo := repositories.NewOrderRepositoryWithTTL(db, time.Hour)
	otherRepo := repositories.NewOrderRepositoryWithTTL(db, time.Hour)
	orders := make([]*models.Order, 4)
	for i := range orders {
		var err error
		orders[i], err = repo.Reserve(ctx, drop.ID, buyers[i])
		if err != nil {
			t.Fatal(err)
		}
	}
	if changed, err := repo.Expire(ctx, orders[0].ID); err != nil || changed {
		t.Fatalf("réservation fraîche expirée : %v %v", changed, err)
	}
	if _, err := repo.BeginPayment(ctx, orders[1].ID, buyers[1]); err != nil {
		t.Fatal(err)
	}
	// Vieillir les réservations sans dormir une heure. Une commande pending ne doit pas expirer.
	if _, err := db.ExecContext(ctx, `UPDATE orders SET reserved_at=clock_timestamp()-interval '2 hours' WHERE id IN ($1,$2,$3)`, orders[0].ID, orders[1].ID, orders[2].ID); err != nil {
		t.Fatal(err)
	}
	ids, err := repo.ExpirationCandidates(ctx, 100)
	if err != nil || len(ids) != 2 {
		t.Fatalf("candidats=%v erreur=%v", ids, err)
	}
	for _, id := range ids {
		if id != orders[0].ID && id != orders[2].ID {
			t.Fatalf("candidat inattendu %d", id)
		}
	}
	if _, err := repo.BeginPayment(ctx, orders[0].ID, buyers[0]); !errors.Is(err, repositories.ErrOrderNotReserved) {
		t.Fatalf("paiement tardif : %v", err)
	}
	if changed, err := repo.Expire(ctx, orders[1].ID); err != nil || changed {
		t.Fatalf("pending expirée : %v %v", changed, err)
	}
	var count atomic.Int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	// Deux instances SQL, plusieurs expirations, annulations et paiements concurrents.
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			switch i % 3 {
			case 0:
				changed, err := otherRepo.Expire(ctx, orders[0].ID)
				if err != nil {
					t.Error(err)
				}
				if changed {
					count.Add(1)
				}
			case 1:
				if _, err := repo.Cancel(ctx, orders[0].ID, buyers[0]); !errors.Is(err, repositories.ErrOrderNotReserved) {
					t.Errorf("annulation tardive : %v", err)
				}
			case 2:
				if _, err := repo.BeginPayment(ctx, orders[0].ID, buyers[0]); !errors.Is(err, repositories.ErrOrderNotReserved) {
					t.Errorf("paiement tardif : %v", err)
				}
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if count.Load() != 1 {
		t.Fatalf("transitions expiration=%d", count.Load())
	}
	// Reprise automatique d'une autre commande échue, via le vrai service.
	expiration := services.NewExpirationService(repo, 10*time.Millisecond)
	defer expiration.Shutdown()
	deadline := time.Now().Add(5 * time.Second)
	for {
		order, err := repo.FindByID(ctx, orders[2].ID)
		if err != nil {
			t.Fatal(err)
		}
		if order.Status == models.OrderExpired {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expiration automatique absente")
		}
		time.Sleep(10 * time.Millisecond)
	}
	expiration.Shutdown()
	if _, err := repo.Reserve(ctx, drop.ID, buyers[0]); !errors.Is(err, repositories.ErrOrderAlreadyExists) {
		t.Fatalf("doublon après expiration : %v", err)
	}
	if _, err := repo.Reserve(ctx, drop.ID, buyers[4]); err != nil {
		t.Fatal(err)
	}
	if changed, err := repo.FinishPayment(ctx, orders[1].ID, true); err != nil || !changed {
		t.Fatalf("paiement commencé avant expiration : %v %v", changed, err)
	}
	stats, _, err := drops.Stats(ctx, drop.ID)
	if err != nil || stats.Reserved != 2 || stats.Paid != 1 || stats.PaymentPending != 0 || stats.Remaining != 1 || stats.RevenueCents != 1000 {
		t.Fatalf("stats=%+v err=%v", stats, err)
	}
	t.Logf("expirations=2, réservation tardive refusée, invariant : %+v", stats)
}
