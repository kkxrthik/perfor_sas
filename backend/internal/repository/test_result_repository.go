package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/kkxrthik/perfor_sas/backend/internal/models"
)

// ErrTestResultNotFound indicates no test results exist for the requested job.
var ErrTestResultNotFound = errors.New("test result not found")

const testResultColumns = `id, job_id, total_requests, successful_requests, failed_requests,
	average_latency, min_latency, max_latency, median_latency,
	p90_latency, p95_latency, p99_latency,
	requests_per_second, error_rate, total_iterations,
	actual_virtual_users, thresholds_passed,
	test_started_at, test_ended_at, created_at`

// TestResultRepository defines persistence operations for aggregated k6 performance metrics.
type TestResultRepository interface {
	CreateIfAbsent(ctx context.Context, result models.TestResult) (models.TestResult, bool, error)
	GetByJobID(ctx context.Context, jobID string) (models.TestResult, error)
}

// PostgresTestResultRepository persists TestResult records in PostgreSQL.
type PostgresTestResultRepository struct {
	db *sql.DB
}

// NewPostgresTestResultRepository constructs a PostgreSQL-backed TestResultRepository.
func NewPostgresTestResultRepository(db *sql.DB) *PostgresTestResultRepository {
	return &PostgresTestResultRepository{db: db}
}

// CreateIfAbsent inserts a result for job_id once, returning (existing, false, nil) if already stored.
func (r *PostgresTestResultRepository) CreateIfAbsent(ctx context.Context, result models.TestResult) (models.TestResult, bool, error) {
	query := `
		INSERT INTO test_results (
			id, job_id, total_requests, successful_requests, failed_requests,
			average_latency, min_latency, max_latency, median_latency,
			p90_latency, p95_latency, p99_latency,
			requests_per_second, error_rate, total_iterations,
			actual_virtual_users, thresholds_passed,
			test_started_at, test_ended_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)
		ON CONFLICT (job_id) DO NOTHING
		RETURNING ` + testResultColumns

	created, err := scanTestResultRow(r.db.QueryRowContext(
		ctx,
		query,
		result.ID,
		result.JobID,
		result.TotalRequests,
		result.SuccessfulRequests,
		result.FailedRequests,
		result.AverageLatency,
		result.MinLatency,
		result.MaxLatency,
		result.MedianLatency,
		result.P90Latency,
		result.P95Latency,
		result.P99Latency,
		result.RequestsPerSecond,
		result.ErrorRate,
		result.TotalIterations,
		result.ActualVirtualUsers,
		result.ThresholdsPassed,
		result.TestStartedAt.UTC(),
		result.TestEndedAt.UTC(),
	))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			existing, getErr := r.GetByJobID(ctx, result.JobID)
			if getErr != nil {
				return models.TestResult{}, false, getErr
			}
			return existing, false, nil
		}
		return models.TestResult{}, false, fmt.Errorf("insert test result: %w", err)
	}
	return created, true, nil
}

// GetByJobID fetches the persisted TestResult associated with jobID.
func (r *PostgresTestResultRepository) GetByJobID(ctx context.Context, jobID string) (models.TestResult, error) {
	query := `
		SELECT ` + testResultColumns + `
		FROM test_results
		WHERE job_id = $1`

	res, err := scanTestResultRow(r.db.QueryRowContext(ctx, query, jobID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.TestResult{}, ErrTestResultNotFound
		}
		return models.TestResult{}, fmt.Errorf("get test result: %w", err)
	}
	return res, nil
}

func scanTestResultRow(row rowScanner) (models.TestResult, error) {
	var res models.TestResult
	err := row.Scan(
		&res.ID,
		&res.JobID,
		&res.TotalRequests,
		&res.SuccessfulRequests,
		&res.FailedRequests,
		&res.AverageLatency,
		&res.MinLatency,
		&res.MaxLatency,
		&res.MedianLatency,
		&res.P90Latency,
		&res.P95Latency,
		&res.P99Latency,
		&res.RequestsPerSecond,
		&res.ErrorRate,
		&res.TotalIterations,
		&res.ActualVirtualUsers,
		&res.ThresholdsPassed,
		&res.TestStartedAt,
		&res.TestEndedAt,
		&res.CreatedAt,
	)
	if err != nil {
		return models.TestResult{}, err
	}
	return res, nil
}
