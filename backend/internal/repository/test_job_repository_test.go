package repository

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/database"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
)

func TestPostgresTestJobRepositoryClaimLocking(t *testing.T) {
	if os.Getenv("PERTAAS_PG_INTEGRATION") != "1" {
		t.Skip("set PERTAAS_PG_INTEGRATION=1 to run PostgreSQL queue locking test")
	}

	_ = config.LoadDotEnv("../../.env", ".env")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load() error: %v", err)
	}

	db, err := database.OpenPool(cfg.DB)
	if err != nil {
		t.Fatalf("database.OpenPool() error: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	if err := db.Ping(ctx); err != nil {
		t.Fatalf("db.Ping() error: %v", err)
	}

	userRepo := NewPostgresUserRepository(db.SQL())
	jobRepo := NewPostgresTestJobRepository(db.SQL())

	userID := uuid.NewString()
	email := "pg-lock-" + userID[:8] + "@example.com"
	if _, err := userRepo.Create(ctx, models.User{
		ID:           userID,
		Name:         "PG Lock Tester",
		Email:        email,
		PasswordHash: "hash",
	}); err != nil {
		t.Fatalf("create test user: %v", err)
	}
	defer func() {
		_, _ = db.SQL().ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	}()

	const totalJobs = 4
	for i := 0; i < totalJobs; i++ {
		_, err := jobRepo.Enqueue(ctx, models.TestJob{
			ID:     uuid.NewString(),
			UserID: userID,
			Configuration: models.TestJobConfigSnapshot{
				Name:            "PG Lock Test",
				URL:             "https://test.k6.io",
				Method:          "GET",
				VirtualUsers:    5,
				DurationSeconds: 10,
				TimeoutSeconds:  5,
				Headers:         map[string]string{},
				Auth:            models.TestAuthPreview{Type: "none"},
			},
		}, 10)
		if err != nil {
			t.Fatalf("Enqueue(%d) error: %v", i, err)
		}
	}

	queuedAfterEnqueue, activeAfterEnqueue, err := jobRepo.CountQueueAndActive(ctx)
	if err != nil {
		t.Fatalf("CountQueueAndActive() after enqueue error: %v", err)
	}
	if queuedAfterEnqueue < totalJobs {
		t.Fatalf("CountQueueAndActive() queued = %d, want >= %d", queuedAfterEnqueue, totalJobs)
	}

	var wg sync.WaitGroup
	claimedCh := make(chan string, totalJobs*2)
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				job, err := jobRepo.ClaimNextJob(ctx, 10, 10)
				if errors.Is(err, ErrNoQueuedJobs) {
					return
				}
				if err != nil {
					t.Errorf("ClaimNextJob() error: %v", err)
					return
				}
				claimedCh <- job.ID
			}
		}()
	}
	wg.Wait()
	close(claimedCh)

	claimed := make(map[string]int)
	for id := range claimedCh {
		claimed[id]++
		if claimed[id] > 1 {
			t.Fatalf("PostgreSQL FOR UPDATE SKIP LOCKED allowed duplicate claim of %s", id)
		}
	}
	if len(claimed) != totalJobs {
		t.Fatalf("claimed %d unique jobs from PostgreSQL, want %d", len(claimed), totalJobs)
	}

	_, activeAfterClaim, err := jobRepo.CountQueueAndActive(ctx)
	if err != nil {
		t.Fatalf("CountQueueAndActive() after claim error: %v", err)
	}
	if activeAfterClaim < totalJobs && activeAfterClaim <= activeAfterEnqueue {
		t.Fatalf("CountQueueAndActive() active = %d (before=%d), expected increase after claiming %d jobs", activeAfterClaim, activeAfterEnqueue, totalJobs)
	}
}
