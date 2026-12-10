package services

import (
	"context"
	"errors"
	"log"
	"math/rand"
	"sync"
	"time"

	"dropzone/internal/models"
	"dropzone/internal/repositories"
)

var ErrPaymentStopped = errors.New("service de paiement arrêté")

type PaymentJob struct{ OrderID int64 }
type PaymentSimulator func() bool

// SimulatePayment ne réalise aucun paiement réel.
func SimulatePayment(failurePercent int) PaymentSimulator {
	return func() bool {
		time.Sleep(time.Duration(300+rand.Intn(601)) * time.Millisecond)
		return rand.Intn(100) >= failurePercent
	}
}

// PaymentService possède un dispatcher, un canal borné et N workers.
// La base reste la source de vérité ; le canal n'est qu'une file en mémoire.
type PaymentService struct {
	repo      repositories.PaymentRepository
	simulate  PaymentSimulator
	workers   int
	jobs      chan PaymentJob
	wake      chan struct{}
	stop      context.CancelFunc
	done      chan struct{}
	mu        sync.Mutex
	scheduled map[int64]struct{}
	lifecycle sync.RWMutex
	stopped   bool
}

func NewPaymentService(repo repositories.PaymentRepository, workers, queueSize int, simulate PaymentSimulator) *PaymentService {
	ctx, stop := context.WithCancel(context.Background())
	s := &PaymentService{repo: repo, simulate: simulate, workers: workers, jobs: make(chan PaymentJob, queueSize), wake: make(chan struct{}, 1), stop: stop, done: make(chan struct{}), scheduled: make(map[int64]struct{})}
	go s.run(ctx)
	return s
}

// Pay ne bloque pas sur la simulation ou sur un canal plein.
func (s *PaymentService) Pay(ctx context.Context, orderID, buyerID int64) (*models.Order, error) {
	s.lifecycle.RLock()
	defer s.lifecycle.RUnlock()
	if s.stopped {
		return nil, ErrPaymentStopped
	}
	order, err := s.repo.BeginPayment(ctx, orderID, buyerID)
	if err != nil {
		return nil, err
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return order, nil
}

// Shutdown interdit les nouvelles demandes, arrête le dispatcher puis attend
// la fin des jobs déjà placés dans le canal. Le reliquat reste durable en base.
func (s *PaymentService) Shutdown() {
	s.lifecycle.Lock()
	s.stopped = true
	s.stop()
	s.lifecycle.Unlock()
	<-s.done
}

func (s *PaymentService) run(ctx context.Context) {
	defer close(s.done)
	var wg sync.WaitGroup
	for i := 0; i < s.workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range s.jobs {
				s.process(job)
			}
		}()
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			break
		}
		s.dispatch(ctx)
		select {
		case <-ctx.Done():
		case <-s.wake:
		case <-ticker.C:
		}
	}
	close(s.jobs)
	wg.Wait()
}

func (s *PaymentService) dispatch(ctx context.Context) {
	// Photographier le registre avant la lecture SQL. Un job terminé entre
	// cette lecture et l'envoi ne doit pas être planifié une seconde fois.
	s.mu.Lock()
	previous := make(map[int64]struct{}, len(s.scheduled))
	for id := range s.scheduled {
		previous[id] = struct{}{}
	}
	s.mu.Unlock()
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ids, err := s.repo.PendingPayments(queryCtx, cap(s.jobs)+s.workers)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("lecture des paiements en attente : %v", err)
		}
		return
	}
	for _, id := range ids {
		if _, ok := previous[id]; ok {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		if _, ok := s.scheduled[id]; ok {
			s.mu.Unlock()
			continue
		}
		s.scheduled[id] = struct{}{}
		select {
		case s.jobs <- PaymentJob{OrderID: id}:
			s.mu.Unlock()
		default:
			delete(s.scheduled, id)
			s.mu.Unlock()
			return
		}
	}
}

func (s *PaymentService) process(job PaymentJob) {
	defer func() { s.mu.Lock(); delete(s.scheduled, job.OrderID); s.mu.Unlock() }()
	accepted := s.simulate()
	// Le contexte du client n'est plus utilisé après la réponse HTTP.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := s.repo.FinishPayment(ctx, job.OrderID, accepted); err != nil {
		log.Printf("paiement %d à reprendre : %v", job.OrderID, err)
	}
	// En cas d'erreur, la commande reste pending et sera relue au prochain tick.
}
