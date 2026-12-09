package middleware

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/metrics"
)

// Metrics records backend HTTP request counts, latency histograms, error counts, and in-flight requests.
func Metrics(collector *metrics.Collector) Middleware {
	if collector == nil {
		return nil
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			collector.IncInFlightRequests()
			defer collector.DecInFlightRequests()

			rec := &statusRecorder{
				ResponseWriter: w,
				statusCode:     http.StatusOK,
			}

			next.ServeHTTP(rec, r)

			route := resolveMetricRoute(r, rec.statusCode)
			status := strconv.Itoa(rec.statusCode)
			collector.ObserveHTTPRequest(r.Method, route, status, rec.statusCode, time.Since(start))
		})
	}
}

func resolveMetricRoute(r *http.Request, statusCode int) string {
	if r.Pattern != "" {
		// Go 1.22+ ServeMux sets r.Pattern like "GET /api/tests/{id}" or "/health".
		if _, path, ok := strings.Cut(r.Pattern, " "); ok && path != "" {
			return path
		}
		return r.Pattern
	}
	if r.Method == http.MethodOptions {
		return "cors_preflight"
	}
	switch statusCode {
	case http.StatusNotFound:
		return "not_found"
	case http.StatusMethodNotAllowed:
		return "method_not_allowed"
	default:
		return "unmatched"
	}
}
