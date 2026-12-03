package config

import "os"

// Config regroupe les paramètres nécessaires au démarrage de l'application.
type Config struct {
	Port        string
	DatabaseURL string
}

// Load lit la configuration depuis l'environnement.
func Load() Config {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	return Config{
		Port:        port,
		DatabaseURL: os.Getenv("DATABASE_URL"),
	}
}
