package k6runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// ExecutionSpec holds the validated parameters needed to generate and run a k6 load test.
type ExecutionSpec struct {
	JobID               string
	DistributedWorkerID string
	URL                 string
	Method              string
	VirtualUsers        int
	DurationSeconds     int
	TimeoutSeconds      int
	Headers             map[string]string
	Body                string
	ResolvedIPs         []string
	StartAt             time.Time
}

// String redacts Headers and Body so secrets never appear in logs.
func (s ExecutionSpec) String() string {
	return fmt.Sprintf(
		"ExecutionSpec{JobID:%s Method:%s URL:%s VUs:%d Duration:%ds Timeout:%ds Headers:[REDACTED] Body:[REDACTED]}",
		s.JobID, s.Method, s.URL, s.VirtualUsers, s.DurationSeconds, s.TimeoutSeconds,
	)
}

// GoString implements fmt.GoStringer to ensure %#v never leaks secrets.
func (s ExecutionSpec) GoString() string {
	return s.String()
}

// GenerateScript renders a deterministic k6 JavaScript test from validated ExecutionSpec fields.
// All dynamic values are encoded with json.Marshal so arbitrary JavaScript cannot be injected.
func GenerateScript(spec ExecutionSpec) (string, error) {
	method := strings.ToUpper(strings.TrimSpace(spec.Method))
	switch method {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
	default:
		return "", fmt.Errorf("unsupported HTTP method %q", spec.Method)
	}

	if strings.TrimSpace(spec.URL) == "" {
		return "", errors.New("target URL is required")
	}
	if spec.VirtualUsers < 1 {
		return "", errors.New("virtual users must be >= 1")
	}
	if spec.DurationSeconds < 1 {
		return "", errors.New("duration seconds must be >= 1")
	}
	if spec.TimeoutSeconds < 1 {
		return "", errors.New("timeout seconds must be >= 1")
	}

	headers := spec.Headers
	if headers == nil {
		headers = map[string]string{}
	}

	urlJSON, err := json.Marshal(spec.URL)
	if err != nil {
		return "", fmt.Errorf("marshal URL: %w", err)
	}
	methodJSON, err := json.Marshal(method)
	if err != nil {
		return "", fmt.Errorf("marshal method: %w", err)
	}
	headersJSON, err := json.Marshal(headers)
	if err != nil {
		return "", fmt.Errorf("marshal headers: %w", err)
	}
	hostsLiteral := "{}"
	if len(spec.ResolvedIPs) > 0 {
		parsedURL, parseErr := url.Parse(spec.URL)
		if parseErr != nil {
			return "", fmt.Errorf("parse target URL: %w", parseErr)
		}
		if hostname := parsedURL.Hostname(); hostname != "" && net.ParseIP(hostname) == nil {
			hostsJSON, marshalErr := json.Marshal(map[string]string{hostname: spec.ResolvedIPs[0]})
			if marshalErr != nil {
				return "", fmt.Errorf("marshal validated DNS addresses: %w", marshalErr)
			}
			hostsLiteral = string(hostsJSON)
		}
	}

	bodyLiteral := "null"
	if spec.Body != "" && (method == "POST" || method == "PUT" || method == "PATCH") {
		bodyBytes, err := json.Marshal(spec.Body)
		if err != nil {
			return "", fmt.Errorf("marshal body: %w", err)
		}
		bodyLiteral = string(bodyBytes)
	}

	durationLiteral, _ := json.Marshal(fmt.Sprintf("%ds", spec.DurationSeconds))
	timeoutLiteral, _ := json.Marshal(fmt.Sprintf("%ds", spec.TimeoutSeconds))

	startAtMillis := int64(0)
	if !spec.StartAt.IsZero() {
		startAtMillis = spec.StartAt.UnixMilli()
	}
	script := fmt.Sprintf(`import http from 'k6/http';
import { check } from 'k6';
import { sleep } from 'k6';
import { Counter } from 'k6/metrics';

const TARGET_URL = %s;
const HTTP_METHOD = %s;
const REQUEST_HEADERS = %s;
const REQUEST_BODY = %s;
const REQUEST_TIMEOUT = %s;
const START_AT_MS = %d;
const LATENCY_BUCKET_WIDTH_MS = 10;
const LATENCY_BUCKET_COUNT = %d;
const LATENCY_BUCKETS = Array.from({ length: LATENCY_BUCKET_COUNT }, (_, i) => new Counter('latency_bucket_' + i));

export const options = {
  vus: %d,
  duration: %s,
  hosts: %s,
};

export default function () {
  while (Date.now() < START_AT_MS) sleep(0.05);
  const params = {
    headers: REQUEST_HEADERS,
    timeout: REQUEST_TIMEOUT,
    redirects: 0,
  };
  const res = http.request(HTTP_METHOD, TARGET_URL, REQUEST_BODY, params);
  const responseDuration = res.timings.sending + res.timings.waiting + res.timings.receiving;
  const durationBucket = Math.min(LATENCY_BUCKET_COUNT - 1, Math.max(0, Math.floor(responseDuration / LATENCY_BUCKET_WIDTH_MS)));
  LATENCY_BUCKETS[durationBucket].add(1);
  check(res, {
    'response received': (r) => r.status > 0,
    'status is below 500': (r) => r.status > 0 && r.status < 500,
  });
}

export function handleSummary(data) {
  const latencyHistogram = [];
  for (let i = 0; i < LATENCY_BUCKET_COUNT; i++) {
    const metric = data.metrics['latency_bucket_' + i];
    const count = metric && metric.values ? metric.values.count : 0;
    if (count > 0) latencyHistogram.push([i * LATENCY_BUCKET_WIDTH_MS, count]);
  }
  return { stdout: JSON.stringify({ metrics: data.metrics, latency_histogram: latencyHistogram }) + '\\n' };
}
`, string(urlJSON), string(methodJSON), string(headersJSON), bodyLiteral, string(timeoutLiteral), startAtMillis, spec.TimeoutSeconds*100+2, spec.VirtualUsers, string(durationLiteral), hostsLiteral)

	return script, nil
}
