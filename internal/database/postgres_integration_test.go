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
	ctx := context.Background()
	db := openTestDatabase(t, ctx)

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
	ctx := context.Background()
	db := openTestDatabase(t, ctx)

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

func TestPostgresDropCRUDListAndStats(t *testing.T) {
	ctx := context.Background()
	db := openTestDatabase(t, ctx)
	_, currentFile, _, _ := runtime.Caller(0)
	migrationsPath := filepath.Join(filepath.Dir(currentFile), "..", "..", "migrations")
	if err := database.ApplyMigrations(ctx, db, migrationsPath); err != nil {
		t.Fatalf("migrations : %v", err)
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	emailPrefix := "drop-test-" + suffix + "-"
	seller := &models.User{Email: emailPrefix + "seller@example.test", PasswordHash: "hash", Role: models.RoleSeller}
	users := repositories.NewUserRepository(db)
	if err := users.Create(ctx, seller); err != nil {
		t.Fatalf("créer le vendeur de test : %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM orders WHERE drop_id IN (SELECT id FROM drops WHERE seller_id = $1)`, seller.ID)
		_, _ = db.ExecContext(ctx, `DELETE FROM drops WHERE seller_id = $1`, seller.ID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE email LIKE $1`, emailPrefix+"%@example.test")
	})

	buyerIDs := make([]int64, 5)
	for i := range buyerIDs {
		buyer := &models.User{Email: fmt.Sprintf("%sbuyer-%d@example.test", emailPrefix, i), PasswordHash: "hash", Role: models.RoleBuyer}
		if err := users.Create(ctx, buyer); err != nil {
			t.Fatalf("créer l'acheteur %d : %v", i, err)
		}
		buyerIDs[i] = buyer.ID
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	dropRepository := repositories.NewDropRepository(db)
	service := services.NewDropService(dropRepository)
	baseline, err := service.List(ctx, "", 1, 100)
	if err != nil {
		t.Fatalf("lire le nombre initial de drops : %v", err)
	}
	baselineLive, err := service.List(ctx, models.DropLive, 1, 100)
	if err != nil {
		t.Fatalf("lire le nombre initial de drops live : %v", err)
	}
	create := func(product string, opensAt time.Time, closesAt *time.Time, stock int64) *models.Drop {
		t.Helper()
		drop, err := service.Create(ctx, seller.ID, services.DropInput{
			Product: product, Description: "Drop d'intégration", PriceCents: 2500,
			InitialStock: stock, OpensAt: opensAt, ClosesAt: closesAt,
		})
		if err != nil {
			t.Fatalf("créer %s : %v", product, err)
		}
		return drop
	}

	upcomingClose := now.Add(3 * time.Hour)
	upcoming := create("upcoming", now.Add(2*time.Hour), &upcomingClose, 10)
	live := create("live", now.Add(-time.Hour), nil, 5)
	soldOut := create("sold out", now.Add(-time.Hour), nil, 0)
	closedAt := now.Add(-time.Minute)
	closed := create("closed", now.Add(-2*time.Hour), &closedAt, 2)
	for _, test := range []struct {
		drop *models.Drop
		want models.DropStatus
	}{{upcoming, models.DropUpcoming}, {live, models.DropLive}, {soldOut, models.DropSoldOut}, {closed, models.DropClosed}} {
		got, err := service.Get(ctx, test.drop.ID)
		if err != nil || got.Status != test.want {
			t.Fatalf("statut pour %s = %v, err=%v, attendu %s", test.drop.Product, got, err, test.want)
		}
	}

	page, err := service.List(ctx, "", 1, 2)
	if err != nil || page.Total != baseline.Total+4 || len(page.Items) != 2 || page.Page != 1 || page.Limit != 2 {
		t.Fatalf("pagination inattendue : %#v, err=%v", page, err)
	}
	livePage, err := service.List(ctx, models.DropLive, 1, 20)
	containsLiveDrop := false
	for _, item := range livePage.Items {
		if item.ID == live.ID {
			containsLiveDrop = true
		}
	}
	if err != nil || livePage.Total != baselineLive.Total+1 || !containsLiveDrop {
		t.Fatalf("filtrage live incorrect : %#v, err=%v", livePage, err)
	}

	if _, err := db.ExecContext(ctx, `UPDATE drops SET available_stock = 7 WHERE id = $1`, upcoming.ID); err != nil {
		t.Fatal(err)
	}
	newInitialStock := int64(12)
	updated, err := service.Update(ctx, upcoming.ID, seller.ID, services.DropPatch{InitialStock: &newInitialStock})
	if err != nil || updated.InitialStock != 12 || updated.AvailableStock != 9 {
		t.Fatalf("modification non cohérente avec les unités déjà attribuées : %#v, err=%v", updated, err)
	}
	tooFew := int64(2)
	if _, err := service.Update(ctx, upcoming.ID, seller.ID, services.DropPatch{InitialStock: &tooFew}); !errors.Is(err, repositories.ErrDropStockConflict) {
		t.Fatalf("réduction sous le stock attribué non refusée : %v", err)
	}
	if _, err := service.Update(ctx, upcoming.ID, seller.ID+1, services.DropPatch{InitialStock: &newInitialStock}); !errors.Is(err, repositories.ErrDropNotOwner) {
		t.Fatalf("modification par un autre vendeur non refusée : %v", err)
	}
	if _, err := service.Update(ctx, live.ID, seller.ID, services.DropPatch{InitialStock: &newInitialStock}); !errors.Is(err, repositories.ErrDropAlreadyOpen) {
		t.Fatalf("modification après ouverture non refusée : %v", err)
	}
	if err := service.Delete(ctx, live.ID, seller.ID); !errors.Is(err, repositories.ErrDropAlreadyOpen) {
		t.Fatalf("suppression après ouverture non refusée : %v", err)
	}
	if err := service.Delete(ctx, upcoming.ID, seller.ID); err != nil {
		t.Fatalf("suppression avant ouverture : %v", err)
	}
	if _, err := service.Get(ctx, upcoming.ID); !errors.Is(err, repositories.ErrDropNotFound) {
		t.Fatalf("drop supprimé encore consultable : %v", err)
	}

	statsDrop, err := service.Create(ctx, seller.ID, services.DropInput{
		Product: "stats", PriceCents: 2500, InitialStock: 5, OpensAt: now.Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE drops SET available_stock = 1 WHERE id = $1`, statsDrop.ID); err != nil {
		t.Fatal(err)
	}
	for index, status := range []models.OrderStatus{
		models.OrderReserved, models.OrderPaymentPending, models.OrderPaid, models.OrderPaid, models.OrderPaymentFailed,
	} {
		if _, err := db.ExecContext(ctx,
			`INSERT INTO orders(drop_id, buyer_id, status) VALUES ($1, $2, $3)`,
			statsDrop.ID, buyerIDs[index], status,
		); err != nil {
			t.Fatalf("insérer la commande %d : %v", index, err)
		}
	}
	stats, err := service.Stats(ctx, statsDrop.ID, seller.ID)
	if err != nil || stats.InitialStock != 5 || stats.Reserved != 1 || stats.PaymentPending != 1 ||
		stats.Paid != 2 || stats.Remaining != 1 || stats.RevenueCents != 5000 {
		t.Fatalf("statistiques incorrectes : %#v, err=%v", stats, err)
	}
	if _, err := service.Stats(ctx, statsDrop.ID, seller.ID+1); !errors.Is(err, repositories.ErrDropNotOwner) {
		t.Fatalf("statistiques accessibles à un autre vendeur : %v", err)
	}
}

func openTestDatabase(t *testing.T, ctx context.Context) *sql.DB {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL absent : test d'intégration PostgreSQL ignoré")
	}
	parsedURL, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatalf("TEST_DATABASE_URL invalide : %v", err)
	}
	expectedName := strings.Trim(parsedURL.Path, "/")
	if expectedName == "dropzone" || !strings.HasSuffix(expectedName, "_test") {
		t.Fatalf("TEST_DATABASE_URL doit désigner une base dédiée finissant par _test, reçu %q", expectedName)
	}
	if developmentURL := os.Getenv("DATABASE_URL"); developmentURL != "" && developmentURL == databaseURL {
		t.Fatal("TEST_DATABASE_URL ne doit pas être identique à DATABASE_URL")
	}
	db, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connexion PostgreSQL : %v", err)
	}
	var actualName string
	if err := db.QueryRowContext(ctx, `SELECT current_database()`).Scan(&actualName); err != nil {
		_ = db.Close()
		t.Fatalf("vérifier le nom de la base de test : %v", err)
	}
	if actualName != expectedName || actualName == "dropzone" || !strings.HasSuffix(actualName, "_test") {
		_ = db.Close()
		t.Fatalf("refus d'écriture : TEST_DATABASE_URL annonce %q, PostgreSQL est connecté à %q", expectedName, actualName)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
