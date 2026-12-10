package services

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"dropzone/internal/models"
	"dropzone/internal/repositories"
)

type paymentMemory struct {
	mu       sync.Mutex
	orders   map[int64]models.Order
	failOnce bool
}

func (r *paymentMemory) BeginPayment(_ context.Context, id, buyer int64) (*models.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	o, ok := r.orders[id]
	if !ok {
		return nil, repositories.ErrOrderNotFound
	}
	if o.BuyerID != buyer {
		return nil, repositories.ErrOrderNotOwner
	}
	if o.Status != models.OrderReserved {
		return nil, repositories.ErrOrderNotReserved
	}
	o.Status = models.OrderPaymentPending
	r.orders[id] = o
	return &o, nil
}
func (r *paymentMemory) PendingPayments(_ context.Context, limit int) ([]int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := []int64{}
	for id, o := range r.orders {
		if o.Status == models.OrderPaymentPending {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if len(ids) > limit {
		ids = ids[:limit]
	}
	return ids, nil
}
func (r *paymentMemory) FinishPayment(_ context.Context, id int64, ok bool) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failOnce {
		r.failOnce = false
		return false, errors.New("panne simulée")
	}
	o := r.orders[id]
	if o.Status != models.OrderPaymentPending {
		return false, nil
	}
	o.Status = models.OrderPaymentFailed
	if ok {
		o.Status = models.OrderPaid
	}
	r.orders[id] = o
	return true, nil
}
func (r *paymentMemory) status(id int64) models.OrderStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.orders[id].Status
}
func waitPayment(t *testing.T, r *paymentMemory, id int64, want models.OrderStatus) {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) {
		if r.status(id) == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("commande %d : %s, attendu %s", id, r.status(id), want)
}

func TestPaymentAsyncAndShutdown(t *testing.T) {
	r := &paymentMemory{orders: map[int64]models.Order{1: {ID: 1, BuyerID: 7, Status: models.OrderReserved}}}
	started, release := make(chan struct{}, 1), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	s := NewPaymentService(r, 1, 1, func() bool {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return true
	})
	defer s.Shutdown()
	defer unblock()
	if _, err := s.Pay(context.Background(), 1, 8); !errors.Is(err, repositories.ErrOrderNotOwner) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	o, err := s.Pay(ctx, 1, 7)
	cancel()
	if err != nil || o.Status != models.OrderPaymentPending {
		t.Fatalf("pay : %v %v", o, err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("worker non démarré")
	}
	if _, err = s.Pay(context.Background(), 1, 7); !errors.Is(err, repositories.ErrOrderNotReserved) {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { s.Shutdown(); close(done) }()
	select {
	case <-done:
		t.Fatal("arrêt avant la fin du paiement")
	case <-time.After(30 * time.Millisecond):
	}
	unblock()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("arrêt bloqué")
	}
	if r.status(1) != models.OrderPaid {
		t.Fatal(r.status(1))
	}
	if _, err = s.Pay(context.Background(), 1, 7); !errors.Is(err, ErrPaymentStopped) {
		t.Fatal(err)
	}
}

func TestPaymentRecoveryAndFullQueue(t *testing.T) {
	r := &paymentMemory{orders: map[int64]models.Order{}, failOnce: true}
	for i := int64(1); i <= 12; i++ {
		r.orders[i] = models.Order{ID: i, BuyerID: 7, Status: models.OrderReserved}
	}
	// Une commande pending existe avant le démarrage du service.
	o := r.orders[1]
	o.Status = models.OrderPaymentPending
	r.orders[1] = o
	s := NewPaymentService(r, 2, 1, func() bool { time.Sleep(15 * time.Millisecond); return false })
	defer s.Shutdown()
	for i := int64(2); i <= 12; i++ {
		if _, err := s.Pay(context.Background(), i, 7); err != nil {
			t.Fatal(err)
		}
	}
	for i := int64(1); i <= 12; i++ {
		waitPayment(t, r, i, models.OrderPaymentFailed)
	}
}

func TestPaymentParallelWorkers(t *testing.T) {
	r := &paymentMemory{orders: map[int64]models.Order{1: {ID: 1, BuyerID: 7, Status: models.OrderPaymentPending}, 2: {ID: 2, BuyerID: 7, Status: models.OrderPaymentPending}}}
	started, release := make(chan struct{}, 2), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	s := NewPaymentService(r, 2, 1, func() bool { started <- struct{}{}; <-release; return true })
	defer s.Shutdown()
	defer unblock()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("les deux workers ne travaillent pas simultanément")
		}
	}
	unblock()
	waitPayment(t, r, 1, models.OrderPaid)
	waitPayment(t, r, 2, models.OrderPaid)
}
