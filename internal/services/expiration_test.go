package services

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type expirationStub struct {
	attempts  atomic.Int64
	completed chan int64
}

func (r *expirationStub) ExpirationCandidates(ctx context.Context, limit int) ([]int64, error) {
	if limit != expirationBatchSize {
		return nil, errors.New("limite incorrecte")
	}
	if r.attempts.Load() < 2 {
		return []int64{7}, nil
	}
	return nil, nil
}
func (r *expirationStub) Expire(ctx context.Context, id int64) (bool, error) {
	if r.attempts.Add(1) == 1 {
		return false, errors.New("panne simulée")
	}
	select {
	case r.completed <- id:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	return true, nil
}

func TestExpirationRetriesAndShutdown(t *testing.T) {
	repo := &expirationStub{completed: make(chan int64, 1)}
	service := NewExpirationService(repo, 10*time.Millisecond)
	t.Cleanup(service.Shutdown)
	select {
	case id := <-repo.completed:
		if id != 7 {
			t.Fatalf("commande %d", id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expiration non reprise")
	}
	service.Shutdown()
	if repo.attempts.Load() != 2 {
		t.Fatalf("tentatives=%d", repo.attempts.Load())
	}
}

type blockingExpiration struct{ entered chan struct{} }

func (r *blockingExpiration) ExpirationCandidates(ctx context.Context, _ int) ([]int64, error) {
	close(r.entered)
	<-ctx.Done()
	return nil, ctx.Err()
}
func (r *blockingExpiration) Expire(context.Context, int64) (bool, error) { return false, nil }

func TestExpirationCancelsSQLOnShutdown(t *testing.T) {
	repo := &blockingExpiration{entered: make(chan struct{})}
	service := NewExpirationService(repo, time.Hour)
	t.Cleanup(service.Shutdown)
	select {
	case <-repo.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("premier passage absent")
	}
	stopped := make(chan struct{})
	go func() { service.Shutdown(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("arrêt bloqué")
	}
}
