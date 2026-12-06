package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/database"
	"github.com/kkxrthik/perfor_sas/backend/migrations"
)

func main() {
	logger := log.New(os.Stdout, "", log.LstdFlags|log.LUTC)

	steps := flag.Int("steps", 1, "number of migrations to roll back when running down")
	flag.Parse()

	args := flag.Args()
	if len(args) != 1 {
		logger.Fatalf("usage: migrate [-steps N] <up|down|status>")
	}
	command := args[0]

	if err := config.LoadDotEnv(); err != nil {
		logger.Fatalf("failed to load .env file: %v", err)
	}

	cfg, err := config.Load()
	if err != nil {
		logger.Fatalf("failed to load configuration: %v", err)
	}

	db, err := database.OpenPool(cfg.DB)
	if err != nil {
		logger.Fatalf("database configuration error: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := db.Ping(ctx); err != nil {
		logger.Fatalf("failed to connect to PostgreSQL: %v", err)
	}

	switch command {
	case "up":
		applied, err := database.MigrateUp(ctx, db.SQL(), migrations.Files)
		if err != nil {
			logger.Fatalf("migration up failed: %v", err)
		}
		logger.Printf("migrations up complete (%d applied) on %s", applied, db.SafeTarget())
	case "down":
		rolledBack, err := database.MigrateDown(ctx, db.SQL(), migrations.Files, *steps)
		if err != nil {
			logger.Fatalf("migration down failed: %v", err)
		}
		logger.Printf("migrations down complete (%d rolled back) on %s", rolledBack, db.SafeTarget())
	case "status":
		statuses, err := database.MigrationStatuses(ctx, db.SQL(), migrations.Files)
		if err != nil {
			logger.Fatalf("migration status failed: %v", err)
		}
		for _, s := range statuses {
			state := "pending"
			if s.Applied && s.AppliedAt != nil {
				state = fmt.Sprintf("applied at %s", s.AppliedAt.UTC().Format(time.RFC3339))
			}
			logger.Printf("version=%06d name=%s status=%s", s.Version, s.Name, state)
		}
	default:
		logger.Fatalf("unknown command %q: expected up, down, or status", command)
	}
}
