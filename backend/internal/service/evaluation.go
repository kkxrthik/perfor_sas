package service

import (
	"fmt"
	"math"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/models"
)

const (
	regressionNotice = "Observed differences reflect metrics recorded in these two runs only; simple run comparison does not establish causation or identify the underlying root cause."
)

// EvaluateThresholds compares actual k6 performance metrics against developer-configured thresholds.
// Execution status (COMPLETED/FAILED/etc.) remains tracked separately on TestJob.
func EvaluateThresholds(thresholds *models.PerformanceThresholds, result models.TestResult, k6ThresholdsPassed bool) models.ThresholdEvaluation {
	eval := models.ThresholdEvaluation{
		Configured:  thresholds != nil && thresholds.HasAny(),
		Passed:      k6ThresholdsPassed,
		Conditions:  make([]models.ThresholdConditionResult, 0, 4),
		EvaluatedAt: time.Now().UTC(),
	}

	if thresholds == nil || !thresholds.HasAny() {
		return eval
	}

	addCondition := func(metric, label, op, unit string, threshold, actual float64, passed bool) {
		delta := actual - threshold
		msg := fmt.Sprintf("%.2f %s %s %.2f %s", actual, unit, op, threshold, unit)
		if unit == "%" {
			msg = fmt.Sprintf("%.2f%% %s %.2f%%", actual, op, threshold)
		}
		cond := models.ThresholdConditionResult{
			Metric:    metric,
			Label:     label,
			Operator:  op,
			Threshold: round2(threshold),
			Actual:    round2(actual),
			Unit:      unit,
			Passed:    passed,
			Delta:     round2(delta),
			Message:   msg,
		}
		eval.Conditions = append(eval.Conditions, cond)
		if passed {
			eval.PassedCount++
		} else {
			eval.FailedCount++
		}
	}

	if thresholds.P95LatencyMs != nil {
		target := *thresholds.P95LatencyMs
		actual := result.P95Latency
		addCondition("p95_latency_ms", "Max P95 Latency", "<=", "ms", target, actual, actual <= target)
	}
	if thresholds.P99LatencyMs != nil {
		target := *thresholds.P99LatencyMs
		actual := result.P99Latency
		addCondition("p99_latency_ms", "Max P99 Latency", "<=", "ms", target, actual, actual <= target)
	}
	if thresholds.MaxErrorRate != nil {
		target := *thresholds.MaxErrorRate
		actualPercent := result.ErrorRate * 100.0
		addCondition("max_error_rate", "Max Error Rate", "<=", "%", target, actualPercent, actualPercent <= target)
	}
	if thresholds.MinRequestsPerSecond != nil {
		target := *thresholds.MinRequestsPerSecond
		actual := result.RequestsPerSecond
		addCondition("min_requests_per_second", "Min Requests / Sec", ">=", "req/s", target, actual, actual >= target)
	}

	eval.Passed = eval.FailedCount == 0 && k6ThresholdsPassed
	return eval
}

// MetricDelta captures baseline-vs-candidate metric change without attributing causation.
type MetricDelta struct {
	Metric        string   `json:"metric"`
	Label         string   `json:"label"`
	Unit          string   `json:"unit"`
	Baseline      float64  `json:"baseline"`
	Candidate     float64  `json:"candidate"`
	AbsoluteDelta float64  `json:"absolute_delta"`
	PercentChange *float64 `json:"percent_change,omitempty"`
	Direction     string   `json:"direction"`
}

// LatencyComparison groups changes across latency percentiles and aggregates.
type LatencyComparison struct {
	Average MetricDelta `json:"average"`
	Median  MetricDelta `json:"median"`
	P90     MetricDelta `json:"p90"`
	P95     MetricDelta `json:"p95"`
	P99     MetricDelta `json:"p99"`
	Max     MetricDelta `json:"max"`
}

// ThroughputComparison groups request-rate and volume changes.
type ThroughputComparison struct {
	RequestsPerSecond  MetricDelta `json:"requests_per_second"`
	TotalRequestsDelta int64       `json:"total_requests_delta"`
}

// ErrorRateComparison groups error-rate (percentage points) and failed-request changes.
type ErrorRateComparison struct {
	ErrorRatePercent    MetricDelta `json:"error_rate_percent"`
	FailedRequestsDelta int64       `json:"failed_requests_delta"`
}

// RegressionFinding highlights one notable observed shift between baseline and candidate runs.
type RegressionFinding struct {
	Category       string   `json:"category"`
	Metric         string   `json:"metric"`
	Classification string   `json:"classification"`
	Severity       string   `json:"severity"`
	Unit           string   `json:"unit"`
	BaselineValue  float64  `json:"baseline_value"`
	CandidateValue float64  `json:"candidate_value"`
	AbsoluteDelta  float64  `json:"absolute_delta"`
	PercentChange  *float64 `json:"percent_change,omitempty"`
	Summary        string   `json:"summary"`
}

// RegressionAssessment summarizes observed differences and possible regressions without claiming causation.
type RegressionAssessment struct {
	OverallStatus         string              `json:"overall_status"`
	PossibleRegressions   int                 `json:"possible_regressions"`
	Improvements          int                 `json:"improvements"`
	LoadProfileMatched    bool                `json:"load_profile_matched"`
	ConfigurationWarnings []string            `json:"configuration_warnings"`
	Caveat                string              `json:"caveat"`
	Findings              []RegressionFinding `json:"findings"`
}

// ComparedRunSummary describes one run participating in a historical comparison.
type ComparedRunSummary struct {
	JobID               string                      `json:"job_id"`
	Name                string                      `json:"name"`
	URL                 string                      `json:"url"`
	Method              string                      `json:"method"`
	VirtualUsers        int                         `json:"virtual_users"`
	DurationSeconds     int                         `json:"duration_seconds"`
	JobStatus           models.JobStatus            `json:"job_status"`
	ExecutionSucceeded  bool                        `json:"execution_succeeded"`
	ThresholdsPassed    bool                        `json:"thresholds_passed"`
	ThresholdEvaluation *models.ThresholdEvaluation `json:"threshold_evaluation,omitempty"`
	CreatedAt           time.Time                   `json:"created_at"`
	StartedAt           *time.Time                  `json:"started_at,omitempty"`
	CompletedAt         *time.Time                  `json:"completed_at,omitempty"`
	Results             models.TestResult           `json:"results"`
}

// TestComparisonResponse contains metric deltas and observational regression indicators between two test runs.
type TestComparisonResponse struct {
	Baseline   ComparedRunSummary   `json:"baseline"`
	Candidate  ComparedRunSummary   `json:"candidate"`
	Latency    LatencyComparison    `json:"latency"`
	Throughput ThroughputComparison `json:"throughput"`
	ErrorRate  ErrorRateComparison  `json:"error_rate"`
	Assessment RegressionAssessment `json:"assessment"`
}

// CompareRuns compares baseline and candidate test runs across latency, throughput, error rate,
// and threshold evaluations, flagging possible performance regressions without asserting causation.
func CompareRuns(baselineJob, candidateJob models.TestJob, baselineRes, candidateRes models.TestResult) TestComparisonResponse {
	baselineSummary := buildComparedSummary(baselineJob, baselineRes)
	candidateSummary := buildComparedSummary(candidateJob, candidateRes)

	latency := LatencyComparison{
		Average: buildDelta("average_latency", "Average Latency", "ms", baselineRes.AverageLatency, candidateRes.AverageLatency, false, 10, 5),
		Median:  buildDelta("median_latency", "Median Latency", "ms", baselineRes.MedianLatency, candidateRes.MedianLatency, false, 10, 5),
		P90:     buildDelta("p90_latency", "P90 Latency", "ms", baselineRes.P90Latency, candidateRes.P90Latency, false, 10, 5),
		P95:     buildDelta("p95_latency", "P95 Latency", "ms", baselineRes.P95Latency, candidateRes.P95Latency, false, 10, 5),
		P99:     buildDelta("p99_latency", "P99 Latency", "ms", baselineRes.P99Latency, candidateRes.P99Latency, false, 10, 5),
		Max:     buildDelta("max_latency", "Max Latency", "ms", baselineRes.MaxLatency, candidateRes.MaxLatency, false, 10, 5),
	}

	throughput := ThroughputComparison{
		RequestsPerSecond:  buildDelta("requests_per_second", "Throughput", "req/s", baselineRes.RequestsPerSecond, candidateRes.RequestsPerSecond, true, 10, 1),
		TotalRequestsDelta: candidateRes.TotalRequests - baselineRes.TotalRequests,
	}

	baseErrPct := baselineRes.ErrorRate * 100.0
	candErrPct := candidateRes.ErrorRate * 100.0
	errorRate := ErrorRateComparison{
		ErrorRatePercent:    buildDelta("error_rate", "Error Rate", "%", baseErrPct, candErrPct, false, 20, 0.5),
		FailedRequestsDelta: candidateRes.FailedRequests - baselineRes.FailedRequests,
	}

	findings := make([]RegressionFinding, 0)
	regressions := 0
	improvements := 0

	addFinding := func(category string, d MetricDelta, msg string, sev string) {
		findings = append(findings, RegressionFinding{
			Category:       category,
			Metric:         d.Metric,
			Classification: d.Direction,
			Severity:       sev,
			Unit:           d.Unit,
			BaselineValue:  d.Baseline,
			CandidateValue: d.Candidate,
			AbsoluteDelta:  d.AbsoluteDelta,
			PercentChange:  d.PercentChange,
			Summary:        msg,
		})
	}

	for _, lat := range []MetricDelta{latency.Average, latency.P95, latency.P99} {
		switch lat.Direction {
		case "regressed":
			regressions++
			sev := classifyMagnitude(lat.PercentChange, 25)
			addFinding("latency", lat, fmt.Sprintf("Possible %s regression observed (+%.2f ms vs baseline).", lat.Label, lat.AbsoluteDelta), sev)
		case "improved":
			improvements++
			addFinding("latency", lat, fmt.Sprintf("%s decreased by %.2f ms compared with baseline.", lat.Label, math.Abs(lat.AbsoluteDelta)), "info")
		}
	}

	switch throughput.RequestsPerSecond.Direction {
	case "regressed":
		regressions++
		sev := classifyMagnitude(throughput.RequestsPerSecond.PercentChange, 25)
		addFinding("throughput", throughput.RequestsPerSecond, fmt.Sprintf("Possible throughput regression observed (%.2f req/s change vs baseline).", throughput.RequestsPerSecond.AbsoluteDelta), sev)
	case "improved":
		improvements++
		addFinding("throughput", throughput.RequestsPerSecond, fmt.Sprintf("Throughput increased by +%.2f req/s compared with baseline.", throughput.RequestsPerSecond.AbsoluteDelta), "info")
	}

	switch errorRate.ErrorRatePercent.Direction {
	case "regressed":
		regressions++
		sev := "medium"
		if errorRate.ErrorRatePercent.AbsoluteDelta >= 2.0 {
			sev = "high"
		}
		addFinding("error_rate", errorRate.ErrorRatePercent, fmt.Sprintf("Possible reliability regression observed (error rate higher by +%.2f percentage points).", errorRate.ErrorRatePercent.AbsoluteDelta), sev)
	case "improved":
		improvements++
		addFinding("error_rate", errorRate.ErrorRatePercent, fmt.Sprintf("Error rate lower by %.2f percentage points compared with baseline.", math.Abs(errorRate.ErrorRatePercent.AbsoluteDelta)), "info")
	}

	if baselineSummary.ThresholdsPassed && !candidateSummary.ThresholdsPassed {
		regressions++
		findings = append(findings, RegressionFinding{
			Category:       "thresholds",
			Metric:         "thresholds_passed",
			Classification: "regressed",
			Severity:       "high",
			Summary:        "Candidate run failed configured performance thresholds whereas baseline passed.",
		})
	} else if !baselineSummary.ThresholdsPassed && candidateSummary.ThresholdsPassed {
		improvements++
		findings = append(findings, RegressionFinding{
			Category:       "thresholds",
			Metric:         "thresholds_passed",
			Classification: "improved",
			Severity:       "info",
			Summary:        "Candidate run satisfied configured performance thresholds whereas baseline failed.",
		})
	}

	warnings := make([]string, 0)
	loadMatched := true
	if baselineJob.Configuration.URL != candidateJob.Configuration.URL || baselineJob.Configuration.Method != candidateJob.Configuration.Method {
		loadMatched = false
		warnings = append(warnings, "Runs targeted different endpoints or HTTP methods; metric differences may reflect endpoint behavior.")
	}
	if baselineJob.Configuration.VirtualUsers != candidateJob.Configuration.VirtualUsers || baselineJob.Configuration.DurationSeconds != candidateJob.Configuration.DurationSeconds {
		loadMatched = false
		warnings = append(warnings, fmt.Sprintf(
			"Load profiles differ (%d VUs / %ds vs %d VUs / %ds).",
			baselineJob.Configuration.VirtualUsers, baselineJob.Configuration.DurationSeconds,
			candidateJob.Configuration.VirtualUsers, candidateJob.Configuration.DurationSeconds,
		))
	}

	overall := "no_significant_change"
	switch {
	case regressions > 0 && improvements > 0:
		overall = "mixed"
	case regressions > 0:
		overall = "possible_regression"
	case improvements > 0:
		overall = "improved"
	}

	return TestComparisonResponse{
		Baseline:   baselineSummary,
		Candidate:  candidateSummary,
		Latency:    latency,
		Throughput: throughput,
		ErrorRate:  errorRate,
		Assessment: RegressionAssessment{
			OverallStatus:         overall,
			PossibleRegressions:   regressions,
			Improvements:          improvements,
			LoadProfileMatched:    loadMatched,
			ConfigurationWarnings: warnings,
			Caveat:                regressionNotice,
			Findings:              findings,
		},
	}
}

func buildComparedSummary(job models.TestJob, res models.TestResult) ComparedRunSummary {
	eval := res.ThresholdEvaluation
	if eval == nil {
		evaluated := EvaluateThresholds(job.Configuration.Thresholds, res, res.ThresholdsPassed)
		if evaluated.Configured {
			eval = &evaluated
		}
	}
	return ComparedRunSummary{
		JobID:               job.ID,
		Name:                job.Configuration.Name,
		URL:                 job.Configuration.URL,
		Method:              job.Configuration.Method,
		VirtualUsers:        job.Configuration.VirtualUsers,
		DurationSeconds:     job.Configuration.DurationSeconds,
		JobStatus:           job.Status,
		ExecutionSucceeded:  job.Status == models.JobStatusCompleted,
		ThresholdsPassed:    res.ThresholdsPassed,
		ThresholdEvaluation: eval,
		CreatedAt:           job.CreatedAt,
		StartedAt:           job.StartedAt,
		CompletedAt:         job.CompletedAt,
		Results:             res,
	}
}

func buildDelta(metric, label, unit string, baseline, candidate float64, higherIsBetter bool, minPctThreshold, minAbsThreshold float64) MetricDelta {
	delta := candidate - baseline
	var pctPtr *float64
	if baseline > 0 {
		pct := round2((delta / baseline) * 100.0)
		pctPtr = &pct
	} else if candidate == 0 {
		zero := 0.0
		pctPtr = &zero
	}

	direction := "unchanged"
	absDelta := math.Abs(delta)
	absPct := 100.0
	if pctPtr != nil {
		absPct = math.Abs(*pctPtr)
	}

	significant := absDelta >= minAbsThreshold && (baseline == 0 || absPct >= minPctThreshold)
	if significant {
		if higherIsBetter {
			if delta > 0 {
				direction = "improved"
			} else if delta < 0 {
				direction = "regressed"
			}
		} else {
			if delta > 0 {
				direction = "regressed"
			} else if delta < 0 {
				direction = "improved"
			}
		}
	}

	return MetricDelta{
		Metric:        metric,
		Label:         label,
		Unit:          unit,
		Baseline:      round2(baseline),
		Candidate:     round2(candidate),
		AbsoluteDelta: round2(delta),
		PercentChange: pctPtr,
		Direction:     direction,
	}
}

func classifyMagnitude(pct *float64, highThreshold float64) string {
	if pct == nil || math.Abs(*pct) >= highThreshold {
		return "high"
	}
	return "medium"
}

func round2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}
