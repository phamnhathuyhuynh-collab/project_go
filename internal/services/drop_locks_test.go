package services

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dropzone/internal/models"
	"dropzone/internal/repositories"
)

// Le stub rend observable l'entrée dans le repository, sans base de données.
type concurrentOrderRepo struct {
	orderRepoStub
	reserve func(context.Context, int64, int64) (*models.Order, error)
	cancel  func(context.Context, int64, int64) (*models.Order, error)
}

func (r concurrentOrderRepo) Reserve(ctx context.Context, dropID, buyerID int64) (*models.Order, error) {
	return r.reserve(ctx, dropID, buyerID)
}
func (r concurrentOrderRepo) Cancel(ctx context.Context, orderID, buyerID int64) (*models.Order, error) {
	return r.cancel(ctx, orderID, buyerID)
}

func waitRefs(t *testing.T, locks *dropLocks, id int64, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		locks.mu.Lock()
		n := 0
		if e := locks.entries[id]; e != nil {
			n = e.refs
		}
		locks.mu.Unlock()
		if n == want {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("drop %d : %d références attendues", id, want)
}

func waitResult(t *testing.T, result <-chan error) {
	t.Helper()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("opération bloquée")
	}
}

func TestDropLocksIndependentDropsAndCancellation(t *testing.T) {
	entered := make(chan int64, 4)
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	r := concurrentOrderRepo{
		orderRepoStub: orderRepoStub{order: &models.Order{ID: 99, DropID: 1, BuyerID: 7}},
		reserve: func(ctx context.Context, dropID, buyerID int64) (*models.Order, error) {
			entered <- dropID
			if dropID == 1 {
				<-release
			}
			return &models.Order{DropID: dropID, BuyerID: buyerID}, nil
		},
		cancel: func(ctx context.Context, orderID, buyerID int64) (*models.Order, error) {
			entered <- 99
			return &models.Order{ID: orderID, DropID: 1, BuyerID: buyerID}, nil
		},
	}
	s := NewOrderService(r)
	ctx := context.Background()
	first, other, cancelled := make(chan error, 1), make(chan error, 1), make(chan error, 1)
	go func() { _, err := s.Reserve(ctx, 1, 7); first <- err }()
	select {
	case id := <-entered:
		if id != 1 {
			t.Fatal(id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("réservation absente")
	}
	go func() { _, err := s.Cancel(ctx, 99, 7); cancelled <- err }()
	waitRefs(t, &s.stockLocks, 1, 2)
	go func() { _, err := s.Reserve(ctx, 2, 8); other <- err }()
	waitResult(t, other) // Drop 2 termine pendant que drop 1 reste bloqué.
	select {
	case id := <-entered:
		if id != 2 {
			t.Fatalf("entrée prématurée : %d", id)
		}
	default:
		t.Fatal("drop 2 absent")
	}
	select {
	case <-cancelled:
		t.Fatal("annulation passée avant la réservation")
	default:
	}
	once.Do(func() { close(release) })
	waitResult(t, first)
	waitResult(t, cancelled)
	select {
	case id := <-entered:
		if id != 99 {
			t.Fatal(id)
		}
	default:
		t.Fatal("annulation absente")
	}
	waitRefs(t, &s.stockLocks, 1, 0)
	waitRefs(t, &s.stockLocks, 2, 0)
}

func TestDropLocksContentionAndCleanup(t *testing.T) {
	var locks dropLocks
	var active [8]atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 512; i++ {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			unlock := locks.lock(id)
			defer unlock()
			if active[id].Add(1) != 1 {
				t.Errorf("accès simultané au drop %d", id)
			}
			runtime.Gosched()
			active[id].Add(-1)
		}(int64(i % 8))
	}
	wg.Wait()
	locks.mu.Lock()
	defer locks.mu.Unlock()
	if len(locks.entries) != 0 {
		t.Fatalf("verrous non libérés : %d", len(locks.entries))
	}
}

func TestDropLocksCancelledContext(t *testing.T) {
	var calls atomic.Int64
	r := concurrentOrderRepo{reserve: func(context.Context, int64, int64) (*models.Order, error) { calls.Add(1); return nil, nil }}
	s := NewOrderService(r)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	unlock := s.stockLocks.lock(1)
	var once sync.Once
	defer once.Do(unlock)
	result := make(chan error, 1)
	go func() { _, err := s.Reserve(ctx, 1, 1); result <- err }()
	waitRefs(t, &s.stockLocks, 1, 2)
	cancel()
	once.Do(unlock)
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("attente bloquée")
	}
	if calls.Load() != 0 {
		t.Fatal("repository appelé après annulation")
	}
	waitRefs(t, &s.stockLocks, 1, 0)
}

func TestDropLocksCancelOwnership(t *testing.T) {
	s := NewOrderService(concurrentOrderRepo{orderRepoStub: orderRepoStub{order: &models.Order{DropID: 1, BuyerID: 2}}})
	if _, err := s.Cancel(context.Background(), 1, 1); !errors.Is(err, repositories.ErrOrderNotOwner) {
		t.Fatal(err)
	}
}

// Simulation du coût d'une opération SQL, pas un benchmark PostgreSQL.
func BenchmarkDropLocks(b *testing.B) {
	for _, mode := range []string{"global", "par_drop"} {
		b.Run(mode, func(b *testing.B) {
			var global sync.Mutex
			var locks dropLocks
			var seq atomic.Int64
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					id := seq.Add(1) % 16
					if mode == "global" {
						global.Lock()
						time.Sleep(time.Millisecond)
						global.Unlock()
					} else {
						unlock := locks.lock(id)
						time.Sleep(time.Millisecond)
						unlock()
					}
				}
			})
		})
	}
}
