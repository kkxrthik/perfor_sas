package service

import (
	"context"
	"time"
)

// DBPinger checks database reachability for readiness evaluation.
type DBPinger interface {
	Ping(ctx context.Context) error
}

// HealthReport represents the service liveness payload.
type HealthReport struct {
	Status    string    `json:"status"`
	Service   string    `json:"service"`
	Timestamp time.Time `json:"timestamp"`
}

// ReadinessReport represents the service and database readiness payload.
type ReadinessReport struct {
	Status    string    `json:"status"`
	Service   string    `json:"service"`
	Database  string    `json:"database"`
	Timestamp time.Time `json:"timestamp"`
}

// HealthService computes health and readiness status independently of HTTP transport concerns.
type HealthService struct {
	serviceName string
	now         func() time.Time
	db          DBPinger
}

// NewHealthService creates a HealthService for the given service name.
func NewHealthService(serviceName string) *HealthService {
	return NewHealthServiceWithDeps(serviceName, nil, time.Now)
}

// NewHealthServiceWithClock creates a HealthService with a custom clock for deterministic testing.
func NewHealthServiceWithClock(serviceName string, now func() time.Time) *HealthService {
	return NewHealthServiceWithDeps(serviceName, nil, now)
}

// NewHealthServiceWithDeps creates a HealthService with a database pinger and custom clock.
func NewHealthServiceWithDeps(serviceName string, db DBPinger, now func() time.Time) *HealthService {
	if now == nil {
		now = time.Now
	}
	return &HealthService{
		serviceName: serviceName,
		now:         now,
		db:          db,
	}
}

// Check returns the current liveness report in UTC.
func (s *HealthService) Check() HealthReport {
	return HealthReport{
		Status:    "ok",
		Service:   s.serviceName,
		Timestamp: s.now().UTC(),
	}
}

// CheckReadiness verifies database connectivity and returns the readiness report and ready state.
func (s *HealthService) CheckReadiness(ctx context.Context) (ReadinessReport, bool) {
	now := s.now().UTC()
	if s.db == nil {
		return ReadinessReport{
			Status:    "not_ready",
			Service:   s.serviceName,
			Database:  "unavailable",
			Timestamp: now,
		}, false
	}

	if err := s.db.Ping(ctx); err != nil {
		return ReadinessReport{
			Status:    "not_ready",
			Service:   s.serviceName,
			Database:  "unavailable",
			Timestamp: now,
		}, false
	}

	return ReadinessReport{
		Status:    "ready",
		Service:   s.serviceName,
		Database:  "up",
		Timestamp: now,
	}, true
}
