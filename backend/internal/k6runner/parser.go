package k6runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ErrMetricsUnavailable indicates neither summary JSON nor stdout contained valid k6 metrics.
var ErrMetricsUnavailable = errors.New("k6 metrics unavailable or malformed")

// ParsedMetrics holds normalized performance metrics extracted from k6 output.
type ParsedMetrics struct {
	TotalRequests      int64
	SuccessfulRequests int64
	FailedRequests     int64
	AverageLatency     float64
	MinLatency         float64
	MaxLatency         float64
	MedianLatency      float64
	P90Latency         float64
	P95Latency         float64
	P99Latency         float64
	RequestsPerSecond  float64
	ErrorRate          float64
	TotalIterations    int64
	ActualVirtualUsers int
	ThresholdsPassed   bool
	LatencyHistogram   []LatencyHistogramBucket
}

type LatencyHistogramBucket struct {
	Milliseconds int   `json:"milliseconds"`
	Count        int64 `json:"count"`
}

type k6SummaryExport struct {
	Metrics          map[string]k6SummaryMetric `json:"metrics"`
	LatencyHistogram [][2]float64               `json:"latency_histogram"`
}

type k6SummaryMetric struct {
	Count      *float64                 `json:"count"`
	Rate       *float64                 `json:"rate"`
	Value      *float64                 `json:"value"`
	Max        *float64                 `json:"max"`
	Min        *float64                 `json:"min"`
	Avg        *float64                 `json:"avg"`
	Med        *float64                 `json:"med"`
	P90        *float64                 `json:"p(90)"`
	P95        *float64                 `json:"p(95)"`
	P99        *float64                 `json:"p(99)"`
	Passes     *float64                 `json:"passes"`
	Fails      *float64                 `json:"fails"`
	Thresholds map[string]k6ThresholdOK `json:"thresholds"`
	Values     *k6SummaryMetricValues   `json:"values"`
}

type k6SummaryMetricValues struct {
	Count  *float64 `json:"count"`
	Rate   *float64 `json:"rate"`
	Value  *float64 `json:"value"`
	Max    *float64 `json:"max"`
	Min    *float64 `json:"min"`
	Avg    *float64 `json:"avg"`
	Med    *float64 `json:"med"`
	P90    *float64 `json:"p(90)"`
	P95    *float64 `json:"p(95)"`
	P99    *float64 `json:"p(99)"`
	Passes *float64 `json:"passes"`
	Fails  *float64 `json:"fails"`
}

func (m *k6SummaryMetric) UnmarshalJSON(raw []byte) error {
	type plain k6SummaryMetric
	var value plain
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	*m = k6SummaryMetric(value)
	if v := m.Values; v != nil {
		if m.Count == nil {
			m.Count = v.Count
		}
		if m.Rate == nil {
			m.Rate = v.Rate
		}
		if m.Value == nil {
			m.Value = v.Value
		}
		if m.Max == nil {
			m.Max = v.Max
		}
		if m.Min == nil {
			m.Min = v.Min
		}
		if m.Avg == nil {
			m.Avg = v.Avg
		}
		if m.Med == nil {
			m.Med = v.Med
		}
		if m.P90 == nil {
			m.P90 = v.P90
		}
		if m.P95 == nil {
			m.P95 = v.P95
		}
		if m.P99 == nil {
			m.P99 = v.P99
		}
		if m.Passes == nil {
			m.Passes = v.Passes
		}
		if m.Fails == nil {
			m.Fails = v.Fails
		}
	}
	return nil
}

type k6ThresholdOK struct {
	OK bool `json:"ok"`
}

// ParseMetrics extracts performance metrics from k6 --summary-export JSON, falling back to stdout
// when summary JSON is missing or malformed. Handles incomplete output safely.
func ParseMetrics(summaryJSON []byte, stdout string, exitCode int) (ParsedMetrics, error) {
	if strings.TrimSpace(stdout) != "" {
		// Kubernetes logs mix the JSON line returned by k6 handleSummary with ordinary
		// runner output. Find the emitted JSON record so its mergeable histogram survives.
		lines := strings.Split(stdout, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			line := strings.TrimSpace(lines[i])
			if !strings.HasPrefix(line, "{") {
				continue
			}
			if parsed, err := parseSummaryJSON([]byte(line), exitCode); err == nil && len(parsed.LatencyHistogram) > 0 {
				return parsed, nil
			}
		}
		if parsed, err := parseSummaryJSON([]byte(stdout), exitCode); err == nil && len(parsed.LatencyHistogram) > 0 {
			return parsed, nil
		}
	}
	if len(strings.TrimSpace(string(summaryJSON))) > 0 {
		if parsed, err := parseSummaryJSON(summaryJSON, exitCode); err == nil {
			return parsed, nil
		}
	}

	if strings.TrimSpace(stdout) != "" {
		if parsed, err := parseStdoutSummary(stdout, exitCode); err == nil {
			return parsed, nil
		}
	}

	return ParsedMetrics{}, ErrMetricsUnavailable
}

func parseSummaryJSON(raw []byte, exitCode int) (ParsedMetrics, error) {
	var doc k6SummaryExport
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ParsedMetrics{}, fmt.Errorf("%w: invalid summary JSON: %v", ErrMetricsUnavailable, err)
	}
	if len(doc.Metrics) == 0 {
		return ParsedMetrics{}, fmt.Errorf("%w: summary JSON contains no metrics", ErrMetricsUnavailable)
	}

	reqsMetric, hasReqs := doc.Metrics["http_reqs"]
	iterMetric, hasIters := doc.Metrics["iterations"]
	if !hasReqs && !hasIters {
		return ParsedMetrics{}, fmt.Errorf("%w: summary JSON missing http_reqs and iterations", ErrMetricsUnavailable)
	}

	out := ParsedMetrics{
		ThresholdsPassed: exitCode != k6ExitThresholdsFailed,
	}

	for _, metric := range doc.Metrics {
		for _, th := range metric.Thresholds {
			if !th.OK {
				out.ThresholdsPassed = false
			}
		}
	}

	if hasReqs {
		if reqsMetric.Count != nil {
			out.TotalRequests = clampNonNegInt64(*reqsMetric.Count)
		}
		if reqsMetric.Rate != nil {
			out.RequestsPerSecond = clampNonNegFloat(*reqsMetric.Rate)
		}
	}

	if hasIters && iterMetric.Count != nil {
		out.TotalIterations = clampNonNegInt64(*iterMetric.Count)
	}
	if len(doc.LatencyHistogram) > 0 {
		out.LatencyHistogram = make([]LatencyHistogramBucket, 0, len(doc.LatencyHistogram))
		for _, pair := range doc.LatencyHistogram {
			idx := int(clampNonNegInt64(pair[0]))
			count := clampNonNegInt64(pair[1])
			if count > 0 {
				out.LatencyHistogram = append(out.LatencyHistogram, LatencyHistogramBucket{Milliseconds: idx, Count: count})
			}
		}
		out.MedianLatency = histogramPercentile(out.LatencyHistogram, out.TotalRequests, 0.50)
		out.P90Latency = histogramPercentile(out.LatencyHistogram, out.TotalRequests, 0.90)
		out.P95Latency = histogramPercentile(out.LatencyHistogram, out.TotalRequests, 0.95)
		out.P99Latency = histogramPercentile(out.LatencyHistogram, out.TotalRequests, 0.99)
	}

	if failedMetric, ok := doc.Metrics["http_req_failed"]; ok {
		// In k6, http_req_failed is a Rate metric: passes = failed requests, fails = successful requests.
		if failedMetric.Passes != nil {
			out.FailedRequests = clampNonNegInt64(*failedMetric.Passes)
		}
		if failedMetric.Fails != nil {
			out.SuccessfulRequests = clampNonNegInt64(*failedMetric.Fails)
		}
		if failedMetric.Value != nil {
			out.ErrorRate = clampRate(*failedMetric.Value)
		} else if failedMetric.Rate != nil {
			out.ErrorRate = clampRate(*failedMetric.Rate)
		}
	}

	if out.TotalRequests > 0 {
		if out.FailedRequests > out.TotalRequests {
			out.FailedRequests = out.TotalRequests
		}
		if out.SuccessfulRequests == 0 && out.FailedRequests < out.TotalRequests {
			out.SuccessfulRequests = out.TotalRequests - out.FailedRequests
		}
		if out.ErrorRate == 0 && out.FailedRequests > 0 {
			out.ErrorRate = clampRate(float64(out.FailedRequests) / float64(out.TotalRequests))
		}
	}

	if durMetric, ok := doc.Metrics["http_req_duration"]; ok {
		if durMetric.Avg != nil {
			out.AverageLatency = clampNonNegFloat(*durMetric.Avg)
		}
		if durMetric.Min != nil {
			out.MinLatency = clampNonNegFloat(*durMetric.Min)
		}
		if durMetric.Med != nil {
			out.MedianLatency = clampNonNegFloat(*durMetric.Med)
		}
		if durMetric.Max != nil {
			out.MaxLatency = clampNonNegFloat(*durMetric.Max)
		}
		if durMetric.P90 != nil {
			out.P90Latency = clampNonNegFloat(*durMetric.P90)
		}
		if durMetric.P95 != nil {
			out.P95Latency = clampNonNegFloat(*durMetric.P95)
		}
		if durMetric.P99 != nil {
			out.P99Latency = clampNonNegFloat(*durMetric.P99)
		}
	}

	if vusMax, ok := doc.Metrics["vus_max"]; ok {
		switch {
		case vusMax.Max != nil:
			out.ActualVirtualUsers = int(clampNonNegInt64(*vusMax.Max))
		case vusMax.Value != nil:
			out.ActualVirtualUsers = int(clampNonNegInt64(*vusMax.Value))
		}
	} else if vus, ok := doc.Metrics["vus"]; ok {
		switch {
		case vus.Max != nil:
			out.ActualVirtualUsers = int(clampNonNegInt64(*vus.Max))
		case vus.Value != nil:
			out.ActualVirtualUsers = int(clampNonNegInt64(*vus.Value))
		}
	}

	return out, nil
}

func histogramPercentile(buckets []LatencyHistogramBucket, total int64, p float64) float64 {
	if total <= 0 {
		return 0
	}
	rank := int64(math.Ceil(float64(total) * p))
	if rank < 1 {
		rank = 1
	}
	var seen int64
	for _, b := range buckets {
		seen += b.Count
		if seen >= rank {
			return float64(b.Milliseconds)
		}
	}
	return 60001
}

// AggregateMetrics combines worker counters, request-weighted means and merged latency buckets.
// Percentiles come from the merged histogram rather than an average of per-worker percentiles.
func AggregateMetrics(workers []ParsedMetrics, duration time.Duration) (ParsedMetrics, error) {
	if len(workers) == 0 || duration <= 0 {
		return ParsedMetrics{}, errors.New("distributed metrics require workers and positive duration")
	}
	merged := ParsedMetrics{ThresholdsPassed: true}
	hist := map[int]int64{}
	weightedLatency := 0.0
	hasHistogram := false
	for _, m := range workers {
		merged.TotalRequests += m.TotalRequests
		merged.SuccessfulRequests += m.SuccessfulRequests
		merged.FailedRequests += m.FailedRequests
		merged.TotalIterations += m.TotalIterations
		merged.ActualVirtualUsers += m.ActualVirtualUsers
		merged.ThresholdsPassed = merged.ThresholdsPassed && m.ThresholdsPassed
		if m.TotalRequests > 0 {
			weightedLatency += m.AverageLatency * float64(m.TotalRequests)
			if merged.MinLatency == 0 || m.MinLatency < merged.MinLatency {
				merged.MinLatency = m.MinLatency
			}
			if m.MaxLatency > merged.MaxLatency {
				merged.MaxLatency = m.MaxLatency
			}
		}
		for _, b := range m.LatencyHistogram {
			hasHistogram = true
			hist[b.Milliseconds] += b.Count
		}
	}
	if merged.TotalRequests > 0 {
		merged.AverageLatency = weightedLatency / float64(merged.TotalRequests)
		merged.ErrorRate = float64(merged.FailedRequests) / float64(merged.TotalRequests)
	}
	merged.RequestsPerSecond = float64(merged.TotalRequests) / duration.Seconds()
	if !hasHistogram {
		return ParsedMetrics{}, errors.New("distributed worker summary omitted latency histogram; cannot aggregate percentiles")
	}
	for bucket, count := range hist {
		merged.LatencyHistogram = append(merged.LatencyHistogram, LatencyHistogramBucket{Milliseconds: bucket, Count: count})
	}
	sort.Slice(merged.LatencyHistogram, func(i, j int) bool {
		return merged.LatencyHistogram[i].Milliseconds < merged.LatencyHistogram[j].Milliseconds
	})
	merged.MedianLatency = histogramPercentile(merged.LatencyHistogram, merged.TotalRequests, .5)
	merged.P90Latency = histogramPercentile(merged.LatencyHistogram, merged.TotalRequests, .90)
	merged.P95Latency = histogramPercentile(merged.LatencyHistogram, merged.TotalRequests, .95)
	merged.P99Latency = histogramPercentile(merged.LatencyHistogram, merged.TotalRequests, .99)
	return merged, nil
}

var (
	reCountRate = regexp.MustCompile(`^\s*([a-zA-Z0-9_]+)\.+:\s+(\d+)\s+([\d.]+)/s`)
	reFailed    = regexp.MustCompile(`^\s*http_req_failed\.+:\s+([\d.]+)%\s+(\d+)\s+out of\s+(\d+)`)
	reDuration  = regexp.MustCompile(`^\s*http_req_duration\.+:\s+(.+)$`)
	reVUs       = regexp.MustCompile(`^\s*vus_max\.+:\s+(\d+)\s+min=\d+\s+max=(\d+)`)
	reStatPair  = regexp.MustCompile(`(avg|min|med|max|p\(90\)|p\(95\)|p\(99\))=([\d.]+)(µs|us|ms|s|m)`)
)

func parseStdoutSummary(stdout string, exitCode int) (ParsedMetrics, error) {
	out := ParsedMetrics{
		ThresholdsPassed: exitCode != k6ExitThresholdsFailed,
	}
	foundAny := false

	for _, line := range strings.Split(stdout, "\n") {
		if m := reCountRate.FindStringSubmatch(line); len(m) == 4 {
			count, _ := strconv.ParseInt(m[2], 10, 64)
			rate, _ := strconv.ParseFloat(m[3], 64)
			switch m[1] {
			case "http_reqs":
				out.TotalRequests = count
				out.RequestsPerSecond = clampNonNegFloat(rate)
				foundAny = true
			case "iterations":
				out.TotalIterations = count
				foundAny = true
			}
		}

		if m := reFailed.FindStringSubmatch(line); len(m) == 4 {
			pct, _ := strconv.ParseFloat(m[1], 64)
			failed, _ := strconv.ParseInt(m[2], 10, 64)
			total, _ := strconv.ParseInt(m[3], 10, 64)
			out.FailedRequests = failed
			if total > 0 && out.TotalRequests == 0 {
				out.TotalRequests = total
			}
			out.ErrorRate = clampRate(pct / 100.0)
			foundAny = true
		}

		if m := reDuration.FindStringSubmatch(line); len(m) == 2 {
			for _, stat := range reStatPair.FindAllStringSubmatch(m[1], -1) {
				val, _ := strconv.ParseFloat(stat[2], 64)
				ms := toMilliseconds(val, stat[3])
				switch stat[1] {
				case "avg":
					out.AverageLatency = ms
				case "min":
					out.MinLatency = ms
				case "med":
					out.MedianLatency = ms
				case "max":
					out.MaxLatency = ms
				case "p(90)":
					out.P90Latency = ms
				case "p(95)":
					out.P95Latency = ms
				case "p(99)":
					out.P99Latency = ms
				}
			}
			foundAny = true
		}

		if m := reVUs.FindStringSubmatch(line); len(m) == 3 {
			maxVUs, _ := strconv.Atoi(m[2])
			out.ActualVirtualUsers = maxVUs
		}
	}

	if !foundAny {
		return ParsedMetrics{}, ErrMetricsUnavailable
	}

	if out.TotalRequests >= out.FailedRequests {
		out.SuccessfulRequests = out.TotalRequests - out.FailedRequests
	}
	return out, nil
}

func toMilliseconds(val float64, unit string) float64 {
	switch unit {
	case "µs", "us":
		return val / 1000.0
	case "ms":
		return val
	case "s":
		return val * 1000.0
	case "m":
		return val * 60000.0
	default:
		return val
	}
}

func clampNonNegInt64(v float64) int64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	return int64(math.Round(v))
}

func clampNonNegFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	return v
}

func clampRate(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
