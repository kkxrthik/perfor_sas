package models

import (
	"fmt"
	"time"
)

// JobStatus represents the lifecycle state of a performance test job.
type JobStatus string

const (
	JobStatusQueued    JobStatus = "QUEUED"
	JobStatusRunning   JobStatus = "RUNNING"
	JobStatusCompleted JobStatus = "COMPLETED"
	JobStatusFailed    JobStatus = "FAILED"
	JobStatusCancelled JobStatus = "CANCELLED"
	JobStatusTimedOut  JobStatus = "TIMED_OUT"
)

// IsTerminal reports whether s is a final job state that cannot transition further.
func (s JobStatus) IsTerminal() bool {
	switch s {
	case JobStatusCompleted, JobStatusFailed, JobStatusCancelled, JobStatusTimedOut:
		return true
	default:
		return false
	}
}

// CanTransition reports whether a job may safely move from `from` to `to`.
func CanTransition(from, to JobStatus) bool {
	switch from {
	case JobStatusQueued:
		return to == JobStatusRunning || to == JobStatusCancelled
	case JobStatusRunning:
		return to == JobStatusCompleted || to == JobStatusFailed || to == JobStatusCancelled || to == JobStatusTimedOut
	default:
		return false
	}
}

// TestJobConfigSnapshot holds the redacted test configuration stored with a job.
type TestJobConfigSnapshot struct {
	Name            string                      `json:"name"`
	URL             string                      `json:"url"`
	Method          string                      `json:"method"`
	VirtualUsers    int                         `json:"virtual_users"`
	DurationSeconds int                         `json:"duration_seconds"`
	TimeoutSeconds  int                         `json:"timeout_seconds"`
	Headers         map[string]string           `json:"headers"`
	Auth            TestAuthPreview             `json:"auth"`
	Body            string                      `json:"body,omitempty"`
	Thresholds      *PerformanceThresholds      `json:"thresholds,omitempty"`
	Distributed     *DistributedExecutionConfig `json:"distributed,omitempty"`
}

const MaxDistributedWorkers = 8

// AllocateVirtualUsers divides total VUs evenly, assigning remainder VUs to the earliest workers.
func AllocateVirtualUsers(total, workerCount int) ([]int, error) {
	if total < 1 || workerCount < 2 || workerCount > MaxDistributedWorkers || workerCount > total {
		return nil, fmt.Errorf("virtual users must be positive and worker count must be between 2 and min(%d, virtual users)", MaxDistributedWorkers)
	}
	base, extra := total/workerCount, total%workerCount
	allocations := make([]int, workerCount)
	for i := range allocations {
		allocations[i] = base
		if i < extra {
			allocations[i]++
		}
	}
	return allocations, nil
}

// DistributedExecutionConfig describes an even split of a parent's requested virtual users.
type DistributedExecutionConfig struct {
	WorkerCount int        `json:"worker_count"`
	Strategy    string     `json:"strategy"`
	Allocations []int      `json:"allocations"`
	StartAt     *time.Time `json:"start_at,omitempty"`
}

type DistributedWorkerJob struct {
	ID           string                    `json:"id"`
	ParentJobID  string                    `json:"parent_job_id"`
	WorkerIndex  int                       `json:"worker_index"`
	VirtualUsers int                       `json:"virtual_users"`
	Status       JobStatus                 `json:"status"`
	Namespace    string                    `json:"namespace,omitempty"`
	K8sJobName   string                    `json:"k8s_job_name,omitempty"`
	PodName      string                    `json:"pod_name,omitempty"`
	Stdout       string                    `json:"stdout,omitempty"`
	Stderr       string                    `json:"stderr,omitempty"`
	Metrics      *DistributedWorkerMetrics `json:"metrics,omitempty"`
	ExitCode     *int                      `json:"exit_code,omitempty"`
	StartedAt    *time.Time                `json:"started_at,omitempty"`
	CompletedAt  *time.Time                `json:"completed_at,omitempty"`
}

type DistributedWorkerMetrics struct {
	TotalRequests      int64   `json:"total_requests"`
	SuccessfulRequests int64   `json:"successful_requests"`
	FailedRequests     int64   `json:"failed_requests"`
	AverageLatency     float64 `json:"average_latency"`
	MinLatency         float64 `json:"min_latency"`
	MaxLatency         float64 `json:"max_latency"`
	MedianLatency      float64 `json:"median_latency"`
	P90Latency         float64 `json:"p90_latency"`
	P95Latency         float64 `json:"p95_latency"`
	P99Latency         float64 `json:"p99_latency"`
	RequestsPerSecond  float64 `json:"requests_per_second"`
	ErrorRate          float64 `json:"error_rate"`
	TotalIterations    int64   `json:"total_iterations"`
	ActualVirtualUsers int     `json:"actual_virtual_users"`
}

// SubmitTestRequest accepts inline test configuration parameters and optional endpoint reference.
type SubmitTestRequest struct {
	JobID           string                 `json:"-"`
	EndpointID      string                 `json:"endpoint_id,omitempty"`
	Name            string                 `json:"name,omitempty"`
	URL             string                 `json:"url"`
	Method          string                 `json:"method"`
	VirtualUsers    int                    `json:"virtual_users"`
	DurationSeconds int                    `json:"duration_seconds"`
	TimeoutSeconds  int                    `json:"timeout_seconds"`
	Headers         map[string]string      `json:"headers,omitempty"`
	Auth            *TestAuthInput         `json:"auth,omitempty"`
	Body            string                 `json:"body,omitempty"`
	Thresholds      *PerformanceThresholds `json:"thresholds,omitempty"`
	WorkerCount     int                    `json:"worker_count,omitempty"`
}

// TestJob represents a queued, running, or finished performance test execution job.
type TestJob struct {
	ID               string                `json:"id"`
	UserID           string                `json:"user_id"`
	EndpointID       *string               `json:"endpoint_id,omitempty"`
	Configuration    TestJobConfigSnapshot `json:"configuration"`
	EncryptedSecrets string                `json:"-"`
	Status           JobStatus             `json:"status"`
	ErrorMessage     string                `json:"error_message,omitempty"`
	Stdout           string                `json:"stdout,omitempty"`
	Stderr           string                `json:"stderr,omitempty"`
	ExitCode         *int                  `json:"exit_code,omitempty"`
	K8sNamespace     string                `json:"k8s_namespace,omitempty"`
	K8sJobName       string                `json:"k8s_job_name,omitempty"`
	K8sPodName       string                `json:"k8s_pod_name,omitempty"`
	CreatedAt        time.Time             `json:"created_at"`
	StartedAt        *time.Time            `json:"started_at,omitempty"`
	CompletedAt      *time.Time            `json:"completed_at,omitempty"`
}
