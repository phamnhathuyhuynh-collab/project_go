package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"dropzone/internal/config"
	"dropzone/internal/database"
	"dropzone/internal/handlers"
	"dropzone/internal/middleware"
	"dropzone/internal/models"
	"dropzone/internal/repositories"
	"dropzone/internal/services"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	cfg := config.Load()
	if err := cfg.ValidateJWT(); err != nil {
		return err
	}

	paymentConfig, err := config.LoadPayment()
	if err != nil {
		return err
	}

	expirationConfig, err := config.LoadExpiration()
	if err != nil {
		return err
	}

	db, err := database.Open(context.Background(), cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	// Authentification
	authService, err := services.NewAuthService(
		repositories.NewUserRepository(db),
		cfg.JWTSecret,
		cfg.JWTExpiration,
	)
	if err != nil {
		return err
	}
	authHandler := handlers.NewAuthHandler(authService)

	// Gestion des drops
	dropRepository := repositories.NewDropRepository(db)
	dropService := services.NewDropService(dropRepository)
	dropHandler := handlers.NewDropHandler(dropService)

	authenticate := middleware.Authenticate([]byte(cfg.JWTSecret))
	requireSeller := middleware.RequireRole(models.RoleSeller)
	requireBuyer := middleware.RequireRole(models.RoleBuyer)

	// Réserver le port avant de démarrer les workers (pas de traitement si le port est occupé).
	signalCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	listener, err := net.Listen("tcp", ":"+cfg.Port)
	if err != nil {
		return err
	}
	defer listener.Close()

	// Gestion des commandes
	orderRepository := repositories.NewOrderRepositoryWithTTL(db, expirationConfig.TTL)
	orderService := services.NewOrderService(orderRepository)
	orderHandler := handlers.NewOrderHandler(orderService)
	paymentService := services.NewPaymentService(orderRepository, paymentConfig.Workers, paymentConfig.QueueSize, services.SimulatePayment(paymentConfig.FailurePercent))
	defer paymentService.Shutdown()
	expirationService := services.NewExpirationService(orderRepository, expirationConfig.Interval)
	defer expirationService.Shutdown()
	paymentHandler := handlers.NewPaymentHandler(paymentService)

	mux := http.NewServeMux()

	// Routes publiques
	mux.HandleFunc("GET /health", handlers.Health)
	mux.HandleFunc("POST /auth/register", authHandler.Register)
	mux.HandleFunc("POST /auth/login", authHandler.Login)
	mux.HandleFunc("GET /drops", dropHandler.List)
	mux.HandleFunc("GET /drops/{id}", dropHandler.Get)

	// Routes vendeurs
	mux.Handle("POST /drops",
		authenticate(requireSeller(http.HandlerFunc(dropHandler.Create))))

	mux.Handle("PATCH /drops/{id}",
		authenticate(requireSeller(http.HandlerFunc(dropHandler.Update))))

	mux.Handle("DELETE /drops/{id}",
		authenticate(requireSeller(http.HandlerFunc(dropHandler.Delete))))

	mux.Handle("GET /drops/{id}/stats",
		authenticate(requireSeller(http.HandlerFunc(dropHandler.Stats))))

	// Routes commandes
	mux.Handle("POST /drops/{id}/orders",
		authenticate(requireBuyer(http.HandlerFunc(orderHandler.Reserve))))
	mux.Handle("GET /orders/{id}",
		authenticate(requireBuyer(http.HandlerFunc(orderHandler.Get))))
	mux.Handle("GET /me/orders", authenticate(http.HandlerFunc(orderHandler.List)))
	mux.Handle("POST /orders/{id}/cancel",
		authenticate(requireBuyer(http.HandlerFunc(orderHandler.Cancel))))

	mux.Handle("POST /orders/{id}/pay", authenticate(requireBuyer(http.HandlerFunc(paymentHandler.Pay))))

	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Printf("Serveur DropZone démarré sur le port %s (%d workers de paiement, réservation %s)", cfg.Port, paymentConfig.Workers, expirationConfig.TTL)
		serverErr <- server.Serve(listener)
	}()
	var runErr error
	select {
	case <-signalCtx.Done():
		log.Print("Arrêt du serveur : fin des requêtes et des paiements en cours")
	case err := <-serverErr:
		if !errors.Is(err, http.ErrServerClosed) {
			runErr = err
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		_ = server.Close()
		if runErr == nil {
			runErr = err
		}
	}
	// Le defer arrête et vide le pool avant la fermeture de PostgreSQL.
	return runErr
}
