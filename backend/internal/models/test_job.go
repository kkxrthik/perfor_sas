package models

import "time"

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
	Name            string                 `json:"name"`
	URL             string                 `json:"url"`
	Method          string                 `json:"method"`
	VirtualUsers    int                    `json:"virtual_users"`
	DurationSeconds int                    `json:"duration_seconds"`
	TimeoutSeconds  int                    `json:"timeout_seconds"`
	Headers         map[string]string      `json:"headers"`
	Auth            TestAuthPreview        `json:"auth"`
	Body            string                 `json:"body,omitempty"`
	Thresholds      *PerformanceThresholds `json:"thresholds,omitempty"`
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
