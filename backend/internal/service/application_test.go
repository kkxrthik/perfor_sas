package service

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/security"
)

type memoryAppRepo struct {
	mu        sync.RWMutex
	apps      map[string]models.Application
	endpoints map[string]models.Endpoint
}

func newMemoryAppRepo() *memoryAppRepo {
	return &memoryAppRepo{
		apps:      make(map[string]models.Application),
		endpoints: make(map[string]models.Endpoint),
	}
}

func (m *memoryAppRepo) CreateApplication(_ context.Context, app models.Application) (models.Application, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	app.CreatedAt = now
	app.UpdatedAt = now
	m.apps[app.ID] = app
	return app, nil
}

func (m *memoryAppRepo) ListApplicationsByUser(_ context.Context, userID string) ([]models.Application, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]models.Application, 0)
	for _, app := range m.apps {
		if app.UserID == userID {
			res = append(res, app)
		}
	}
	return res, nil
}

func (m *memoryAppRepo) GetApplicationByID(_ context.Context, id string) (models.Application, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	app, ok := m.apps[id]
	if !ok {
		return models.Application{}, repository.ErrApplicationNotFound
	}
	return app, nil
}

func (m *memoryAppRepo) UpdateApplication(_ context.Context, app models.Application) (models.Application, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.apps[app.ID]
	if !ok || existing.UserID != app.UserID {
		return models.Application{}, repository.ErrApplicationNotFound
	}
	existing.ApplicationName = app.ApplicationName
	existing.Description = app.Description
	existing.UpdatedAt = time.Now().UTC()
	m.apps[app.ID] = existing
	return existing, nil
}

func (m *memoryAppRepo) DeleteApplication(_ context.Context, id, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.apps[id]
	if !ok || existing.UserID != userID {
		return repository.ErrApplicationNotFound
	}
	delete(m.apps, id)
	for epID, ep := range m.endpoints {
		if ep.ApplicationID == id {
			delete(m.endpoints, epID)
		}
	}
	return nil
}

func (m *memoryAppRepo) CreateEndpoint(_ context.Context, endpoint models.Endpoint) (models.Endpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	endpoint.CreatedAt = now
	endpoint.UpdatedAt = now
	m.endpoints[endpoint.ID] = endpoint
	return endpoint, nil
}

func (m *memoryAppRepo) ListEndpointsByApplication(_ context.Context, applicationID string) ([]models.Endpoint, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]models.Endpoint, 0)
	for _, ep := range m.endpoints {
		if ep.ApplicationID == applicationID {
			res = append(res, ep)
		}
	}
	return res, nil
}

func (m *memoryAppRepo) GetEndpointWithOwner(_ context.Context, endpointID string) (models.Endpoint, string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ep, ok := m.endpoints[endpointID]
	if !ok {
		return models.Endpoint{}, "", repository.ErrEndpointNotFound
	}
	app, ok := m.apps[ep.ApplicationID]
	if !ok {
		return models.Endpoint{}, "", repository.ErrEndpointNotFound
	}
	return ep, app.UserID, nil
}

func (m *memoryAppRepo) UpdateEndpoint(_ context.Context, endpoint models.Endpoint) (models.Endpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.endpoints[endpoint.ID]
	if !ok {
		return models.Endpoint{}, repository.ErrEndpointNotFound
	}
	existing.EndpointURL = endpoint.EndpointURL
	existing.HTTPMethod = endpoint.HTTPMethod
	existing.AuthType = endpoint.AuthType
	existing.UpdatedAt = time.Now().UTC()
	m.endpoints[endpoint.ID] = existing
	return existing, nil
}

func (m *memoryAppRepo) DeleteEndpoint(_ context.Context, endpointID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.endpoints[endpointID]; !ok {
		return repository.ErrEndpointNotFound
	}
	delete(m.endpoints, endpointID)
	return nil
}

type mockIPResolver struct {
	ips map[string][]net.IPAddr
}

func (m *mockIPResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	res, ok := m.ips[host]
	if !ok {
		return nil, errors.New("unknown host")
	}
	return res, nil
}

func TestApplicationServiceCRUDAndOwnership(t *testing.T) {
	resolver := &mockIPResolver{
		ips: map[string][]net.IPAddr{
			"api.example.com": {{IP: net.ParseIP("93.184.216.34")}},
		},
	}
	svc := NewApplicationService(newMemoryAppRepo(), security.NewURLValidatorWithResolver(resolver, time.Second))

	ctx := context.Background()
	userA := uuid.NewString()
	userB := uuid.NewString()

	// Create application as User A
	app, err := svc.CreateApplication(ctx, userA, "Payments API", "Core checkout service")
	if err != nil {
		t.Fatalf("CreateApplication() error: %v", err)
	}

	// User B sees 0 applications
	bApps, err := svc.ListApplications(ctx, userB)
	if err != nil {
		t.Fatalf("ListApplications(userB) error: %v", err)
	}
	if len(bApps) != 0 {
		t.Fatalf("expected 0 apps for userB, got %d", len(bApps))
	}

	// User B cannot view, update, or delete User A's application
	if _, err := svc.GetApplicationDetails(ctx, userB, app.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("GetApplicationDetails(userB) error = %v, want ErrForbidden", err)
	}
	if _, err := svc.UpdateApplication(ctx, userB, app.ID, "Hacked", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("UpdateApplication(userB) error = %v, want ErrForbidden", err)
	}
	if err := svc.DeleteApplication(ctx, userB, app.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("DeleteApplication(userB) error = %v, want ErrForbidden", err)
	}

	// Register endpoints for all supported HTTP methods
	var firstEndpoint models.Endpoint
	for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		ep, err := svc.RegisterEndpoint(ctx, userA, app.ID, "https://api.example.com/v1/orders", method, "bearer")
		if err != nil {
			t.Fatalf("RegisterEndpoint(%s) error: %v", method, err)
		}
		if firstEndpoint.ID == "" {
			firstEndpoint = ep
		}
	}

	// Reject unsupported HTTP method
	var valErr *ValidationError
	if _, err := svc.RegisterEndpoint(ctx, userA, app.ID, "https://api.example.com/v1/orders", "TRACE", "none"); !errors.As(err, &valErr) {
		t.Fatalf("expected ValidationError for TRACE method, got %v", err)
	}

	// User B cannot register, list, update, delete, or revalidate User A's endpoints
	if _, err := svc.RegisterEndpoint(ctx, userB, app.ID, "https://api.example.com/v1/orders", "GET", "none"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("RegisterEndpoint(userB) error = %v, want ErrForbidden", err)
	}
	if _, err := svc.ListEndpoints(ctx, userB, app.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ListEndpoints(userB) error = %v, want ErrForbidden", err)
	}
	if _, err := svc.UpdateEndpoint(ctx, userB, firstEndpoint.ID, "https://api.example.com/v2/orders", "POST", "none"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("UpdateEndpoint(userB) error = %v, want ErrForbidden", err)
	}
	if err := svc.DeleteEndpoint(ctx, userB, firstEndpoint.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("DeleteEndpoint(userB) error = %v, want ErrForbidden", err)
	}
	if _, _, err := svc.RevalidateEndpointTarget(ctx, userB, firstEndpoint.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("RevalidateEndpointTarget(userB) error = %v, want ErrForbidden", err)
	}

	// DNS rebinding caught during RevalidateEndpointTarget
	resolver.ips["api.example.com"] = []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}
	if _, _, err := svc.RevalidateEndpointTarget(ctx, userA, firstEndpoint.ID); !errors.As(err, &valErr) {
		t.Fatalf("RevalidateEndpointTarget() after DNS rebind error = %v, want *ValidationError", err)
	}
}
