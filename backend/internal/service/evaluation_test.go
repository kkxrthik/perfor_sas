package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kkxrthik/perfor_sas/backend/internal/models"
)

func floatPtr(v float64) *float64 {
	return &v
}

func TestEvaluateThresholdsConditionsAndZeroErrorRate(t *testing.T) {
	thresholds := &models.PerformanceThresholds{
		P95LatencyMs:         floatPtr(500),
		P99LatencyMs:         floatPtr(1000),
		MaxErrorRate:         floatPtr(1),
		MinRequestsPerSecond: floatPtr(50),
	}

	passingResult := models.TestResult{
		P95Latency:        420.5,
		P99Latency:        850.0,
		ErrorRate:         0.005, // 0.50%
		RequestsPerSecond: 62.4,
	}
	passEval := EvaluateThresholds(thresholds, passingResult, true)
	if !passEval.Configured || !passEval.Passed || passEval.PassedCount != 4 || passEval.FailedCount != 0 {
		t.Fatalf("expected all 4 conditions to pass, got %+v", passEval)
	}

	failingResult := models.TestResult{
		P95Latency:        480.0,  // passes <= 500
		P99Latency:        1250.0, // fails > 1000
		ErrorRate:         0.025,  // 2.50% > 1%
		RequestsPerSecond: 60.0,   // passes >= 50
	}
	failEval := EvaluateThresholds(thresholds, failingResult, true)
	if !failEval.Configured || failEval.Passed || failEval.PassedCount != 2 || failEval.FailedCount != 2 {
		t.Fatalf("expected 2 passed and 2 failed conditions, got %+v", failEval)
	}

	passedMap := make(map[string]models.ThresholdConditionResult, len(failEval.Conditions))
	for _, c := range failEval.Conditions {
		passedMap[c.Metric] = c
	}
	if !passedMap["p95_latency_ms"].Passed || !passedMap["min_requests_per_second"].Passed {
		t.Fatalf("expected p95_latency_ms and min_requests_per_second to pass: %+v", passedMap)
	}
	if passedMap["p99_latency_ms"].Passed || passedMap["max_error_rate"].Passed {
		t.Fatalf("expected p99_latency_ms and max_error_rate to fail: %+v", passedMap)
	}

	// Zero tolerated error rate (0%) must be treated as configured and fail on non-zero errors.
	zeroErrThresholds := &models.PerformanceThresholds{MaxErrorRate: floatPtr(0)}
	zeroEval := EvaluateThresholds(zeroErrThresholds, models.TestResult{ErrorRate: 0.001}, true)
	if !zeroEval.Configured || zeroEval.Passed || zeroEval.FailedCount != 1 {
		t.Fatalf("expected 0%% max_error_rate to fail on 0.1%% error rate, got %+v", zeroEval)
	}

	// Nil thresholds keep unconfigured state while honoring k6 threshold exit status.
	unconfigured := EvaluateThresholds(nil, passingResult, false)
	if unconfigured.Configured || unconfigured.Passed || len(unconfigured.Conditions) != 0 {
		t.Fatalf("unexpected unconfigured threshold evaluation: %+v", unconfigured)
	}
}

func TestCompareRunsDetectsRegressionsImprovementsAndWarnings(t *testing.T) {
	baseJob := models.TestJob{
		ID:     uuid.NewString(),
		UserID: "user-1",
		Status: models.JobStatusCompleted,
		Configuration: models.TestJobConfigSnapshot{
			Name:            "Baseline Checkout",
			URL:             "https://api.example.com/checkout",
			Method:          "POST",
			VirtualUsers:    20,
			DurationSeconds: 30,
			Thresholds: &models.PerformanceThresholds{
				P95LatencyMs: floatPtr(500),
			},
		},
	}
	candJob := models.TestJob{
		ID:     uuid.NewString(),
		UserID: "user-1",
		Status: models.JobStatusCompleted,
		Configuration: models.TestJobConfigSnapshot{
			Name:            "Candidate Checkout",
			URL:             "https://api.example.com/checkout",
			Method:          "POST",
			VirtualUsers:    20,
			DurationSeconds: 30,
			Thresholds: &models.PerformanceThresholds{
				P95LatencyMs: floatPtr(500),
			},
		},
	}

	baseRes := models.TestResult{
		JobID:             baseJob.ID,
		TotalRequests:     3000,
		FailedRequests:    15,
		AverageLatency:    120,
		MedianLatency:     110,
		P90Latency:        220,
		P95Latency:        310,
		P99Latency:        480,
		MaxLatency:        700,
		RequestsPerSecond: 100,
		ErrorRate:         0.005, // 0.50%
		ThresholdsPassed:  true,
	}
	candRes := models.TestResult{
		JobID:             candJob.ID,
		TotalRequests:     2100,
		FailedRequests:    63,
		AverageLatency:    210, // +75%
		MedianLatency:     190,
		P90Latency:        420,
		P95Latency:        620, // +100% & fails threshold 500ms
		P99Latency:        960, // +100%
		MaxLatency:        1450,
		RequestsPerSecond: 70,   // -30%
		ErrorRate:         0.03, // 3.00% (+2.50 pp)
		ThresholdsPassed:  false,
	}

	cmp := CompareRuns(baseJob, candJob, baseRes, candRes)
	if cmp.Assessment.OverallStatus != "possible_regression" {
		t.Fatalf("OverallStatus = %q, want possible_regression", cmp.Assessment.OverallStatus)
	}
	if cmp.Assessment.PossibleRegressions < 4 {
		t.Fatalf("expected multiple possible regressions, got %d (%+v)", cmp.Assessment.PossibleRegressions, cmp.Assessment.Findings)
	}
	if !cmp.Assessment.LoadProfileMatched {
		t.Fatalf("expected LoadProfileMatched=true when URL/VUs/duration match")
	}
	if !strings.Contains(strings.ToLower(cmp.Assessment.Caveat), "does not establish causation") {
		t.Fatalf("expected non-causation caveat, got %q", cmp.Assessment.Caveat)
	}
	if cmp.Latency.P95.Direction != "regressed" || cmp.Throughput.RequestsPerSecond.Direction != "regressed" || cmp.ErrorRate.ErrorRatePercent.Direction != "regressed" {
		t.Fatalf("unexpected delta directions: latP95=%s rps=%s err=%s", cmp.Latency.P95.Direction, cmp.Throughput.RequestsPerSecond.Direction, cmp.ErrorRate.ErrorRatePercent.Direction)
	}

	// Minor jitter within noise threshold should not flag false regressions; mismatched VUs should warn.
	candJitterJob := candJob
	candJitterJob.Configuration.VirtualUsers = 40
	jitterRes := baseRes
	jitterRes.AverageLatency = 122
	jitterRes.P95Latency = 313
	jitterRes.RequestsPerSecond = 98
	jitterRes.ErrorRate = 0.0052
	jitterRes.ThresholdsPassed = true

	jitterCmp := CompareRuns(baseJob, candJitterJob, baseRes, jitterRes)
	if jitterCmp.Assessment.OverallStatus != "no_significant_change" {
		t.Fatalf("expected no_significant_change for minor jitter, got %q (%+v)", jitterCmp.Assessment.OverallStatus, jitterCmp.Assessment.Findings)
	}
	if jitterCmp.Assessment.LoadProfileMatched || len(jitterCmp.Assessment.ConfigurationWarnings) == 0 {
		t.Fatalf("expected configuration mismatch warning when VUs differ: %+v", jitterCmp.Assessment)
	}
}

func TestTestResultServiceCompareOwnershipAndValidation(t *testing.T) {
	jobRepo := newMemoryTestJobRepo()
	resRepo := newMemoryTestResultRepo()
	svc := NewTestResultService(jobRepo, resRepo)

	ctx := context.Background()
	ownerID := uuid.NewString()
	otherID := uuid.NewString()
	baseID := uuid.NewString()
	candID := uuid.NewString()

	for _, id := range []string{baseID, candID} {
		_, _ = jobRepo.Enqueue(ctx, models.TestJob{ID: id, UserID: ownerID}, 10)
		_, _ = jobRepo.ClaimNextJob(ctx, 10, 10)
		_, _ = jobRepo.TransitionStatus(ctx, id, models.JobStatusRunning, models.JobStatusCompleted, "")
	}
	_, _, _ = resRepo.CreateIfAbsent(ctx, models.TestResult{
		ID: uuid.NewString(), JobID: baseID, TotalRequests: 100, AverageLatency: 50, P95Latency: 90, RequestsPerSecond: 40, ThresholdsPassed: true,
		TestStartedAt: time.Now().Add(-10 * time.Second).UTC(), TestEndedAt: time.Now().UTC(),
	})
	_, _, _ = resRepo.CreateIfAbsent(ctx, models.TestResult{
		ID: uuid.NewString(), JobID: candID, TotalRequests: 200, AverageLatency: 30, P95Latency: 55, RequestsPerSecond: 80, ThresholdsPassed: true,
		TestStartedAt: time.Now().Add(-5 * time.Second).UTC(), TestEndedAt: time.Now().UTC(),
	})

	// Same run comparison rejected cleanly.
	var valErr *ValidationError
	if _, err := svc.CompareTests(ctx, ownerID, baseID, baseID); !errors.As(err, &valErr) {
		t.Fatalf("expected ValidationError comparing same job, got %v", err)
	}

	// Cross-user access forbidden.
	if _, err := svc.CompareTests(ctx, otherID, baseID, candID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for non-owner compare, got %v", err)
	}

	cmp, err := svc.CompareTests(ctx, ownerID, baseID, candID)
	if err != nil {
		t.Fatalf("CompareTests() unexpected error: %v", err)
	}
	if cmp.Assessment.OverallStatus != "improved" {
		t.Fatalf("OverallStatus = %q, want improved", cmp.Assessment.OverallStatus)
	}
}

func TestTestConfigServiceThresholdValidation(t *testing.T) {
	svc, _ := newTestConfigServiceForUnitTest(t)

	ctx := context.Background()
	userID := uuid.NewString()

	// Invalid thresholds rejected.
	for _, bad := range []models.PerformanceThresholds{
		{P95LatencyMs: floatPtr(-10)},
		{P95LatencyMs: floatPtr(500), P99LatencyMs: floatPtr(400)},
		{MaxErrorRate: floatPtr(101)},
		{MinRequestsPerSecond: floatPtr(0)},
	} {
		var valErr *ValidationError
		_, err := svc.Preview(ctx, models.TestConfigInput{
			URL:             "https://test.k6.io/api",
			Method:          "GET",
			VirtualUsers:    5,
			DurationSeconds: 10,
			TimeoutSeconds:  5,
			Thresholds:      &bad,
		})
		if !errors.As(err, &valErr) {
			t.Fatalf("expected ValidationError for thresholds %+v, got %v", bad, err)
		}
	}

	// Valid thresholds preserved in Create and Preview.
	created, err := svc.Create(ctx, userID, models.TestConfigInput{
		Name:            "SLA Checked Test",
		URL:             "https://test.k6.io/api",
		Method:          "GET",
		VirtualUsers:    10,
		DurationSeconds: 30,
		TimeoutSeconds:  10,
		Thresholds: &models.PerformanceThresholds{
			P95LatencyMs:         floatPtr(500),
			P99LatencyMs:         floatPtr(1000),
			MaxErrorRate:         floatPtr(1),
			MinRequestsPerSecond: floatPtr(50),
		},
	})
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	if created.Thresholds == nil || *created.Thresholds.P95LatencyMs != 500 || *created.Thresholds.MinRequestsPerSecond != 50 {
		t.Fatalf("expected persisted thresholds, got %+v", created.Thresholds)
	}
}
