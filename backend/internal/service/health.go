package service

import "time"

// HealthReport represents the service health payload.
type HealthReport struct {
	Status    string    `json:"status"`
	Service   string    `json:"service"`
	Timestamp time.Time `json:"timestamp"`
}

// HealthService computes health status independently of HTTP transport concerns.
type HealthService struct {
	serviceName string
	now         func() time.Time
}

// NewHealthService creates a HealthService for the given service name.
func NewHealthService(serviceName string) *HealthService {
	return NewHealthServiceWithClock(serviceName, time.Now)
}

// NewHealthServiceWithClock creates a HealthService with a custom clock for deterministic testing.
func NewHealthServiceWithClock(serviceName string, now func() time.Time) *HealthService {
	if now == nil {
		now = time.Now
	}
	return &HealthService{
		serviceName: serviceName,
		now:         now,
	}
}

// Check returns the current health report in UTC.
func (s *HealthService) Check() HealthReport {
	return HealthReport{
		Status:    "ok",
		Service:   s.serviceName,
		Timestamp: s.now().UTC(),
	}
}
