package config

import (
	"fmt"
	"os"
	"time"
)

// Config regroupe les paramètres nécessaires au démarrage de l'application.
type Config struct {
	Port          string
	DatabaseURL   string
	JWTSecret     string
	JWTExpiration string
}

// Load lit la configuration depuis l'environnement.
func Load() Config {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	return Config{
		Port:          port,
		DatabaseURL:   os.Getenv("DATABASE_URL"),
		JWTSecret:     os.Getenv("JWT_SECRET"),
		JWTExpiration: envOrDefault("JWT_EXPIRATION", "24h"),
	}
}

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func (c Config) ValidateJWT() error {
	if len([]byte(c.JWTSecret)) < 32 {
		return fmt.Errorf("JWT_SECRET doit contenir au moins 32 octets")
	}
	duration, err := time.ParseDuration(c.JWTExpiration)
	if err != nil || duration <= 0 {
		return fmt.Errorf("JWT_EXPIRATION doit être une durée positive valide")
	}
	return nil
}
