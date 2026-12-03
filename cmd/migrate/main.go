package main

import (
	"context"
	"log"

	"dropzone/internal/config"
	"dropzone/internal/database"
)

func main() {
	cfg := config.Load()
	db, err := database.Open(context.Background(), cfg.DatabaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	if err := database.ApplyMigrations(context.Background(), db, "migrations"); err != nil {
		log.Fatal(err)
	}
	log.Print("Migrations appliquées")
}
