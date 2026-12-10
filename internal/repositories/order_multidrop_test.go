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

func TestPostgresMultiDropMixedConcurrency(t *testing.T) {
	db := orderTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var seller int64
	if err := db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash,role) VALUES ('seller@mixed.invalid','test','seller') RETURNING id`).Scan(&seller); err != nil {
		t.Fatal(err)
	}
	buyers := make([]int64, 40)
	for i := range buyers {
		if err := db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash,role) VALUES ($1,'test','buyer') RETURNING id`, fmt.Sprintf("buyer%d@mixed.invalid", i)).Scan(&buyers[i]); err != nil {
			t.Fatal(err)
		}
	}
	repo := repositories.NewOrderRepository(db)
	drops := repositories.NewDropRepository(db)
	// Deux instances : leurs verrous Go sont indépendants.
	instances := []*services.OrderService{services.NewOrderService(repo), services.NewOrderService(repo)}
	const nDrops = 4
	var ids [nDrops]int64
	var existing [nDrops][10]int64
	var accepted, cancelled [nDrops]atomic.Int64
	now := time.Now()
	closes := now.Add(time.Hour)
	for i := range ids {
		d := &models.Drop{SellerID: seller, Product: fmt.Sprintf("Drop %d", i), PriceCents: 1000, InitialStock: 20, OpensAt: now.Add(-time.Hour), ClosesAt: &closes}
		if err := drops.Create(ctx, d); err != nil {
			t.Fatal(err)
		}
		ids[i] = d.ID
		for j := range existing[i] {
			o, err := instances[0].Reserve(ctx, d.ID, buyers[j])
			if err != nil {
				t.Fatal(err)
			}
			existing[i][j] = o.ID
		}
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range ids {
		for j := range buyers {
			wg.Add(1)
			go func(i, j int) {
				defer wg.Done()
				<-start
				s := instances[j%len(instances)]
				if j < 10 {
					if _, err := s.Cancel(ctx, existing[i][j], buyers[j]); err != nil {
						t.Errorf("annulation drop %d : %v", i, err)
					} else {
						cancelled[i].Add(1)
					}
				} else {
					if _, err := s.Reserve(ctx, ids[i], buyers[j]); err == nil {
						accepted[i].Add(1)
					} else if !errors.Is(err, repositories.ErrOrderDropUnavailable) {
						t.Errorf("réservation drop %d : %v", i, err)
					}
				}
			}(i, j)
		}
	}
	close(start)
	wg.Wait()
	for i, id := range ids {
		stats, _, err := drops.Stats(ctx, id)
		a, c := accepted[i].Load(), cancelled[i].Load()
		if err != nil || c != 10 || a < 10 || a > 20 || stats.Reserved != 10+a-c || stats.Remaining != 20-stats.Reserved || stats.Remaining < 0 || stats.PaymentPending != 0 || stats.Paid != 0 {
			t.Errorf("drop %d : acceptées=%d annulées=%d stats=%+v err=%v", id, a, c, stats, err)
		}
		t.Logf("drop %d : nouvelles réservations=%d annulations=%d restant=%d", id, a, c, stats.Remaining)
	}
}
