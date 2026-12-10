package services

import (
	"context"
	"log"
	"time"

	"dropzone/internal/repositories"
)

const expirationBatchSize = 100

// ExpirationService lance une seule goroutine et ne conserve pas de timer par commande.
type ExpirationService struct {
	repo repositories.ExpirationRepository
	stop context.CancelFunc
	done chan struct{}
}

func NewExpirationService(repo repositories.ExpirationRepository, interval time.Duration) *ExpirationService {
	ctx, cancel := context.WithCancel(context.Background())
	s := &ExpirationService{repo: repo, stop: cancel, done: make(chan struct{})}
	go s.run(ctx, interval)
	return s
}

func (s *ExpirationService) run(ctx context.Context, interval time.Duration) {
	defer close(s.done)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	// Premier passage immédiat : reprendre aussi les réservations anciennes.
	for ctx.Err() == nil {
		s.sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *ExpirationService) sweep(ctx context.Context) {
	scanCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	ids, err := s.repo.ExpirationCandidates(scanCtx, expirationBatchSize)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("lecture des expirations : %v", err)
		}
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		// Un contexte distinct borne l'attente SQL de chaque commande.
		orderCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err := s.repo.Expire(orderCtx, id)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Printf("expiration %d à reprendre : %v", id, err)
		}
	}
}

// Annuler les requêtes SQL en cours et attendre la fin de la goroutine.
func (s *ExpirationService) Shutdown() {
	s.stop()
	<-s.done
}
