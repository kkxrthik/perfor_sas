package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
)

var (
	// ErrTestJobNotFound indicates no job matched the given ID.
	ErrTestJobNotFound = errors.New("test job not found")
	// ErrNoQueuedJobs indicates no claimable job is currently available under concurrency limits.
	ErrNoQueuedJobs = errors.New("no queued jobs available")
	// ErrInvalidJobTransition indicates an illegal job state transition was attempted.
	ErrInvalidJobTransition = errors.New("invalid job state transition")
	// ErrConcurrencyLimitExceeded indicates the user has reached their active job limit.
	ErrConcurrencyLimitExceeded = errors.New("active job concurrency limit exceeded")
	// ErrJobForbidden indicates the caller does not own the requested job.
	ErrJobForbidden = errors.New("forbidden")
)

const (
	jobClaimAdvisoryLockKey int64 = 74829103
	testJobColumns                = `id, user_id, endpoint_id, configuration, encrypted_secrets, status, error_message, stdout, stderr, exit_code, k8s_namespace, k8s_job_name, k8s_pod_name, created_at, started_at, completed_at`
)

// K8sMetadataStore persists Kubernetes Job and Pod identifiers for active test jobs and supports reconciliation.
type K8sMetadataStore interface {
	UpdateK8sMetadata(ctx context.Context, jobID, namespace, k8sJobName, k8sPodName string) error
	ListActiveK8sJobs(ctx context.Context) ([]models.TestJob, error)
}

// DistributedWorkerStore persists parent-child Kubernetes execution state.
type DistributedWorkerStore interface {
	ListDistributedWorkers(ctx context.Context, parentJobID string) ([]models.DistributedWorkerJob, error)
	SaveDistributedWorkerResult(ctx context.Context, worker models.DistributedWorkerJob) error
	UpdateDistributedWorkerK8sMetadata(ctx context.Context, workerID, namespace, jobName, podName string) error
	ListActiveDistributedParents(ctx context.Context) ([]models.TestJob, error)
	SetDistributedStartAt(ctx context.Context, parentJobID string, startAt time.Time) error
}

// TestJobRepository defines persistent queue and lifecycle operations for test jobs.
type TestJobRepository interface {
	Enqueue(ctx context.Context, job models.TestJob, maxActivePerUser int) (models.TestJob, error)
	ListByUser(ctx context.Context, userID string) ([]models.TestJob, error)
	GetByID(ctx context.Context, id string) (models.TestJob, error)
	ClaimNextJob(ctx context.Context, maxGlobalRunning, maxPerUserRunning int) (models.TestJob, error)
	CancelByOwner(ctx context.Context, jobID, userID string) (models.TestJob, error)
	TransitionStatus(ctx context.Context, jobID string, from, to models.JobStatus, errorMessage string) (models.TestJob, error)
	SaveExecutionResult(ctx context.Context, jobID string, to models.JobStatus, stdout, stderr string, exitCode *int, errorMessage string) (models.TestJob, error)
}

// PostgresTestJobRepository implements TestJobRepository with PostgreSQL transactional locking.
type PostgresTestJobRepository struct {
	db *sql.DB
}

// NewPostgresTestJobRepository constructs a PostgreSQL-backed TestJobRepository.
func NewPostgresTestJobRepository(db *sql.DB) *PostgresTestJobRepository {
	return &PostgresTestJobRepository{db: db}
}

// Enqueue atomically verifies the user's active job quota and inserts a new QUEUED job.
func (r *PostgresTestJobRepository) Enqueue(ctx context.Context, job models.TestJob, maxActivePerUser int) (models.TestJob, error) {
	if existing, err := r.GetByID(ctx, job.ID); err == nil {
		if existing.UserID == job.UserID {
			return existing, nil
		}
		return models.TestJob{}, ErrJobForbidden
	}
	cfgBytes, err := json.Marshal(job.Configuration)
	if err != nil {
		return models.TestJob{}, fmt.Errorf("encode job configuration: %w", err)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return models.TestJob{}, fmt.Errorf("begin enqueue tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if maxActivePerUser > 0 {
		// Serialize per-user quota checks across concurrent submissions.
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, job.UserID); err != nil {
			return models.TestJob{}, fmt.Errorf("acquire user enqueue lock: %w", err)
		}

		var activeCount int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM test_jobs WHERE user_id = $1 AND status IN ('QUEUED', 'RUNNING')`,
			job.UserID,
		).Scan(&activeCount); err != nil {
			return models.TestJob{}, fmt.Errorf("count active user jobs: %w", err)
		}
		if activeCount >= maxActivePerUser {
			return models.TestJob{}, ErrConcurrencyLimitExceeded
		}
	}

	insertQuery := `
		INSERT INTO test_jobs (
			id, user_id, endpoint_id, configuration, encrypted_secrets, status, error_message
		)
		VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7)
		RETURNING ` + testJobColumns

	created, err := scanTestJobRow(tx.QueryRowContext(
		ctx,
		insertQuery,
		job.ID,
		job.UserID,
		job.EndpointID,
		string(cfgBytes),
		job.EncryptedSecrets,
		string(models.JobStatusQueued),
		job.ErrorMessage,
	))
	if err != nil {
		// Scheduler retries use a stable job ID. If the first attempt committed before
		// its history write, return that owned job instead of creating another run.
		if existing, getErr := r.GetByID(ctx, job.ID); getErr == nil && existing.UserID == job.UserID {
			return existing, nil
		}
		return models.TestJob{}, fmt.Errorf("insert test job: %w", err)
	}
	if job.Configuration.Distributed != nil {
		if len(job.Configuration.Distributed.Allocations) != job.Configuration.Distributed.WorkerCount {
			return models.TestJob{}, fmt.Errorf("distributed allocation count does not match worker count")
		}
		for idx, vus := range job.Configuration.Distributed.Allocations {
			if vus < 1 {
				return models.TestJob{}, fmt.Errorf("invalid distributed worker allocation")
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO distributed_test_workers(id,parent_job_id,worker_index,virtual_users,status) VALUES($1,$2,$3,$4,'QUEUED')`, uuid.NewString(), job.ID, idx+1, vus); err != nil {
				return models.TestJob{}, fmt.Errorf("create distributed worker allocation: %w", err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return models.TestJob{}, fmt.Errorf("commit enqueue tx: %w", err)
	}
	return created, nil
}

// ListByUser returns all test jobs owned by userID ordered newest first.
func (r *PostgresTestJobRepository) ListByUser(ctx context.Context, userID string) ([]models.TestJob, error) {
	query := `
		SELECT ` + testJobColumns + `
		FROM test_jobs
		WHERE user_id = $1
		ORDER BY created_at DESC`

	rows, err := r.db.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("list test jobs: %w", err)
	}
	defer rows.Close()

	jobs := make([]models.TestJob, 0)
	for rows.Next() {
		job, err := scanTestJobRow(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate test jobs: %w", err)
	}
	return jobs, nil
}

// GetByID fetches a test job by UUID.
func (r *PostgresTestJobRepository) GetByID(ctx context.Context, id string) (models.TestJob, error) {
	query := `
		SELECT ` + testJobColumns + `
		FROM test_jobs
		WHERE id = $1`

	job, err := scanTestJobRow(r.db.QueryRowContext(ctx, query, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.TestJob{}, ErrTestJobNotFound
		}
		return models.TestJob{}, err
	}
	return job, nil
}

// ClaimNextJob atomically claims the oldest eligible QUEUED job using FOR UPDATE SKIP LOCKED
// while enforcing global and per-user running concurrency limits.
func (r *PostgresTestJobRepository) ClaimNextJob(ctx context.Context, maxGlobalRunning, maxPerUserRunning int) (models.TestJob, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return models.TestJob{}, fmt.Errorf("begin claim tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if maxGlobalRunning > 0 || maxPerUserRunning > 0 {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, jobClaimAdvisoryLockKey); err != nil {
			return models.TestJob{}, fmt.Errorf("acquire claim advisory lock: %w", err)
		}
	}

	if maxGlobalRunning > 0 {
		var globalRunning int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM test_jobs WHERE status = 'RUNNING'`).Scan(&globalRunning); err != nil {
			return models.TestJob{}, fmt.Errorf("count global running jobs: %w", err)
		}
		if globalRunning >= maxGlobalRunning {
			return models.TestJob{}, ErrNoQueuedJobs
		}
	}

	var selectQuery string
	var args []any
	if maxPerUserRunning > 0 {
		selectQuery = `
			SELECT tj.id
			FROM test_jobs tj
			WHERE tj.status = 'QUEUED'
			  AND (
				SELECT COUNT(*)
				FROM test_jobs r
				WHERE r.user_id = tj.user_id AND r.status = 'RUNNING'
			  ) < $1
			ORDER BY tj.created_at ASC
			FOR UPDATE OF tj SKIP LOCKED
			LIMIT 1`
		args = []any{maxPerUserRunning}
	} else {
		selectQuery = `
			SELECT tj.id
			FROM test_jobs tj
			WHERE tj.status = 'QUEUED'
			ORDER BY tj.created_at ASC
			FOR UPDATE OF tj SKIP LOCKED
			LIMIT 1`
	}

	var jobID string
	if err := tx.QueryRowContext(ctx, selectQuery, args...).Scan(&jobID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.TestJob{}, ErrNoQueuedJobs
		}
		return models.TestJob{}, fmt.Errorf("select queued job: %w", err)
	}

	claimUpdate := `
		UPDATE test_jobs
		SET status = 'RUNNING',
		    started_at = NOW()
		WHERE id = $1 AND status = 'QUEUED'
		RETURNING ` + testJobColumns

	claimed, err := scanTestJobRow(tx.QueryRowContext(ctx, claimUpdate, jobID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.TestJob{}, ErrNoQueuedJobs
		}
		return models.TestJob{}, fmt.Errorf("mark job running: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return models.TestJob{}, fmt.Errorf("commit claim tx: %w", err)
	}
	return claimed, nil
}

// CancelByOwner safely transitions a QUEUED or RUNNING job to CANCELLED when requested by its owner.
func (r *PostgresTestJobRepository) CancelByOwner(ctx context.Context, jobID, userID string) (models.TestJob, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return models.TestJob{}, fmt.Errorf("begin cancel tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	lockQuery := `
		SELECT ` + testJobColumns + `
		FROM test_jobs
		WHERE id = $1
		FOR UPDATE`

	existing, err := scanTestJobRow(tx.QueryRowContext(ctx, lockQuery, jobID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.TestJob{}, ErrTestJobNotFound
		}
		return models.TestJob{}, err
	}

	if existing.UserID != userID {
		return models.TestJob{}, ErrJobForbidden
	}

	if !models.CanTransition(existing.Status, models.JobStatusCancelled) {
		return models.TestJob{}, fmt.Errorf("%w: cannot cancel job in status %s", ErrInvalidJobTransition, existing.Status)
	}

	updateQuery := `
		UPDATE test_jobs
		SET status = 'CANCELLED',
		    completed_at = NOW()
		WHERE id = $1 AND status IN ('QUEUED', 'RUNNING')
		RETURNING ` + testJobColumns

	cancelled, err := scanTestJobRow(tx.QueryRowContext(ctx, updateQuery, jobID))
	if err != nil {
		return models.TestJob{}, fmt.Errorf("update cancelled job: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return models.TestJob{}, fmt.Errorf("commit cancel tx: %w", err)
	}
	return cancelled, nil
}

// TransitionStatus atomically advances a job from `from` to `to`, setting timestamps appropriately.
func (r *PostgresTestJobRepository) TransitionStatus(ctx context.Context, jobID string, from, to models.JobStatus, errorMessage string) (models.TestJob, error) {
	if !models.CanTransition(from, to) {
		return models.TestJob{}, fmt.Errorf("%w: %s -> %s", ErrInvalidJobTransition, from, to)
	}

	query := `
		UPDATE test_jobs
		SET status = $3,
		    error_message = CASE WHEN $4 <> '' THEN $4 ELSE error_message END,
		    started_at = CASE WHEN $3 = 'RUNNING' AND started_at IS NULL THEN NOW() ELSE started_at END,
		    completed_at = CASE WHEN $3 IN ('COMPLETED', 'FAILED', 'CANCELLED', 'TIMED_OUT') THEN NOW() ELSE completed_at END
		WHERE id = $1 AND status = $2
		RETURNING ` + testJobColumns

	updated, err := scanTestJobRow(r.db.QueryRowContext(ctx, query, jobID, string(from), string(to), errorMessage))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			if _, getErr := r.GetByID(ctx, jobID); errors.Is(getErr, ErrTestJobNotFound) {
				return models.TestJob{}, ErrTestJobNotFound
			}
			return models.TestJob{}, fmt.Errorf("%w: job is no longer in status %s", ErrInvalidJobTransition, from)
		}
		return models.TestJob{}, fmt.Errorf("transition job status: %w", err)
	}
	return updated, nil
}

// SaveExecutionResult persists k6 stdout/stderr/exit_code and transitions RUNNING jobs to `to`.
// If the job was already cancelled concurrently, CANCELLED status and completed_at are preserved.
func (r *PostgresTestJobRepository) SaveExecutionResult(
	ctx context.Context,
	jobID string,
	to models.JobStatus,
	stdout, stderr string,
	exitCode *int,
	errorMessage string,
) (models.TestJob, error) {
	if !to.IsTerminal() {
		return models.TestJob{}, fmt.Errorf("%w: execution result target status %s must be terminal", ErrInvalidJobTransition, to)
	}

	query := `
		UPDATE test_jobs
		SET status = CASE WHEN status = 'CANCELLED' THEN 'CANCELLED' ELSE $2 END,
		    stdout = $3,
		    stderr = $4,
		    exit_code = $5,
		    error_message = CASE WHEN status = 'CANCELLED' THEN error_message WHEN $6 <> '' THEN $6 ELSE error_message END,
		    completed_at = COALESCE(completed_at, NOW())
		WHERE id = $1 AND status IN ('RUNNING', 'CANCELLED')
		RETURNING ` + testJobColumns

	var codeVal sql.NullInt64
	if exitCode != nil {
		codeVal = sql.NullInt64{Int64: int64(*exitCode), Valid: true}
	}

	updated, err := scanTestJobRow(r.db.QueryRowContext(ctx, query, jobID, string(to), stdout, stderr, codeVal, errorMessage))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			if _, getErr := r.GetByID(ctx, jobID); errors.Is(getErr, ErrTestJobNotFound) {
				return models.TestJob{}, ErrTestJobNotFound
			}
			return models.TestJob{}, ErrInvalidJobTransition
		}
		return models.TestJob{}, fmt.Errorf("save execution result: %w", err)
	}
	return updated, nil
}

// UpdateK8sMetadata records the Kubernetes namespace, Job name, and Pod name for an active test job.
func (r *PostgresTestJobRepository) UpdateK8sMetadata(ctx context.Context, jobID, namespace, k8sJobName, k8sPodName string) error {
	query := `
		UPDATE test_jobs
		SET k8s_namespace = CASE WHEN $2 <> '' THEN $2 ELSE k8s_namespace END,
		    k8s_job_name  = CASE WHEN $3 <> '' THEN $3 ELSE k8s_job_name END,
		    k8s_pod_name  = CASE WHEN $4 <> '' THEN $4 ELSE k8s_pod_name END
		WHERE id = $1`
	res, err := r.db.ExecContext(ctx, query, jobID, namespace, k8sJobName, k8sPodName)
	if err != nil {
		return fmt.Errorf("update k8s metadata: %w", err)
	}
	affected, err := res.RowsAffected()
	if err == nil && affected == 0 {
		return ErrTestJobNotFound
	}
	return nil
}

// CountQueueAndActive returns the current number of QUEUED and RUNNING test jobs in PostgreSQL.
func (r *PostgresTestJobRepository) CountQueueAndActive(ctx context.Context) (queued int, active int, err error) {
	query := `
		SELECT
			COALESCE(COUNT(*) FILTER (WHERE status = 'QUEUED'), 0),
			COALESCE(COUNT(*) FILTER (WHERE status = 'RUNNING'), 0)
		FROM test_jobs
		WHERE status IN ('QUEUED', 'RUNNING')`
	if err := r.db.QueryRowContext(ctx, query).Scan(&queued, &active); err != nil {
		return 0, 0, fmt.Errorf("count queued and active jobs: %w", err)
	}
	return queued, active, nil
}

// ListActiveK8sJobs returns RUNNING jobs that are tracked against a Kubernetes Job for startup/periodic reconciliation.
func (r *PostgresTestJobRepository) ListActiveK8sJobs(ctx context.Context) ([]models.TestJob, error) {
	query := `
		SELECT ` + testJobColumns + `
		FROM test_jobs
		WHERE status = 'RUNNING' AND k8s_job_name <> ''
		ORDER BY started_at ASC NULLS LAST, created_at ASC`
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("list active k8s jobs: %w", err)
	}
	defer rows.Close()

	var jobs []models.TestJob
	for rows.Next() {
		job, scanErr := scanTestJobRow(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan active k8s job: %w", scanErr)
		}
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active k8s jobs: %w", err)
	}
	return jobs, nil
}

func scanTestJobRow(row rowScanner) (models.TestJob, error) {
	var job models.TestJob
	var endpointID sql.NullString
	var cfgRaw []byte
	var statusStr string
	var exitCode sql.NullInt64
	var startedAt sql.NullTime
	var completedAt sql.NullTime

	err := row.Scan(
		&job.ID,
		&job.UserID,
		&endpointID,
		&cfgRaw,
		&job.EncryptedSecrets,
		&statusStr,
		&job.ErrorMessage,
		&job.Stdout,
		&job.Stderr,
		&exitCode,
		&job.K8sNamespace,
		&job.K8sJobName,
		&job.K8sPodName,
		&job.CreatedAt,
		&startedAt,
		&completedAt,
	)
	if err != nil {
		return models.TestJob{}, err
	}

	if endpointID.Valid {
		epID := endpointID.String
		job.EndpointID = &epID
	}
	job.Status = models.JobStatus(statusStr)
	if exitCode.Valid {
		code := int(exitCode.Int64)
		job.ExitCode = &code
	}
	if startedAt.Valid {
		t := startedAt.Time
		job.StartedAt = &t
	}
	if completedAt.Valid {
		t := completedAt.Time
		job.CompletedAt = &t
	}
	if len(cfgRaw) > 0 {
		if err := json.Unmarshal(cfgRaw, &job.Configuration); err != nil {
			return models.TestJob{}, fmt.Errorf("decode job configuration: %w", err)
		}
	}
	if job.Configuration.Headers == nil {
		job.Configuration.Headers = map[string]string{}
	}
	return job, nil
}

func (r *PostgresTestJobRepository) ListDistributedWorkers(ctx context.Context, parentID string) ([]models.DistributedWorkerJob, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,parent_job_id,worker_index,virtual_users,status,k8s_namespace,k8s_job_name,k8s_pod_name,stdout,stderr,metrics,exit_code,started_at,completed_at FROM distributed_test_workers WHERE parent_job_id=$1 ORDER BY worker_index`, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.DistributedWorkerJob{}
	for rows.Next() {
		w, e := scanDistributedWorker(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, w)
	}
	return out, rows.Err()
}
func scanDistributedWorker(row rowScanner) (models.DistributedWorkerJob, error) {
	var w models.DistributedWorkerJob
	var status string
	var code sql.NullInt64
	var started, completed sql.NullTime
	var metrics []byte
	err := row.Scan(&w.ID, &w.ParentJobID, &w.WorkerIndex, &w.VirtualUsers, &status, &w.Namespace, &w.K8sJobName, &w.PodName, &w.Stdout, &w.Stderr, &metrics, &code, &started, &completed)
	if err != nil {
		return w, err
	}
	w.Status = models.JobStatus(status)
	if len(metrics) > 0 {
		var value models.DistributedWorkerMetrics
		if err := json.Unmarshal(metrics, &value); err == nil {
			w.Metrics = &value
		}
	}
	if code.Valid {
		v := int(code.Int64)
		w.ExitCode = &v
	}
	if started.Valid {
		w.StartedAt = &started.Time
	}
	if completed.Valid {
		w.CompletedAt = &completed.Time
	}
	return w, nil
}
func (r *PostgresTestJobRepository) UpdateDistributedWorkerK8sMetadata(ctx context.Context, id, ns, jobName, podName string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE distributed_test_workers SET k8s_namespace=CASE WHEN $2<>'' THEN $2 ELSE k8s_namespace END,k8s_job_name=CASE WHEN $3<>'' THEN $3 ELSE k8s_job_name END,k8s_pod_name=CASE WHEN $4<>'' THEN $4 ELSE k8s_pod_name END,status=CASE WHEN status='QUEUED' THEN 'RUNNING' ELSE status END,started_at=COALESCE(started_at,NOW()) WHERE id=$1`, id, ns, jobName, podName)
	return err
}
func (r *PostgresTestJobRepository) SaveDistributedWorkerResult(ctx context.Context, w models.DistributedWorkerJob) error {
	var metrics any
	if w.Metrics != nil {
		encoded, err := json.Marshal(w.Metrics)
		if err != nil {
			return err
		}
		metrics = string(encoded)
	}
	_, err := r.db.ExecContext(ctx, `UPDATE distributed_test_workers SET status=$2,stdout=$3,stderr=$4,metrics=$5::jsonb,exit_code=$6,started_at=COALESCE(started_at,$7,NOW()),completed_at=COALESCE($8,NOW()) WHERE id=$1`, w.ID, string(w.Status), w.Stdout, w.Stderr, metrics, w.ExitCode, w.StartedAt, w.CompletedAt)
	return err
}
func (r *PostgresTestJobRepository) ListActiveDistributedParents(ctx context.Context) ([]models.TestJob, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+testJobColumns+` FROM test_jobs WHERE status='RUNNING' AND configuration ? 'distributed' ORDER BY started_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.TestJob{}
	for rows.Next() {
		j, e := scanTestJobRow(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, j)
	}
	return out, rows.Err()
}
func (r *PostgresTestJobRepository) SetDistributedStartAt(ctx context.Context, parentID string, startAt time.Time) error {
	raw, _ := json.Marshal(startAt.UTC())
	_, err := r.db.ExecContext(ctx, `UPDATE test_jobs SET configuration=jsonb_set(configuration,'{distributed,start_at}',$2::jsonb,true) WHERE id=$1 AND configuration ? 'distributed'`, parentID, string(raw))
	return err
}
