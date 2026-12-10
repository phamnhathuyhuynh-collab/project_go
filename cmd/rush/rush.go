package main

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"

	"dropzone/internal/models"
)

// Les indices sont distribués par channel. Chaque résultat possède un seul auteur.
func parallel(n, workers int, fn func(int)) {
	if n == 0 {
		return
	}
	if workers > n {
		workers = n
	}
	jobs := make(chan int, n)
	for i := 0; i < n; i++ {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := range jobs {
				fn(j)
			}
		}()
	}
	close(start)
	wg.Wait()
}

type attempt struct {
	buyer   account
	order   models.Order
	code    int
	err     error
	elapsed time.Duration
}

func reserveAll(ctx context.Context, c *apiClient, dropID int64, buyers []account, workers int) ([]attempt, time.Duration) {
	results := make([]attempt, len(buyers))
	start := time.Now()
	parallel(len(buyers), workers, func(i int) {
		a := attempt{buyer: buyers[i]}
		t := time.Now()
		a.code, a.err = c.request(ctx, http.MethodPost, dropPath(dropID)+"/orders", a.buyer.Token, nil, &a.order)
		a.elapsed = time.Since(t)
		results[i] = a
	})
	return results, time.Since(start)
}

func percentile(sorted []time.Duration, p int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	i := (len(sorted)*p+99)/100 - 1
	if i < 0 {
		i = 0
	}
	return sorted[i]
}

// Une erreur de transport est comptée à part : elle n'est jamais un refus métier.
func reportAttempts(results []attempt, elapsed time.Duration) ([]attempt, error) {
	counts := map[int]int{}
	var accepted []attempt
	var latencies []time.Duration
	var total time.Duration
	seenBuyer := map[int64]bool{}
	seenOrder := map[int64]bool{}
	var first error
	transportErrors := 0
	for _, a := range results {
		counts[a.code]++
		latencies = append(latencies, a.elapsed)
		total += a.elapsed
		if a.err != nil {
			transportErrors++
			if first == nil {
				first = a.err
			}
			continue
		}
		switch a.code {
		case 201:
			accepted = append(accepted, a)
			if a.order.ID < 1 || a.order.BuyerID != a.buyer.ID || a.order.Status != models.OrderReserved || seenBuyer[a.buyer.ID] || seenOrder[a.order.ID] {
				first = fmt.Errorf("commande invalide ou doublon : acheteur %d, commande %d", a.buyer.ID, a.order.ID)
			}
			seenBuyer[a.buyer.ID] = true
			seenOrder[a.order.ID] = true
		case 409:
		default:
			if first == nil {
				first = fmt.Errorf("code HTTP inattendu : %d", a.code)
			}
		}
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	fmt.Printf("Ruée : %d commandes envoyées en %v\n", len(results), elapsed.Round(time.Millisecond))
	fmt.Printf("  201 Created : %d\n  409 Conflict : %d\n  autres codes : %d\n  erreurs de transport/décodage (toutes fatales) : %d\n", counts[201], counts[409], len(results)-counts[201]-counts[409], transportErrors)
	if len(results) > 0 && elapsed > 0 {
		fmt.Printf("  %.1f req/s | latence moyenne %v | P50 %v | P95 %v | P99 %v\n", float64(len(results))/elapsed.Seconds(), (total / time.Duration(len(results))).Round(time.Microsecond), percentile(latencies, 50).Round(time.Microsecond), percentile(latencies, 95).Round(time.Microsecond), percentile(latencies, 99).Round(time.Microsecond))
	}
	return accepted, first
}

// Une somme sans dépassement d'entier : on soustrait chaque compteur du stock.
func checkInvariant(s models.DropStats) error {
	if s.InitialStock < 0 {
		return fmt.Errorf("stock initial négatif")
	}
	remaining := s.InitialStock
	for _, n := range []int64{s.Reserved, s.PaymentPending, s.Paid, s.Remaining} {
		if n < 0 || n > remaining {
			return fmt.Errorf("invariant du stock violé : %+v", s)
		}
		remaining -= n
	}
	if remaining != 0 {
		return fmt.Errorf("stock perdu : %+v", s)
	}
	return nil
}

func waitPayments(ctx context.Context, c *apiClient, accepted []attempt, workers int, dropID int64) (int, int, error) {
	// Les paiements ne sont lancés qu'après la ruée afin d'éviter le recyclage du stock.
	errs := make([]error, len(accepted))
	parallel(len(accepted), workers, func(i int) {
		a := accepted[i]
		var pending models.Order
		errs[i] = c.expect(ctx, http.MethodPost, orderPath(a.order.ID)+"/pay", a.buyer.Token, nil, &pending, 202)
		if errs[i] == nil && (pending.ID != a.order.ID || pending.BuyerID != a.buyer.ID || pending.DropID != dropID || pending.Status != models.OrderPaymentPending) {
			errs[i] = fmt.Errorf("réponse de paiement invalide : %d", a.order.ID)
		}
	})
	for _, err := range errs {
		if err != nil {
			return 0, 0, err
		}
	}
	fmt.Printf("Paiements lancés : %d\n", len(accepted))
	pending := append([]attempt(nil), accepted...)
	paid, failed := 0, 0
	for len(pending) > 0 {
		statuses := make([]models.OrderStatus, len(pending))
		errs = make([]error, len(pending))
		parallel(len(pending), workers, func(i int) {
			a := pending[i]
			var order models.Order
			errs[i] = c.expect(ctx, http.MethodGet, orderPath(a.order.ID), a.buyer.Token, nil, &order, 200)
			if errs[i] == nil && (order.ID != a.order.ID || order.BuyerID != a.buyer.ID || order.DropID != dropID) {
				errs[i] = fmt.Errorf("identité de commande incohérente")
			}
			statuses[i] = order.Status
		})
		next := make([]attempt, 0, len(pending))
		for i, status := range statuses {
			if errs[i] != nil {
				return paid, failed, errs[i]
			}
			switch status {
			case models.OrderPaid:
				paid++
			case models.OrderPaymentFailed:
				failed++
			case models.OrderPaymentPending:
				next = append(next, pending[i])
			default:
				return paid, failed, fmt.Errorf("statut après paiement inattendu : %s", status)
			}
		}
		pending = next
		if len(pending) > 0 {
			select {
			case <-ctx.Done():
				return paid, failed, ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
	}
	return paid, failed, nil
}

func runScenario(ctx context.Context, c *apiClient, seller string, drop models.Drop, buyers []account, workers, expected int, timeout time.Duration) error {
	fmt.Printf("\nDrop %d — %s | stock %d | %d requêtes\n", drop.ID, drop.Product, drop.InitialStock, len(buyers))
	baseline, err := c.stats(ctx, seller, drop.ID)
	if err != nil {
		return err
	}
	if err = checkInvariant(baseline); err != nil {
		return err
	}
	if baseline.InitialStock != drop.InitialStock || baseline.Reserved != 0 || baseline.PaymentPending != 0 || baseline.Paid != 0 || baseline.Remaining != drop.InitialStock || baseline.RevenueCents != 0 || drop.Status != models.DropLive {
		return fmt.Errorf("utiliser un drop live, avec tout son stock disponible et aucune commande active")
	}
	results, elapsed := reserveAll(ctx, c, drop.ID, buyers, workers)
	accepted, attemptErr := reportAttempts(results, elapsed)
	for _, a := range accepted {
		if a.order.DropID != drop.ID {
			return fmt.Errorf("commande sur un autre drop")
		}
	}
	after, err := c.stats(ctx, seller, drop.ID)
	if err != nil {
		return err
	}
	if err = checkInvariant(after); err != nil {
		return err
	}
	if attemptErr != nil {
		return attemptErr
	}
	if len(accepted) != expected || after.InitialStock != baseline.InitialStock || after.Reserved != int64(expected) || after.Remaining != baseline.InitialStock-int64(expected) || after.Paid != 0 || after.PaymentPending != 0 {
		return fmt.Errorf("résultat de la ruée inattendu : %d acceptées (attendu %d), stats=%+v ; vérifiez le TTL et l'absence de trafic externe", len(accepted), expected, after)
	}
	fmt.Println("Invariant après réservation : OK")
	payCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	paid, failed, err := waitPayments(payCtx, c, accepted, workers, drop.ID)
	if err != nil {
		return err
	}
	final, err := c.stats(ctx, seller, drop.ID)
	if err != nil {
		return err
	}
	if err = checkInvariant(final); err != nil {
		return err
	}
	if drop.PriceCents <= 0 || (paid > 0 && drop.PriceCents > int64(^uint64(0)>>1)/int64(paid)) {
		return fmt.Errorf("prix ou chiffre d'affaires invalide")
	}
	if paid+failed != expected || final.InitialStock != baseline.InitialStock || final.Reserved != 0 || final.PaymentPending != 0 || final.Paid != int64(paid) || final.Remaining != baseline.InitialStock-int64(paid) || final.RevenueCents != int64(paid)*drop.PriceCents {
		return fmt.Errorf("bilan incohérent : %+v, payées=%d refusées=%d", final, paid, failed)
	}
	fmt.Printf("Bilan du drop %d : stock %d · payées %d · refusées %d · restantes %d · revenu %d centimes\n", drop.ID, final.InitialStock, paid, failed, final.Remaining, final.RevenueCents)
	fmt.Printf("Invariant respecté : %d + %d + %d + %d = %d ; aucune survente détectée dans ce scénario.\n", final.Reserved, final.PaymentPending, final.Paid, final.Remaining, final.InitialStock)
	return nil
}
