package models

import "time"

// TestResult stores parsed k6 performance metrics associated 1:1 with a TestJob.
type TestResult struct {
	ID                 string    `json:"id"`
	JobID              string    `json:"job_id"`
	TotalRequests      int64     `json:"total_requests"`
	SuccessfulRequests int64     `json:"successful_requests"`
	FailedRequests     int64     `json:"failed_requests"`
	AverageLatency     float64   `json:"average_latency"`
	MinLatency         float64   `json:"min_latency"`
	MaxLatency         float64   `json:"max_latency"`
	MedianLatency      float64   `json:"median_latency"`
	P90Latency         float64   `json:"p90_latency"`
	P95Latency         float64   `json:"p95_latency"`
	P99Latency         float64   `json:"p99_latency"`
	RequestsPerSecond  float64   `json:"requests_per_second"`
	ErrorRate          float64   `json:"error_rate"`
	TotalIterations    int64     `json:"total_iterations"`
	ActualVirtualUsers int       `json:"actual_virtual_users"`
	ThresholdsPassed   bool      `json:"thresholds_passed"`
	TestStartedAt      time.Time `json:"test_started_at"`
	TestEndedAt        time.Time `json:"test_ended_at"`
	CreatedAt          time.Time `json:"created_at"`
}
