package main

import (
	"context"
	"log"
	"net/http"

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

	// Gestion des commandes
	orderService := services.NewOrderService(repositories.NewOrderRepository(db))
	orderHandler := handlers.NewOrderHandler(orderService)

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

	server := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: mux,
	}

	log.Printf("Serveur DropZone démarré sur le port %s", cfg.Port)

	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}

	return nil
}
