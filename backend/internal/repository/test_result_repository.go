package repository

import (
	"context"
	"database/sql"
	"encoding/json"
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
	actual_virtual_users, thresholds_passed, threshold_evaluation,
	test_started_at, test_ended_at, created_at`

// DashboardSummary aggregates test execution counts and average performance metrics for a user.
type DashboardSummary struct {
	TotalTests       int64            `json:"total_tests"`
	CompletedTests   int64            `json:"completed_tests"`
	FailedTests      int64            `json:"failed_tests"`
	RunningTests     int64            `json:"running_tests"`
	QueuedTests      int64            `json:"queued_tests"`
	CancelledTests   int64            `json:"cancelled_tests"`
	AverageLatency   float64          `json:"average_latency"`
	AverageErrorRate float64          `json:"average_error_rate"`
	RecentTests      []models.TestJob `json:"recent_tests"`
}

// TestResultRepository defines persistence operations for aggregated k6 performance metrics.
type TestResultRepository interface {
	CreateIfAbsent(ctx context.Context, result models.TestResult) (models.TestResult, bool, error)
	GetByJobID(ctx context.Context, jobID string) (models.TestResult, error)
	GetDashboardSummary(ctx context.Context, userID string) (DashboardSummary, error)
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
	evalJSON := "{}"
	if result.ThresholdEvaluation != nil {
		encoded, err := json.Marshal(result.ThresholdEvaluation)
		if err != nil {
			return models.TestResult{}, false, fmt.Errorf("encode threshold_evaluation: %w", err)
		}
		evalJSON = string(encoded)
	}

	query := `
		INSERT INTO test_results (
			id, job_id, total_requests, successful_requests, failed_requests,
			average_latency, min_latency, max_latency, median_latency,
			p90_latency, p95_latency, p99_latency,
			requests_per_second, error_rate, total_iterations,
			actual_virtual_users, thresholds_passed, threshold_evaluation,
			test_started_at, test_ended_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18::jsonb, $19, $20)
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
		evalJSON,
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

// GetDashboardSummary computes real aggregated metrics and recent activity for userID.
func (r *PostgresTestResultRepository) GetDashboardSummary(ctx context.Context, userID string) (DashboardSummary, error) {
	summary := DashboardSummary{
		RecentTests: make([]models.TestJob, 0),
	}

	const countsQuery = `
		SELECT
			COUNT(*)::bigint AS total_tests,
			COUNT(*) FILTER (WHERE status = 'COMPLETED')::bigint AS completed_tests,
			COUNT(*) FILTER (WHERE status IN ('FAILED', 'TIMED_OUT'))::bigint AS failed_tests,
			COUNT(*) FILTER (WHERE status = 'RUNNING')::bigint AS running_tests,
			COUNT(*) FILTER (WHERE status = 'QUEUED')::bigint AS queued_tests,
			COUNT(*) FILTER (WHERE status = 'CANCELLED')::bigint AS cancelled_tests
		FROM test_jobs
		WHERE user_id = $1`

	if err := r.db.QueryRowContext(ctx, countsQuery, userID).Scan(
		&summary.TotalTests,
		&summary.CompletedTests,
		&summary.FailedTests,
		&summary.RunningTests,
		&summary.QueuedTests,
		&summary.CancelledTests,
	); err != nil {
		return DashboardSummary{}, fmt.Errorf("query dashboard job counts: %w", err)
	}

	const avgQuery = `
		SELECT
			COALESCE(AVG(tr.average_latency), 0)::double precision,
			COALESCE(AVG(tr.error_rate), 0)::double precision
		FROM test_results tr
		INNER JOIN test_jobs tj ON tj.id = tr.job_id
		WHERE tj.user_id = $1`

	if err := r.db.QueryRowContext(ctx, avgQuery, userID).Scan(
		&summary.AverageLatency,
		&summary.AverageErrorRate,
	); err != nil {
		return DashboardSummary{}, fmt.Errorf("query dashboard averages: %w", err)
	}

	recentQuery := `
		SELECT ` + testJobColumns + `
		FROM test_jobs
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT 5`

	rows, err := r.db.QueryContext(ctx, recentQuery, userID)
	if err != nil {
		return DashboardSummary{}, fmt.Errorf("query recent tests: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		job, err := scanTestJobRow(rows)
		if err != nil {
			return DashboardSummary{}, err
		}
		summary.RecentTests = append(summary.RecentTests, job)
	}
	if err := rows.Err(); err != nil {
		return DashboardSummary{}, fmt.Errorf("iterate recent tests: %w", err)
	}

	return summary, nil
}

func scanTestResultRow(row rowScanner) (models.TestResult, error) {
	var res models.TestResult
	var evalRaw []byte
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
		&evalRaw,
		&res.TestStartedAt,
		&res.TestEndedAt,
		&res.CreatedAt,
	)
	if err != nil {
		return models.TestResult{}, err
	}
	if len(evalRaw) > 0 && string(evalRaw) != "{}" {
		var eval models.ThresholdEvaluation
		if err := json.Unmarshal(evalRaw, &eval); err != nil {
			return models.TestResult{}, fmt.Errorf("decode threshold_evaluation: %w", err)
		}
		if eval.Conditions == nil {
			eval.Conditions = make([]models.ThresholdConditionResult, 0)
		}
		if eval.Configured || len(eval.Conditions) > 0 {
			res.ThresholdEvaluation = &eval
		}
	}
	return res, nil
}
