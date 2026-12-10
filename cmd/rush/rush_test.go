package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dropzone/internal/models"
)

func TestInvariant(t *testing.T) {
	for _, tc := range []struct {
		name  string
		s     models.DropStats
		valid bool
	}{
		{"cohérent", models.DropStats{InitialStock: 10, Reserved: 2, PaymentPending: 3, Paid: 4, Remaining: 1}, true},
		{"survente", models.DropStats{InitialStock: 1, Paid: 2}, false},
		{"perte", models.DropStats{InitialStock: 2, Paid: 1}, false},
		{"négatif", models.DropStats{InitialStock: 1, Reserved: -1, Remaining: 2}, false},
		{"overflow", models.DropStats{InitialStock: 1 << 62, Paid: 1 << 62, Remaining: 1 << 62}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if (checkInvariant(tc.s) == nil) != tc.valid {
				t.Fatal(tc.s)
			}
		})
	}
}

func TestParallelBound(t *testing.T) {
	var running, peak, done atomic.Int64
	parallel(80, 4, func(i int) {
		n := running.Add(1)
		for {
			old := peak.Load()
			if n <= old || peak.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(time.Millisecond)
		running.Add(-1)
		done.Add(1)
	})
	if peak.Load() > 4 || peak.Load() < 2 || done.Load() != 80 {
		t.Fatalf("peak=%d done=%d", peak.Load(), done.Load())
	}
}

func TestOptions(t *testing.T) {
	for _, args := range [][]string{{"-workers", "0"}, {"-buyers", "10001"}, {"-url", "ftp://localhost"}, {"-scenario", "unknown"}, {"-drop", "-1"}} {
		if _, err := parseOptions(args); err == nil {
			t.Fatalf("options acceptées : %v", args)
		}
	}
	if o, err := parseOptions([]string{"-url", "http://localhost:18083/", "-stock", "50"}); err != nil || o.base != "http://localhost:18083" || o.stock != 50 {
		t.Fatalf("%+v %v", o, err)
	}
}

// Serveur factice HTTP : les vrais verrous PostgreSQL sont testés dans les phases précédentes.
func mockRush(t *testing.T, stock int64, allowDuplicates bool) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	var last int64
	orders := map[int64]models.Order{}
	seen := map[int64]bool{}
	available := stock
	mux := http.NewServeMux()
	send := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		if v != nil {
			_ = json.NewEncoder(w).Encode(v)
		}
	}
	buyerID := func(r *http.Request) int64 {
		id, _ := strconv.ParseInt(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), 10, 64)
		return id
	}
	users := map[string]models.User{}
	mux.HandleFunc("POST /auth/register", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Email    string          `json:"email"`
			Password string          `json:"password"`
			Role     models.UserRole `json:"role"`
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || len(input.Password) < 12 || input.Email == "" {
			send(w, 400, nil)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if _, exists := users[input.Email]; exists {
			send(w, 409, nil)
			return
		}
		u := models.User{ID: int64(len(users) + 1), Email: input.Email, Role: input.Role}
		users[input.Email] = u
		send(w, 201, u)
	})
	mux.HandleFunc("POST /auth/login", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil {
			send(w, 400, nil)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		u, ok := users[input.Email]
		if !ok {
			send(w, 401, nil)
			return
		}
		send(w, 200, map[string]string{"token": fmt.Sprint(u.ID), "token_type": "Bearer"})
	})
	mux.HandleFunc("POST /drops", func(w http.ResponseWriter, r *http.Request) {
		var d models.Drop
		if json.NewDecoder(r.Body).Decode(&d) != nil || d.InitialStock != stock || d.PriceCents != 1000 || d.OpensAt.After(time.Now()) || d.ClosesAt == nil {
			send(w, 422, nil)
			return
		}
		d.ID = 1
		d.AvailableStock = stock
		d.Status = models.DropLive
		send(w, 201, d)
	})
	mux.HandleFunc("GET /drops/1/stats", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		s := models.DropStats{InitialStock: stock, Remaining: available}
		for _, o := range orders {
			switch o.Status {
			case models.OrderReserved:
				s.Reserved++
			case models.OrderPaymentPending:
				s.PaymentPending++
			case models.OrderPaid:
				s.Paid++
				s.RevenueCents += 1000
			}
		}
		send(w, 200, s)
	})
	mux.HandleFunc("POST /drops/1/orders", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		id := buyerID(r)
		if available == 0 || (!allowDuplicates && seen[id]) {
			send(w, 409, nil)
			return
		}
		last++
		available--
		o := models.Order{ID: last, DropID: 1, BuyerID: id, Status: models.OrderReserved}
		orders[last] = o
		seen[id] = true
		send(w, 201, o)
	})
	mux.HandleFunc("POST /orders/{id}/pay", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		o := orders[id]
		if o.BuyerID != buyerID(r) || o.Status != models.OrderReserved {
			send(w, 409, nil)
			return
		}
		o.Status = models.OrderPaymentPending
		orders[id] = o
		send(w, 202, o)
	})
	mux.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		o := orders[id]
		if o.BuyerID != buyerID(r) {
			send(w, 403, nil)
			return
		}
		if o.Status == models.OrderPaymentPending {
			if id%3 == 0 {
				o.Status = models.OrderPaymentFailed
				available++
			} else {
				o.Status = models.OrderPaid
			}
			orders[id] = o
		}
		send(w, 200, o)
	})
	return httptest.NewServer(mux)
}

func TestRushScenarios(t *testing.T) {
	for _, tc := range []struct {
		name               string
		n, stock, expected int
		duplicate, broken  bool
	}{
		{"500 acheteurs, 50 paires", 500, 50, 50, false, false},
		{"50 demandes du même acheteur", 50, 50, 1, true, false},
		{"doublons détectés", 50, 50, 1, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := mockRush(t, int64(tc.stock), tc.broken)
			defer srv.Close()
			c := newClient(srv.URL, 50)
			defer c.http.CloseIdleConnections()
			buyers := make([]account, tc.n)
			for i := range buyers {
				id := int64(i + 1)
				if tc.duplicate {
					id = 1
				}
				buyers[i] = account{ID: id, Token: fmt.Sprint(id)}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			err := runScenario(ctx, c, "seller", models.Drop{ID: 1, InitialStock: int64(tc.stock), Status: models.DropLive, PriceCents: 1000}, buyers, 50, tc.expected, 5*time.Second)
			if (err != nil) != tc.broken {
				t.Fatalf("erreur = %v", err)
			}
		})
	}
}

func TestReportAttempts(t *testing.T) {
	if _, err := reportAttempts([]attempt{{code: 500}}, time.Second); err == nil {
		t.Fatal("500 accepté")
	}
	if _, err := reportAttempts([]attempt{{code: 201, err: fmt.Errorf("JSON invalide")}}, time.Second); err == nil {
		t.Fatal("JSON invalide accepté")
	}
}

func TestAutomaticRush(t *testing.T) {
	for _, key := range []string{"RUSH_SELLER_TOKEN", "RUSH_SELLER_EMAIL", "RUSH_SELLER_PASSWORD"} {
		t.Setenv(key, "")
	}
	srv := mockRush(t, 5, false)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	o := options{base: srv.URL, scenario: "rush", buyers: 20, workers: 10, authWorkers: 4, stock: 5, timeout: 5 * time.Second}
	if err := run(ctx, o); err != nil {
		t.Fatal(err)
	}
}
