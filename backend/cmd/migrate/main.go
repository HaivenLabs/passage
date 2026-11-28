package main

import (
	"context"
	"log/slog"
	"os"
)

import passagemigrations "github.com/haivenlabs/passage/backend"

func main() {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		slog.Error("migration_configuration_invalid", "error", "DATABASE_URL is required")
		os.Exit(2)
	}
	if err := passagemigrations.Run(context.Background(), databaseURL); err != nil {
		slog.Error("migrations_failed", "error", err)
		os.Exit(1)
	}
	slog.Info("migrations_completed")
}
