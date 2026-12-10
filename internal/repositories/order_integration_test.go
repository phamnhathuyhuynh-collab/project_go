package repositories_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"dropzone/internal/models"
	"dropzone/internal/repositories"
)

// Une base dédiée et un schéma isolé : aucune donnée de développement n'est touchée.
func orderTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL absent")
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || !strings.HasSuffix(strings.TrimPrefix(u.Path, "/"), "_test") {
		t.Fatal("TEST_DATABASE_URL doit désigner une base PostgreSQL suffixée _test")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("ouvrir la base de test :", err)
	}
	t.Cleanup(func() { admin.Close() })
	var dbName string
	if err := admin.QueryRow(`SELECT current_database()`).Scan(&dbName); err != nil {
		t.Fatal(err)
	}
	if dbName != strings.TrimPrefix(u.Path, "/") || !strings.HasSuffix(dbName, "_test") {
		t.Fatal("base non dédiée")
	}
	schema := fmt.Sprintf("orders_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`); err != nil {
			t.Error(err)
		}
	})
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(20)
	for _, name := range []string{"001_initial_schema.sql", "002_add_drop_closes_at.sql"} {
		migration, err := os.ReadFile("../../migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(migration)); err != nil {
			t.Fatalf("migration %s : %v", name, err)
		}
	}
	return db
}

func TestPostgresOrderConcurrency(t *testing.T) {
	db := orderTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var seller int64
	if err := db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash,role) VALUES ('seller@test.invalid','test','seller') RETURNING id`).Scan(&seller); err != nil {
		t.Fatal(err)
	}
	rows, err := db.QueryContext(ctx, `INSERT INTO users(email,password_hash,role)
		SELECT 'buyer'||n||'@test.invalid','test','buyer' FROM generate_series(1,500) n RETURNING id`)
	if err != nil {
		t.Fatal(err)
	}
	var buyers []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		buyers = append(buyers, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	rows.Close()
	if len(buyers) != 500 {
		t.Fatalf("acheteurs : %d", len(buyers))
	}
	repo := repositories.NewOrderRepository(db)
	drops := repositories.NewDropRepository(db)
	makeDrop := func(stock int64, opens, closes time.Time) int64 {
		t.Helper()
		d := &models.Drop{SellerID: seller, Product: "Test", PriceCents: 1000, InitialStock: stock, OpensAt: opens, ClosesAt: &closes}
		if err := drops.Create(ctx, d); err != nil {
			t.Fatal(err)
		}
		return d.ID
	}
	now := time.Now()
	dropID := makeDrop(50, now.Add(-time.Hour), now.Add(time.Hour))
	var accepted atomic.Int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, buyer := range buyers {
		wg.Add(1)
		go func(buyer int64) {
			defer wg.Done()
			<-start
			_, err := repo.Reserve(ctx, dropID, buyer)
			if err == nil {
				accepted.Add(1)
			} else if !errors.Is(err, repositories.ErrOrderDropUnavailable) {
				t.Errorf("réservation : %v", err)
			}
		}(buyer)
	}
	close(start)
	wg.Wait()
	stats, _, err := drops.Stats(ctx, dropID)
	if err != nil || accepted.Load() != 50 || stats.Reserved != 50 || stats.Remaining != 0 {
		t.Fatalf("survente ou sous-vente : acceptées=%d stats=%+v err=%v", accepted.Load(), stats, err)
	}

	// Cinquante demandes simultanées du même acheteur, avec suffisamment de stock.
	duplicateDrop := makeDrop(50, now.Add(-time.Hour), now.Add(time.Hour))
	accepted.Store(0)
	start = make(chan struct{})
	var orderID atomic.Int64
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			order, err := repo.Reserve(ctx, duplicateDrop, buyers[0])
			if err == nil {
				accepted.Add(1)
				orderID.Store(order.ID)
			} else if !errors.Is(err, repositories.ErrOrderAlreadyExists) {
				t.Errorf("doublon : %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	stats, _, err = drops.Stats(ctx, duplicateDrop)
	if err != nil || accepted.Load() != 1 || stats.Reserved != 1 || stats.Remaining != 49 {
		t.Fatalf("doublons : acceptées=%d stats=%+v err=%v", accepted.Load(), stats, err)
	}
	if _, err := repo.Cancel(ctx, orderID.Load(), buyers[1]); !errors.Is(err, repositories.ErrOrderNotOwner) {
		t.Fatalf("annulation autre acheteur : %v", err)
	}

	// Annulations concurrentes : une seule restitution du stock.
	accepted.Store(0)
	start = make(chan struct{})
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := repo.Cancel(ctx, orderID.Load(), buyers[0])
			if err == nil {
				accepted.Add(1)
			} else if !errors.Is(err, repositories.ErrOrderNotReserved) {
				t.Errorf("annulation : %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	stats, _, err = drops.Stats(ctx, duplicateDrop)
	if err != nil || accepted.Load() != 1 || stats.Reserved != 0 || stats.Remaining != 50 {
		t.Fatalf("restitution : acceptées=%d stats=%+v err=%v", accepted.Load(), stats, err)
	}
	if _, err := repo.Reserve(ctx, duplicateDrop, buyers[0]); !errors.Is(err, repositories.ErrOrderAlreadyExists) {
		t.Fatalf("nouvelle tentative interdite : %v", err)
	}
	for _, id := range []int64{makeDrop(2, now.Add(time.Hour), now.Add(2*time.Hour)), makeDrop(2, now.Add(-2*time.Hour), now.Add(-time.Hour))} {
		if _, err := repo.Reserve(ctx, id, buyers[0]); !errors.Is(err, repositories.ErrOrderDropUnavailable) {
			t.Fatalf("drop non ouvert : %v", err)
		}
	}
}
