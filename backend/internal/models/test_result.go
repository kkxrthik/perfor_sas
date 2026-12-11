package models

import "time"

// ThresholdConditionResult stores the pass/fail evaluation for one configured threshold condition.
type ThresholdConditionResult struct {
	Metric    string  `json:"metric"`
	Label     string  `json:"label"`
	Operator  string  `json:"operator"`
	Threshold float64 `json:"threshold"`
	Actual    float64 `json:"actual"`
	Unit      string  `json:"unit"`
	Passed    bool    `json:"passed"`
	Delta     float64 `json:"delta"`
	Message   string  `json:"message"`
}

// ThresholdEvaluation captures the aggregate outcome and condition-by-condition breakdown for a test run.
type ThresholdEvaluation struct {
	Configured  bool                       `json:"configured"`
	Passed      bool                       `json:"passed"`
	PassedCount int                        `json:"passed_count"`
	FailedCount int                        `json:"failed_count"`
	Conditions  []ThresholdConditionResult `json:"conditions"`
	EvaluatedAt time.Time                  `json:"evaluated_at,omitempty"`
}

// TestResult stores parsed k6 performance metrics associated 1:1 with a TestJob.
type TestResult struct {
	ID                  string               `json:"id"`
	JobID               string               `json:"job_id"`
	TotalRequests       int64                `json:"total_requests"`
	SuccessfulRequests  int64                `json:"successful_requests"`
	FailedRequests      int64                `json:"failed_requests"`
	AverageLatency      float64              `json:"average_latency"`
	MinLatency          float64              `json:"min_latency"`
	MaxLatency          float64              `json:"max_latency"`
	MedianLatency       float64              `json:"median_latency"`
	P90Latency          float64              `json:"p90_latency"`
	P95Latency          float64              `json:"p95_latency"`
	P99Latency          float64              `json:"p99_latency"`
	RequestsPerSecond   float64              `json:"requests_per_second"`
	ErrorRate           float64              `json:"error_rate"`
	TotalIterations     int64                `json:"total_iterations"`
	ActualVirtualUsers  int                  `json:"actual_virtual_users"`
	ThresholdsPassed    bool                 `json:"thresholds_passed"`
	ThresholdEvaluation *ThresholdEvaluation `json:"threshold_evaluation,omitempty"`
	TestStartedAt       time.Time            `json:"test_started_at"`
	TestEndedAt         time.Time            `json:"test_ended_at"`
	CreatedAt           time.Time            `json:"created_at"`
}
