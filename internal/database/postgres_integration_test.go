package database_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"dropzone/internal/database"
	"dropzone/internal/models"
	"dropzone/internal/repositories"
	"dropzone/internal/services"
)

func TestPostgresRepositoriesAndConstraints(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL absent : test d'intégration PostgreSQL ignoré")
	}
	parsedURL, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatalf("TEST_DATABASE_URL invalide : %v", err)
	}
	if !strings.HasSuffix(strings.Trim(parsedURL.Path, "/"), "_test") {
		t.Fatalf("la base d'intégration doit avoir un nom finissant par _test, reçu %q", parsedURL.Path)
	}
	if developmentURL := os.Getenv("DATABASE_URL"); developmentURL != "" && developmentURL == databaseURL {
		t.Fatal("TEST_DATABASE_URL ne doit pas être identique à DATABASE_URL")
	}

	ctx := context.Background()
	db, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connexion PostgreSQL : %v", err)
	}
	defer db.Close()

	_, currentFile, _, _ := runtime.Caller(0)
	migrationsPath := filepath.Join(filepath.Dir(currentFile), "..", "..", "migrations")
	if err := database.ApplyMigrations(ctx, db, migrationsPath); err != nil {
		t.Fatalf("migrations : %v", err)
	}
	if err := database.ApplyMigrations(ctx, db, migrationsPath); err != nil {
		t.Fatalf("deuxième application des migrations : %v", err)
	}

	for _, table := range []string{"users", "drops", "orders"} {
		var exists bool
		if err := db.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema = 'public' AND table_name = $1)`, table,
		).Scan(&exists); err != nil || !exists {
			t.Fatalf("table %s absente (exists=%v, err=%v)", table, exists, err)
		}
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	seller := &models.User{Email: "seller-" + suffix + "@example.test", PasswordHash: "hash", Role: models.RoleSeller}
	buyer := &models.User{Email: "buyer-" + suffix + "@example.test", PasswordHash: "hash", Role: models.RoleBuyer}
	users := repositories.NewUserRepository(db)
	if err := users.Create(ctx, seller); err != nil {
		t.Fatalf("créer le vendeur : %v", err)
	}
	if err := users.Create(ctx, buyer); err != nil {
		t.Fatalf("créer l'acheteur : %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM orders WHERE buyer_id = $1`, buyer.ID)
		_, _ = db.ExecContext(ctx, `DELETE FROM drops WHERE seller_id = $1`, seller.ID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id IN ($1, $2)`, seller.ID, buyer.ID)
	})

	byEmail, err := users.FindByEmail(ctx, buyer.Email)
	if err != nil || byEmail.ID != buyer.ID {
		t.Fatalf("FindByEmail = %#v, err=%v", byEmail, err)
	}
	byID, err := users.FindByID(ctx, seller.ID)
	if err != nil || byID.Email != seller.Email {
		t.Fatalf("FindByID = %#v, err=%v", byID, err)
	}
	if _, err := users.FindByID(ctx, -1); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("FindByID absent err = %v, attendu sql.ErrNoRows", err)
	}

	duplicateEmail := &models.User{Email: buyer.Email, PasswordHash: "hash", Role: models.RoleBuyer}
	if err := users.Create(ctx, duplicateEmail); err == nil {
		t.Fatal("l'unicité de l'e-mail n'a pas été appliquée")
	}
	invalidRole := &models.User{Email: "invalid-" + suffix + "@example.test", PasswordHash: "hash", Role: "admin"}
	if err := users.Create(ctx, invalidRole); err == nil {
		t.Fatal("la contrainte de rôle n'a pas été appliquée")
	}

	drop := &models.Drop{
		SellerID: seller.ID, Product: "Paire de test", PriceCents: 12500,
		InitialStock: 2, AvailableStock: 2, OpensAt: time.Now().Add(time.Hour),
	}
	drops := repositories.NewDropRepository(db)
	if err := drops.Create(ctx, drop); err != nil {
		t.Fatalf("créer le drop : %v", err)
	}
	gotDrop, err := drops.FindByID(ctx, drop.ID)
	if err != nil || gotDrop.PriceCents != drop.PriceCents {
		t.Fatalf("FindByID drop = %#v, err=%v", gotDrop, err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO drops(seller_id, product, price_cents, initial_stock, available_stock, opens_at)
		 VALUES ($1, 'invalide', 0, 1, 1, now())`, seller.ID,
	); err == nil {
		t.Fatal("la contrainte de prix positif n'a pas été appliquée")
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO drops(seller_id, product, price_cents, initial_stock, available_stock, opens_at)
		 VALUES ($1, 'invalide', 100, 1, 2, now())`, seller.ID,
	); err == nil {
		t.Fatal("la contrainte de stock disponible n'a pas été appliquée")
	}

	if _, err := db.ExecContext(ctx,
		`INSERT INTO orders(drop_id, buyer_id, status) VALUES ($1, $2, $3)`,
		drop.ID, buyer.ID, models.OrderReserved,
	); err != nil {
		t.Fatalf("créer la commande de test : %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO orders(drop_id, buyer_id, status) VALUES ($1, $2, $3)`,
		drop.ID, buyer.ID, models.OrderPaid,
	); err == nil {
		t.Fatal("l'unicité d'une commande par acheteur et drop n'a pas été appliquée")
	}
	var orderID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM orders WHERE drop_id = $1 AND buyer_id = $2`, drop.ID, buyer.ID).Scan(&orderID); err != nil {
		t.Fatal(err)
	}
	gotOrder, err := repositories.NewOrderRepository(db).FindByID(ctx, orderID)
	if err != nil || gotOrder.Status != models.OrderReserved {
		t.Fatalf("FindByID order = %#v, err=%v", gotOrder, err)
	}
}

func TestPostgresConcurrentRegistration(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL absent : test d'intégration PostgreSQL ignoré")
	}
	parsedURL, err := url.Parse(databaseURL)
	if err != nil || !strings.HasSuffix(strings.Trim(parsedURL.Path, "/"), "_test") {
		t.Fatalf("TEST_DATABASE_URL doit désigner une base dédiée finissant par _test")
	}
	if developmentURL := os.Getenv("DATABASE_URL"); developmentURL != "" && developmentURL == databaseURL {
		t.Fatal("TEST_DATABASE_URL ne doit pas être identique à DATABASE_URL")
	}

	ctx := context.Background()
	db, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connexion PostgreSQL : %v", err)
	}
	defer db.Close()

	_, currentFile, _, _ := runtime.Caller(0)
	migrationsPath := filepath.Join(filepath.Dir(currentFile), "..", "..", "migrations")
	if err := database.ApplyMigrations(ctx, db, migrationsPath); err != nil {
		t.Fatalf("migrations : %v", err)
	}

	email := fmt.Sprintf("concurrent-%d@example.test", time.Now().UnixNano())
	t.Cleanup(func() { _, _ = db.ExecContext(ctx, `DELETE FROM users WHERE email = $1`, email) })
	userRepository := repositories.NewUserRepository(db)
	authService, err := services.NewAuthService(userRepository, "0123456789abcdef0123456789abcdef", "24h")
	if err != nil {
		t.Fatal(err)
	}
	var waitGroup sync.WaitGroup
	errorsChannel := make(chan error, 2)
	for i := 0; i < 2; i++ {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			_, err := authService.Register(ctx, email, "ExamplePassword123!", models.RoleBuyer)
			errorsChannel <- err
		}()
	}
	waitGroup.Wait()
	close(errorsChannel)

	created, duplicates := 0, 0
	for err := range errorsChannel {
		switch {
		case err == nil:
			created++
		case errors.Is(err, repositories.ErrDuplicateEmail):
			duplicates++
		default:
			t.Fatalf("erreur d'inscription concurrente inattendue : %v", err)
		}
	}
	if created != 1 || duplicates != 1 {
		t.Fatalf("inscriptions créées=%d, doublons=%d ; attendu 1 et 1", created, duplicates)
	}
	user, err := userRepository.FindByEmail(ctx, email)
	if err != nil {
		t.Fatal(err)
	}
	if user.PasswordHash == "ExamplePassword123!" {
		t.Fatal("le mot de passe a été stocké en clair")
	}
	if _, err := authService.Login(ctx, strings.ToUpper(email), "ExamplePassword123!"); err != nil {
		t.Fatalf("connexion avec le mot de passe correct : %v", err)
	}
	if _, err := authService.Login(ctx, email, "WrongPassword123!"); !errors.Is(err, services.ErrInvalidCredentials) {
		t.Fatalf("mauvais mot de passe : erreur %v", err)
	}
}
