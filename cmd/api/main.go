package main

import (
	"context"
	"log"
	"net/http"

	"dropzone/internal/config"
	"dropzone/internal/database"
	"dropzone/internal/handlers"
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
	authService, err := services.NewAuthService(repositories.NewUserRepository(db), cfg.JWTSecret, cfg.JWTExpiration)
	if err != nil {
		return err
	}
	authHandler := handlers.NewAuthHandler(authService)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handlers.Health)
	mux.HandleFunc("POST /auth/register", authHandler.Register)
	mux.HandleFunc("POST /auth/login", authHandler.Login)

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
