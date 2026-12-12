package k6runner

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestParseMetricsFromSummaryJSON(t *testing.T) {
	summary := []byte(`{
		"metrics": {
			"http_reqs": { "count": 120, "rate": 40.5 },
			"http_req_failed": { "passes": 6, "fails": 114, "value": 0.05 },
			"http_req_duration": {
				"avg": 12.4,
				"min": 2.1,
				"med": 10.0,
				"max": 85.3,
				"p(90)": 24.5,
				"p(95)": 32.8,
				"p(99)": 64.2
			},
			"iterations": { "count": 120, "rate": 40.5 },
			"vus_max": { "value": 10, "min": 10, "max": 10 }
		}
	}`)

	got, err := ParseMetrics(summary, "", 0)
	if err != nil {
		t.Fatalf("ParseMetrics() unexpected error: %v", err)
	}

	if got.TotalRequests != 120 || got.SuccessfulRequests != 114 || got.FailedRequests != 6 {
		t.Errorf("request counts mismatch: %+v", got)
	}
	if got.TotalIterations != 120 || got.ActualVirtualUsers != 10 {
		t.Errorf("iterations/vus mismatch: %+v", got)
	}
	if !got.ThresholdsPassed {
		t.Error("expected ThresholdsPassed=true for exitCode=0")
	}
	if math.Abs(got.AverageLatency-12.4) > 1e-6 || math.Abs(got.P99Latency-64.2) > 1e-6 || math.Abs(got.ErrorRate-0.05) > 1e-6 {
		t.Errorf("latencies/error rate mismatch: %+v", got)
	}
}

func TestParseMetricsThresholdFailureDistinguished(t *testing.T) {
	summary := []byte(`{
		"metrics": {
			"http_reqs": { "count": 50, "rate": 25.0 },
			"http_req_failed": { "passes": 10, "fails": 40, "value": 0.2 },
			"http_req_duration": {
				"avg": 100.0, "min": 10.0, "med": 90.0, "max": 500.0,
				"p(90)": 250.0, "p(95)": 350.0, "p(99)": 480.0,
				"thresholds": { "p(95)<200": { "ok": false } }
			},
			"iterations": { "count": 50 }
		}
	}`)

	got, err := ParseMetrics(summary, "", k6ExitThresholdsFailed)
	if err != nil {
		t.Fatalf("ParseMetrics() unexpected error: %v", err)
	}
	if got.ThresholdsPassed {
		t.Fatal("expected ThresholdsPassed=false when exitCode=99 and threshold failed")
	}
	if got.TotalRequests != 50 || got.SuccessfulRequests != 40 || got.FailedRequests != 10 {
		t.Errorf("unexpected counts: %+v", got)
	}
}

func TestParseMetricsFallbackToStdoutAndHandlesMalformed(t *testing.T) {
	stdout := `
    http_req_duration..........: avg=15.5ms min=1200µs med=12ms max=1.2s p(90)=25ms p(95)=40ms p(99)=95ms
    http_req_failed............: 2.50% 5 out of 200
    http_reqs..................: 200   66.6/s
    iterations.................: 200   66.6/s
    vus_max....................: 15    min=15 max=15
`
	// Malformed summaryJSON falls back cleanly to stdout
	got, err := ParseMetrics([]byte("{not-json"), stdout, 0)
	if err != nil {
		t.Fatalf("ParseMetrics() fallback unexpected error: %v", err)
	}
	if got.TotalRequests != 200 || got.FailedRequests != 5 || got.SuccessfulRequests != 195 {
		t.Errorf("unexpected counts from stdout fallback: %+v", got)
	}
	if math.Abs(got.MinLatency-1.2) > 1e-6 || math.Abs(got.MaxLatency-1200.0) > 1e-6 || math.Abs(got.P99Latency-95.0) > 1e-6 {
		t.Errorf("unexpected unit conversions from stdout: %+v", got)
	}
	if got.ActualVirtualUsers != 15 {
		t.Errorf("ActualVirtualUsers = %d, want 15", got.ActualVirtualUsers)
	}

	// Incomplete / empty output returns ErrMetricsUnavailable
	if _, err := ParseMetrics([]byte("{bad"), "partial log without metrics", 1); !errors.Is(err, ErrMetricsUnavailable) {
		t.Fatalf("expected ErrMetricsUnavailable for incomplete output, got %v", err)
	}
}

func TestAggregateMetricsMergesHistogramsInsteadOfAveragingPercentiles(t *testing.T) {
	workers := []ParsedMetrics{
		{TotalRequests: 100, SuccessfulRequests: 100, AverageLatency: 10, MinLatency: 1, MaxLatency: 100, P95Latency: 90, LatencyHistogram: []LatencyHistogramBucket{{Milliseconds: 10, Count: 98}, {Milliseconds: 100, Count: 2}}},
		{TotalRequests: 100, SuccessfulRequests: 100, AverageLatency: 20, MinLatency: 2, MaxLatency: 200, P95Latency: 190, LatencyHistogram: []LatencyHistogramBucket{{Milliseconds: 20, Count: 98}, {Milliseconds: 200, Count: 2}}},
	}
	got, err := AggregateMetrics(workers, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalRequests != 200 || got.SuccessfulRequests != 200 || got.RequestsPerSecond != 20 || got.ActualVirtualUsers != 0 {
		t.Fatalf("unexpected merged counters: %+v", got)
	}
	if got.P95Latency != 20 || got.P99Latency != 100 {
		t.Fatalf("merged p95/p99 = %.0f/%.0f, want 20/100 (not worker percentile average)", got.P95Latency, got.P99Latency)
	}
	if got.MinLatency != 1 || got.MaxLatency != 200 || got.AverageLatency != 15 {
		t.Fatalf("unexpected merged latency statistics: %+v", got)
	}
}

func TestAggregateMetricsRequiresHistogram(t *testing.T) {
	_, err := AggregateMetrics([]ParsedMetrics{{TotalRequests: 1}}, time.Second)
	if err == nil {
		t.Fatal("expected aggregation to reject summaries without histograms")
	}
}

func TestParseMetricsAcceptsK6HandleSummaryValuesShape(t *testing.T) {
	summary := []byte(`{"metrics":{"http_reqs":{"type":"counter","values":{"count":2,"rate":1}},"http_req_failed":{"type":"rate","values":{"passes":1,"fails":1,"value":0.5}},"http_req_duration":{"type":"trend","values":{"avg":15,"min":10,"max":20}},"iterations":{"type":"counter","values":{"count":2}},"vus_max":{"type":"gauge","values":{"max":3}}},"latency_histogram":[[10,1],[20,1]]}`)
	got, err := ParseMetrics(nil, "k6 startup banner\n"+string(summary)+"\nk6 completed\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalRequests != 2 || got.SuccessfulRequests != 1 || got.FailedRequests != 1 || got.ActualVirtualUsers != 3 || got.MedianLatency != 10 || got.P99Latency != 20 {
		t.Fatalf("parsed handleSummary summary incorrectly: %+v", got)
	}
}
