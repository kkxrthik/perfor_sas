package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/handlers"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/security"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

type stubDBPinger struct {
	err error
}

func (s stubDBPinger) Ping(context.Context) error {
	return s.err
}

type inMemoryUserRepo struct {
	mu      sync.RWMutex
	byID    map[string]models.User
	byEmail map[string]models.User
	revoked map[string]time.Time
}

func newInMemoryUserRepo() *inMemoryUserRepo {
	return &inMemoryUserRepo{
		byID:    make(map[string]models.User),
		byEmail: make(map[string]models.User),
		revoked: make(map[string]time.Time),
	}
}

func (m *inMemoryUserRepo) Create(_ context.Context, user models.User) (models.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.byEmail[user.Email]; exists {
		return models.User{}, repository.ErrEmailAlreadyExists
	}
	now := time.Now().UTC()
	user.CreatedAt = now
	user.UpdatedAt = now
	m.byID[user.ID] = user
	m.byEmail[user.Email] = user
	return user, nil
}

func (m *inMemoryUserRepo) GetByEmail(_ context.Context, email string) (models.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.byEmail[email]
	if !ok {
		return models.User{}, repository.ErrUserNotFound
	}
	return u, nil
}

func (m *inMemoryUserRepo) GetByID(_ context.Context, id string) (models.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.byID[id]
	if !ok {
		return models.User{}, repository.ErrUserNotFound
	}
	return u, nil
}

func (m *inMemoryUserRepo) RevokeToken(_ context.Context, jti, _ string, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revoked[jti] = expiresAt
	return nil
}

func (m *inMemoryUserRepo) IsTokenRevoked(_ context.Context, jti string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.revoked[jti]
	return ok, nil
}

func TestRouterHealthAndMiddleware(t *testing.T) {
	var logBuf bytes.Buffer
	logger := log.New(&logBuf, "", 0)
	fixedTime := time.Date(2026, 12, 6, 10, 30, 0, 0, time.UTC)

	svc := service.NewHealthServiceWithDeps("pertaas-backend", stubDBPinger{}, func() time.Time {
		return fixedTime
	})
	healthHandler := handlers.NewHealthHandler(svc)
	readyHandler := handlers.NewReadyHandler(svc)
	cfg := config.Config{
		ServiceName:        "pertaas-backend",
		CORSAllowedOrigins: []string{"http://localhost:5173"},
	}

	router := NewRouter(healthHandler, readyHandler, cfg, logger)

	t.Run("GET /health returns 200 and CORS headers", func(t *testing.T) {
		logBuf.Reset()
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		req.Header.Set("Origin", "http://localhost:5173")
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusOK)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
			t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "http://localhost:5173")
		}

		var body service.HealthReport
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("failed to decode body: %v", err)
		}
		if body.Status != "ok" || body.Service != "pertaas-backend" || !body.Timestamp.Equal(fixedTime) {
			t.Errorf("unexpected health payload: %+v", body)
		}
		if !strings.Contains(logBuf.String(), "GET /health status=200") {
			t.Errorf("expected request log entry, got %q", logBuf.String())
		}
	})

	t.Run("GET /health/ready returns 200 when database is up", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusOK)
		}
		var body service.ReadinessReport
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("failed to decode body: %v", err)
		}
		if body.Status != "ready" || body.Database != "up" {
			t.Errorf("unexpected readiness payload: %+v", body)
		}
	})

	t.Run("GET /health/ready returns 503 when database is down", func(t *testing.T) {
		downSvc := service.NewHealthServiceWithDeps(
			"pertaas-backend",
			stubDBPinger{err: errors.New("dial refused")},
			func() time.Time { return fixedTime },
		)
		downRouter := NewRouter(handlers.NewHealthHandler(downSvc), handlers.NewReadyHandler(downSvc), cfg, logger)

		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()

		downRouter.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusServiceUnavailable)
		}
	})

	t.Run("OPTIONS /health succeeds for allowed origin", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodOptions, "/health", nil)
		req.Header.Set("Origin", "http://localhost:5173")
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusNoContent)
		}
	})

	t.Run("POST /health returns 405 Method Not Allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/health", nil)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
		}
	})

	t.Run("unknown route returns 404 Not Found", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/unknown", nil)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusNotFound)
		}
	})
}

func TestRouterAuthFlow(t *testing.T) {
	var logBuf bytes.Buffer
	logger := log.New(&logBuf, "", 0)

	healthSvc := service.NewHealthServiceWithDeps("pertaas-backend", stubDBPinger{}, nil)
	authSvc, err := service.NewAuthService(newInMemoryUserRepo(), config.AuthConfig{
		JWTSecret:  "0123456789abcdef0123456789abcdef",
		JWTExpiry:  time.Hour,
		JWTIssuer:  "pertaas-test",
		BcryptCost: bcrypt.MinCost,
	})
	if err != nil {
		t.Fatalf("NewAuthService() unexpected error: %v", err)
	}

	router := NewRouterWithAuth(
		handlers.NewHealthHandler(healthSvc),
		handlers.NewReadyHandler(healthSvc),
		handlers.NewAuthHandler(authSvc),
		authSvc,
		config.Config{
			ServiceName:        "pertaas-backend",
			CORSAllowedOrigins: []string{"http://localhost:5173"},
		},
		logger,
	)

	// Protected routes without token fail with 401
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/auth/me"},
		{http.MethodPost, "/api/auth/logout"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without token = %d, want %d", tc.method, tc.path, rec.Code, http.StatusUnauthorized)
		}
	}

	// Register User A
	regRec := httptest.NewRecorder()
	router.ServeHTTP(regRec, httptest.NewRequest(
		http.MethodPost,
		"/api/auth/register",
		bytes.NewBufferString(`{"name":"User A","email":"usera@example.com","password":"Password123!"}`),
	))
	if regRec.Code != http.StatusCreated {
		t.Fatalf("register User A status = %d, want %d (%s)", regRec.Code, http.StatusCreated, regRec.Body.String())
	}

	// Duplicate registration returns 409
	dupRec := httptest.NewRecorder()
	router.ServeHTTP(dupRec, httptest.NewRequest(
		http.MethodPost,
		"/api/auth/register",
		bytes.NewBufferString(`{"name":"User A Dup","email":"usera@example.com","password":"Password123!"}`),
	))
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("duplicate register status = %d, want %d", dupRec.Code, http.StatusConflict)
	}

	// Register User B
	regBRec := httptest.NewRecorder()
	router.ServeHTTP(regBRec, httptest.NewRequest(
		http.MethodPost,
		"/api/auth/register",
		bytes.NewBufferString(`{"name":"User B","email":"userb@example.com","password":"Password123!"}`),
	))
	if regBRec.Code != http.StatusCreated {
		t.Fatalf("register User B status = %d, want %d", regBRec.Code, http.StatusCreated)
	}

	// Login User A
	loginRec := httptest.NewRecorder()
	router.ServeHTTP(loginRec, httptest.NewRequest(
		http.MethodPost,
		"/api/auth/login",
		bytes.NewBufferString(`{"email":"usera@example.com","password":"Password123!"}`),
	))
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login status = %d, want %d", loginRec.Code, http.StatusOK)
	}
	var loginPayload service.AuthResult
	if err := json.NewDecoder(loginRec.Body).Decode(&loginPayload); err != nil {
		t.Fatalf("decode login payload failed: %v", err)
	}

	// GET /api/auth/me returns only User A
	meReq := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+loginPayload.Token)
	meRec := httptest.NewRecorder()
	router.ServeHTTP(meRec, meReq)
	if meRec.Code != http.StatusOK {
		t.Fatalf("GET /api/auth/me status = %d, want %d", meRec.Code, http.StatusOK)
	}
	var mePayload map[string]models.User
	if err := json.NewDecoder(meRec.Body).Decode(&mePayload); err != nil {
		t.Fatalf("decode me payload failed: %v", err)
	}
	if mePayload["user"].Email != "usera@example.com" {
		t.Errorf("GET /api/auth/me returned %q, want usera@example.com", mePayload["user"].Email)
	}

	// Logout invalidates token
	logoutReq := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	logoutReq.Header.Set("Authorization", "Bearer "+loginPayload.Token)
	logoutRec := httptest.NewRecorder()
	router.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("POST /api/auth/logout status = %d, want %d", logoutRec.Code, http.StatusOK)
	}

	// Token no longer works after logout
	meAfterLogout := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	meAfterLogout.Header.Set("Authorization", "Bearer "+loginPayload.Token)
	meAfterLogoutRec := httptest.NewRecorder()
	router.ServeHTTP(meAfterLogoutRec, meAfterLogout)
	if meAfterLogoutRec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/auth/me after logout = %d, want %d", meAfterLogoutRec.Code, http.StatusUnauthorized)
	}
}

type inMemoryAppRepo struct {
	mu        sync.RWMutex
	apps      map[string]models.Application
	endpoints map[string]models.Endpoint
}

func newInMemoryAppRepo() *inMemoryAppRepo {
	return &inMemoryAppRepo{
		apps:      make(map[string]models.Application),
		endpoints: make(map[string]models.Endpoint),
	}
}

func (m *inMemoryAppRepo) CreateApplication(_ context.Context, app models.Application) (models.Application, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	app.CreatedAt = now
	app.UpdatedAt = now
	m.apps[app.ID] = app
	return app, nil
}

func (m *inMemoryAppRepo) ListApplicationsByUser(_ context.Context, userID string) ([]models.Application, error) {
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

func (m *inMemoryAppRepo) GetApplicationByID(_ context.Context, id string) (models.Application, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	app, ok := m.apps[id]
	if !ok {
		return models.Application{}, repository.ErrApplicationNotFound
	}
	return app, nil
}

func (m *inMemoryAppRepo) UpdateApplication(_ context.Context, app models.Application) (models.Application, error) {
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

func (m *inMemoryAppRepo) DeleteApplication(_ context.Context, id, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.apps[id]
	if !ok || existing.UserID != userID {
		return repository.ErrApplicationNotFound
	}
	delete(m.apps, id)
	return nil
}

func (m *inMemoryAppRepo) CreateEndpoint(_ context.Context, endpoint models.Endpoint) (models.Endpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	endpoint.CreatedAt = now
	endpoint.UpdatedAt = now
	m.endpoints[endpoint.ID] = endpoint
	return endpoint, nil
}

func (m *inMemoryAppRepo) ListEndpointsByApplication(_ context.Context, applicationID string) ([]models.Endpoint, error) {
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

func (m *inMemoryAppRepo) GetEndpointWithOwner(_ context.Context, endpointID string) (models.Endpoint, string, error) {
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

func (m *inMemoryAppRepo) UpdateEndpoint(_ context.Context, endpoint models.Endpoint) (models.Endpoint, error) {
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

func (m *inMemoryAppRepo) DeleteEndpoint(_ context.Context, endpointID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.endpoints[endpointID]; !ok {
		return repository.ErrEndpointNotFound
	}
	delete(m.endpoints, endpointID)
	return nil
}

type stubIPResolver struct {
	ips map[string][]net.IPAddr
}

func (s *stubIPResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	res, ok := s.ips[host]
	if !ok {
		return nil, errors.New("host not found")
	}
	return res, nil
}

func TestRouterApplicationsAndOwnership(t *testing.T) {
	var logBuf bytes.Buffer
	logger := log.New(&logBuf, "", 0)

	healthSvc := service.NewHealthServiceWithDeps("pertaas-backend", stubDBPinger{}, nil)
	authSvc, err := service.NewAuthService(newInMemoryUserRepo(), config.AuthConfig{
		JWTSecret:  "0123456789abcdef0123456789abcdef",
		JWTExpiry:  time.Hour,
		JWTIssuer:  "pertaas-test",
		BcryptCost: bcrypt.MinCost,
	})
	if err != nil {
		t.Fatalf("NewAuthService() unexpected error: %v", err)
	}

	validator := security.NewURLValidatorWithResolver(&stubIPResolver{
		ips: map[string][]net.IPAddr{
			"api.example.com": {{IP: net.ParseIP("93.184.216.34")}},
		},
	}, time.Second)
	appSvc := service.NewApplicationService(newInMemoryAppRepo(), validator)

	router := NewRouterWithDeps(RouterDeps{
		Health:        handlers.NewHealthHandler(healthSvc),
		Ready:         handlers.NewReadyHandler(healthSvc),
		Auth:          handlers.NewAuthHandler(authSvc),
		Applications:  handlers.NewApplicationHandler(appSvc),
		Authenticator: authSvc,
	}, config.Config{
		ServiceName:        "pertaas-backend",
		CORSAllowedOrigins: []string{"http://localhost:5173"},
	}, logger)

	registerUser := func(email string) string {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(
			http.MethodPost,
			"/api/auth/register",
			bytes.NewBufferString(`{"name":"User","email":"`+email+`","password":"Password123!"}`),
		))
		if rec.Code != http.StatusCreated {
			t.Fatalf("register %s status = %d: %s", email, rec.Code, rec.Body.String())
		}
		var res service.AuthResult
		_ = json.NewDecoder(rec.Body).Decode(&res)
		return res.Token
	}

	tokenA := registerUser("owner@example.com")
	tokenB := registerUser("other@example.com")

	doReq := func(method, path, token, body string) *httptest.ResponseRecorder {
		var bodyReader *bytes.Buffer
		if body != "" {
			bodyReader = bytes.NewBufferString(body)
		} else {
			bodyReader = &bytes.Buffer{}
		}
		req := httptest.NewRequest(method, path, bodyReader)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Unauthenticated request rejected
	if rec := doReq(http.MethodGet, "/api/applications", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /api/applications = %d, want 401", rec.Code)
	}

	// User A creates application
	createAppRec := doReq(http.MethodPost, "/api/applications", tokenA, `{"application_name":"Billing Service","description":"Handles invoices"}`)
	if createAppRec.Code != http.StatusCreated {
		t.Fatalf("create app = %d: %s", createAppRec.Code, createAppRec.Body.String())
	}
	var createAppBody map[string]models.Application
	_ = json.NewDecoder(createAppRec.Body).Decode(&createAppBody)
	appID := createAppBody["application"].ID

	// User A registers a valid endpoint
	createEpRec := doReq(http.MethodPost, "/api/applications/"+appID+"/endpoints", tokenA, `{"endpoint_url":"https://api.example.com/v1/invoices","http_method":"POST","auth_type":"bearer"}`)
	if createEpRec.Code != http.StatusCreated {
		t.Fatalf("create endpoint = %d: %s", createEpRec.Code, createEpRec.Body.String())
	}
	var createEpBody map[string]models.Endpoint
	_ = json.NewDecoder(createEpRec.Body).Decode(&createEpBody)
	endpointID := createEpBody["endpoint"].ID

	// SSRF URL blocked
	if rec := doReq(http.MethodPost, "/api/applications/"+appID+"/endpoints", tokenA, `{"endpoint_url":"http://169.254.169.254/latest/meta-data/","http_method":"GET","auth_type":"none"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("SSRF endpoint = %d, want 400", rec.Code)
	}

	// User B cannot access or mutate User A's application or endpoint
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/applications/" + appID, ""},
		{http.MethodPut, "/api/applications/" + appID, `{"application_name":"Hijacked","description":""}`},
		{http.MethodDelete, "/api/applications/" + appID, ""},
		{http.MethodPost, "/api/applications/" + appID + "/endpoints", `{"endpoint_url":"https://api.example.com/x","http_method":"GET","auth_type":"none"}`},
		{http.MethodGet, "/api/applications/" + appID + "/endpoints", ""},
		{http.MethodPut, "/api/endpoints/" + endpointID, `{"endpoint_url":"https://api.example.com/y","http_method":"GET","auth_type":"none"}`},
		{http.MethodDelete, "/api/endpoints/" + endpointID, ""},
	} {
		rec := doReq(tc.method, tc.path, tokenB, tc.body)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("User B %s %s = %d, want 403 (%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// User B list applications does not include User A's app
	listBRec := doReq(http.MethodGet, "/api/applications", tokenB, "")
	if listBRec.Code != http.StatusOK {
		t.Fatalf("User B list apps = %d", listBRec.Code)
	}
	var listBBody map[string][]models.Application
	_ = json.NewDecoder(listBRec.Body).Decode(&listBBody)
	if len(listBBody["applications"]) != 0 {
		t.Fatalf("expected 0 apps for User B, got %d", len(listBBody["applications"]))
	}

	// User A views details, updates, and deletes endpoint and application
	if rec := doReq(http.MethodGet, "/api/applications/"+appID, tokenA, ""); rec.Code != http.StatusOK {
		t.Fatalf("User A get app details = %d", rec.Code)
	}
	if rec := doReq(http.MethodPut, "/api/applications/"+appID, tokenA, `{"application_name":"Billing v2","description":"Updated"}`); rec.Code != http.StatusOK {
		t.Fatalf("User A update app = %d", rec.Code)
	}
	if rec := doReq(http.MethodPut, "/api/endpoints/"+endpointID, tokenA, `{"endpoint_url":"https://api.example.com/v2/invoices","http_method":"PATCH","auth_type":"api_key"}`); rec.Code != http.StatusOK {
		t.Fatalf("User A update endpoint = %d", rec.Code)
	}
	if rec := doReq(http.MethodDelete, "/api/endpoints/"+endpointID, tokenA, ""); rec.Code != http.StatusOK {
		t.Fatalf("User A delete endpoint = %d", rec.Code)
	}
	if rec := doReq(http.MethodDelete, "/api/applications/"+appID, tokenA, ""); rec.Code != http.StatusOK {
		t.Fatalf("User A delete app = %d", rec.Code)
	}
}

type inMemoryTestConfigRepo struct {
	mu    sync.RWMutex
	items map[string]models.TestConfiguration
}

func newInMemoryTestConfigRepo() *inMemoryTestConfigRepo {
	return &inMemoryTestConfigRepo{items: make(map[string]models.TestConfiguration)}
}

func (m *inMemoryTestConfigRepo) Create(_ context.Context, cfg models.TestConfiguration) (models.TestConfiguration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	cfg.CreatedAt = now
	cfg.UpdatedAt = now
	m.items[cfg.ID] = cfg
	return cfg, nil
}

func (m *inMemoryTestConfigRepo) ListByUser(_ context.Context, userID string) ([]models.TestConfiguration, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]models.TestConfiguration, 0)
	for _, item := range m.items {
		if item.UserID == userID {
			res = append(res, item)
		}
	}
	return res, nil
}

func (m *inMemoryTestConfigRepo) GetByID(_ context.Context, id string) (models.TestConfiguration, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	item, ok := m.items[id]
	if !ok {
		return models.TestConfiguration{}, repository.ErrTestConfigNotFound
	}
	return item, nil
}

func (m *inMemoryTestConfigRepo) Update(_ context.Context, cfg models.TestConfiguration) (models.TestConfiguration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.items[cfg.ID]
	if !ok || existing.UserID != cfg.UserID {
		return models.TestConfiguration{}, repository.ErrTestConfigNotFound
	}
	cfg.CreatedAt = existing.CreatedAt
	cfg.UpdatedAt = time.Now().UTC()
	m.items[cfg.ID] = cfg
	return cfg, nil
}

func (m *inMemoryTestConfigRepo) Delete(_ context.Context, id, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.items[id]
	if !ok || existing.UserID != userID {
		return repository.ErrTestConfigNotFound
	}
	delete(m.items, id)
	return nil
}

func TestRouterTestConfigurationsAndPreview(t *testing.T) {
	var logBuf bytes.Buffer
	logger := log.New(&logBuf, "", 0)

	healthSvc := service.NewHealthServiceWithDeps("pertaas-backend", stubDBPinger{}, nil)
	authSvc, err := service.NewAuthService(newInMemoryUserRepo(), config.AuthConfig{
		JWTSecret:  "0123456789abcdef0123456789abcdef",
		JWTExpiry:  time.Hour,
		JWTIssuer:  "pertaas-test",
		BcryptCost: bcrypt.MinCost,
	})
	if err != nil {
		t.Fatalf("NewAuthService() unexpected error: %v", err)
	}

	validator := security.NewURLValidatorWithResolver(&stubIPResolver{
		ips: map[string][]net.IPAddr{
			"test.k6.io": {{IP: net.ParseIP("93.184.216.34")}},
		},
	}, time.Second)
	cipher, err := security.NewSecretCipher("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewSecretCipher() error: %v", err)
	}
	tcSvc := service.NewTestConfigService(newInMemoryTestConfigRepo(), validator, cipher, config.TestLimitsConfig{
		MaxVirtualUsers:          50,
		MaxTestDurationSeconds:   120,
		MaxRequestTimeoutSeconds: 30,
		MaxRequestSizeBytes:      4096,
	})

	router := NewRouterWithDeps(RouterDeps{
		Health:        handlers.NewHealthHandler(healthSvc),
		Ready:         handlers.NewReadyHandler(healthSvc),
		Auth:          handlers.NewAuthHandler(authSvc),
		TestConfigs:   handlers.NewTestConfigHandler(tcSvc),
		Authenticator: authSvc,
	}, config.Config{
		ServiceName:        "pertaas-backend",
		CORSAllowedOrigins: []string{"http://localhost:5173"},
	}, logger)

	regUser := func(email string) string {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(
			http.MethodPost,
			"/api/auth/register",
			bytes.NewBufferString(`{"name":"Tester","email":"`+email+`","password":"Password123!"}`),
		))
		var res service.AuthResult
		_ = json.NewDecoder(rec.Body).Decode(&res)
		return res.Token
	}

	tokenA := regUser("tca@example.com")
	tokenB := regUser("tcb@example.com")

	doReq := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Unauthenticated preview rejected
	if rec := doReq(http.MethodPost, "/api/test-configs/preview", "", `{"url":"https://test.k6.io","method":"GET","virtual_users":10,"duration_seconds":30,"timeout_seconds":10}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated preview = %d, want 401", rec.Code)
	}

	// Preview valid example config
	prevRec := doReq(http.MethodPost, "/api/test-configs/preview", tokenA, `{"url":"https://test.k6.io","method":"GET","virtual_users":10,"duration_seconds":30,"timeout_seconds":10}`)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("preview = %d: %s", prevRec.Code, prevRec.Body.String())
	}

	// Platform limit enforced
	if rec := doReq(http.MethodPost, "/api/test-configs", tokenA, `{"url":"https://test.k6.io","method":"GET","virtual_users":100,"duration_seconds":30,"timeout_seconds":10}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("exceeding max VUs = %d, want 400", rec.Code)
	}

	// Create config with auth secret and confirm secret is never returned
	createRec := doReq(http.MethodPost, "/api/test-configs", tokenA, `{"url":"https://test.k6.io/post","method":"POST","virtual_users":10,"duration_seconds":30,"timeout_seconds":10,"auth":{"type":"bearer","token":"secret-k6-token"},"body":"{\"ok\":true}"}`)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create test config = %d: %s", createRec.Code, createRec.Body.String())
	}
	if strings.Contains(createRec.Body.String(), "secret-k6-token") {
		t.Fatalf("create response leaked secret token: %s", createRec.Body.String())
	}
	var createBody map[string]models.TestConfiguration
	_ = json.NewDecoder(createRec.Body).Decode(&createBody)
	cfgID := createBody["test_configuration"].ID

	// User B cannot view, preview, update, or delete User A's test config
	if rec := doReq(http.MethodGet, "/api/test-configs/"+cfgID, tokenB, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("User B get = %d, want 403", rec.Code)
	}
	if rec := doReq(http.MethodGet, "/api/test-configs/"+cfgID+"/preview", tokenB, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("User B get preview = %d, want 403", rec.Code)
	}
	if rec := doReq(http.MethodDelete, "/api/test-configs/"+cfgID, tokenB, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("User B delete = %d, want 403", rec.Code)
	}

	// User A previews saved config, updates, and deletes
	if rec := doReq(http.MethodGet, "/api/test-configs/"+cfgID+"/preview", tokenA, ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "secret-k6-token") {
		t.Fatalf("User A get preview failed or leaked secret: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPut, "/api/test-configs/"+cfgID, tokenA, `{"url":"https://test.k6.io","method":"GET","virtual_users":5,"duration_seconds":15,"timeout_seconds":5}`); rec.Code != http.StatusOK {
		t.Fatalf("User A update = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodDelete, "/api/test-configs/"+cfgID, tokenA, ""); rec.Code != http.StatusOK {
		t.Fatalf("User A delete = %d", rec.Code)
	}
}

type inMemoryTestJobRepo struct {
	mu   sync.Mutex
	jobs map[string]models.TestJob
}

func newInMemoryTestJobRepo() *inMemoryTestJobRepo {
	return &inMemoryTestJobRepo{jobs: make(map[string]models.TestJob)}
}

func (m *inMemoryTestJobRepo) Enqueue(_ context.Context, job models.TestJob, maxActivePerUser int) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if maxActivePerUser > 0 {
		active := 0
		for _, existing := range m.jobs {
			if existing.UserID == job.UserID && (existing.Status == models.JobStatusQueued || existing.Status == models.JobStatusRunning) {
				active++
			}
		}
		if active >= maxActivePerUser {
			return models.TestJob{}, repository.ErrConcurrencyLimitExceeded
		}
	}
	job.Status = models.JobStatusQueued
	job.CreatedAt = time.Now().UTC()
	m.jobs[job.ID] = job
	return job, nil
}

func (m *inMemoryTestJobRepo) ListByUser(_ context.Context, userID string) ([]models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	res := make([]models.TestJob, 0)
	for _, j := range m.jobs {
		if j.UserID == userID {
			res = append(res, j)
		}
	}
	return res, nil
}

func (m *inMemoryTestJobRepo) GetByID(_ context.Context, id string) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	return j, nil
}

func (m *inMemoryTestJobRepo) ClaimNextJob(_ context.Context, _, _ int) (models.TestJob, error) {
	return models.TestJob{}, repository.ErrNoQueuedJobs
}

func (m *inMemoryTestJobRepo) CancelByOwner(_ context.Context, jobID, userID string) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[jobID]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	if j.UserID != userID {
		return models.TestJob{}, repository.ErrJobForbidden
	}
	if !models.CanTransition(j.Status, models.JobStatusCancelled) {
		return models.TestJob{}, repository.ErrInvalidJobTransition
	}
	now := time.Now().UTC()
	j.Status = models.JobStatusCancelled
	j.CompletedAt = &now
	m.jobs[jobID] = j
	return j, nil
}

func (m *inMemoryTestJobRepo) TransitionStatus(_ context.Context, jobID string, from, to models.JobStatus, errMsg string) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[jobID]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	if j.Status != from || !models.CanTransition(from, to) {
		return models.TestJob{}, repository.ErrInvalidJobTransition
	}
	now := time.Now().UTC()
	j.Status = to
	j.ErrorMessage = errMsg
	if to.IsTerminal() {
		j.CompletedAt = &now
	}
	m.jobs[jobID] = j
	return j, nil
}

func (m *inMemoryTestJobRepo) SaveExecutionResult(
	_ context.Context,
	jobID string,
	to models.JobStatus,
	stdout, stderr string,
	exitCode *int,
	errorMessage string,
) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[jobID]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	j.Stdout = stdout
	j.Stderr = stderr
	j.ExitCode = exitCode
	if j.Status != models.JobStatusCancelled {
		j.Status = to
		if errorMessage != "" {
			j.ErrorMessage = errorMessage
		}
	}
	if j.CompletedAt == nil {
		now := time.Now().UTC()
		j.CompletedAt = &now
	}
	m.jobs[jobID] = j
	return j, nil
}

func TestRouterTestJobsLifecycleAndOwnership(t *testing.T) {
	var logBuf bytes.Buffer
	logger := log.New(&logBuf, "", 0)

	healthSvc := service.NewHealthServiceWithDeps("pertaas-backend", stubDBPinger{}, nil)
	authSvc, err := service.NewAuthService(newInMemoryUserRepo(), config.AuthConfig{
		JWTSecret:  "0123456789abcdef0123456789abcdef",
		JWTExpiry:  time.Hour,
		JWTIssuer:  "pertaas-test",
		BcryptCost: bcrypt.MinCost,
	})
	if err != nil {
		t.Fatalf("NewAuthService() error: %v", err)
	}

	validator := security.NewURLValidatorWithResolver(&stubIPResolver{
		ips: map[string][]net.IPAddr{
			"test.k6.io": {{IP: net.ParseIP("93.184.216.34")}},
		},
	}, time.Second)
	cipher, _ := security.NewSecretCipher("0123456789abcdef0123456789abcdef")
	limits := config.TestLimitsConfig{
		MaxVirtualUsers:          50,
		MaxTestDurationSeconds:   120,
		MaxRequestTimeoutSeconds: 30,
		MaxRequestSizeBytes:      4096,
		MaxActiveJobsPerUser:     1,
		MaxConcurrentJobsGlobal:  5,
		MaxConcurrentJobsPerUser: 2,
	}

	tcSvc := service.NewTestConfigService(newInMemoryTestConfigRepo(), validator, cipher, limits)
	jobSvc := service.NewTestJobService(newInMemoryTestJobRepo(), newInMemoryAppRepo(), tcSvc, limits)

	router := NewRouterWithDeps(RouterDeps{
		Health:        handlers.NewHealthHandler(healthSvc),
		Ready:         handlers.NewReadyHandler(healthSvc),
		Auth:          handlers.NewAuthHandler(authSvc),
		TestJobs:      handlers.NewTestJobHandler(jobSvc),
		Authenticator: authSvc,
	}, config.Config{
		ServiceName:        "pertaas-backend",
		CORSAllowedOrigins: []string{"http://localhost:5173"},
	}, logger)

	regUser := func(email string) string {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(
			http.MethodPost,
			"/api/auth/register",
			bytes.NewBufferString(`{"name":"Tester","email":"`+email+`","password":"Password123!"}`),
		))
		var res service.AuthResult
		_ = json.NewDecoder(rec.Body).Decode(&res)
		return res.Token
	}

	tokenA := regUser("joba@example.com")
	tokenB := regUser("jobb@example.com")

	doReq := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Unauthenticated rejected
	if rec := doReq(http.MethodPost, "/api/tests", "", `{"url":"https://test.k6.io","method":"GET","virtual_users":10,"duration_seconds":30,"timeout_seconds":10}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated POST /api/tests = %d, want 401", rec.Code)
	}

	// Submit job as User A -> 201 QUEUED
	subRec := doReq(http.MethodPost, "/api/tests", tokenA, `{"url":"https://test.k6.io","method":"GET","virtual_users":10,"duration_seconds":30,"timeout_seconds":10}`)
	if subRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/tests = %d: %s", subRec.Code, subRec.Body.String())
	}
	var subBody map[string]models.TestJob
	_ = json.NewDecoder(subRec.Body).Decode(&subBody)
	jobID := subBody["job"].ID
	if subBody["job"].Status != models.JobStatusQueued {
		t.Fatalf("initial status = %q, want QUEUED", subBody["job"].Status)
	}

	// 2nd active job exceeds MaxActiveJobsPerUser=1 -> 429
	if rec := doReq(http.MethodPost, "/api/tests", tokenA, `{"url":"https://test.k6.io","method":"GET","virtual_users":5,"duration_seconds":10,"timeout_seconds":5}`); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("2nd active job = %d, want 429", rec.Code)
	}

	// User B cannot get or stop User A's job
	if rec := doReq(http.MethodGet, "/api/tests/"+jobID, tokenB, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("User B get job = %d, want 403", rec.Code)
	}
	if rec := doReq(http.MethodPost, "/api/tests/"+jobID+"/stop", tokenB, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("User B stop job = %d, want 403", rec.Code)
	}

	// User A lists and stops job -> CANCELLED
	if rec := doReq(http.MethodGet, "/api/tests", tokenA, ""); rec.Code != http.StatusOK {
		t.Fatalf("User A list jobs = %d", rec.Code)
	}
	stopRec := doReq(http.MethodPost, "/api/tests/"+jobID+"/stop", tokenA, "")
	if stopRec.Code != http.StatusOK {
		t.Fatalf("User A stop job = %d: %s", stopRec.Code, stopRec.Body.String())
	}
	var stopBody map[string]models.TestJob
	_ = json.NewDecoder(stopRec.Body).Decode(&stopBody)
	if stopBody["job"].Status != models.JobStatusCancelled || stopBody["job"].CompletedAt == nil {
		t.Fatalf("unexpected stopped job: %+v", stopBody["job"])
	}

	// Re-stopping cancelled job -> 409 Conflict
	if rec := doReq(http.MethodPost, "/api/tests/"+jobID+"/stop", tokenA, ""); rec.Code != http.StatusConflict {
		t.Fatalf("re-stop cancelled job = %d, want 409", rec.Code)
	}
}

type inMemoryTestResultRepo struct {
	byJob map[string]models.TestResult
}

func newInMemoryTestResultRepo() *inMemoryTestResultRepo {
	return &inMemoryTestResultRepo{byJob: make(map[string]models.TestResult)}
}

func (m *inMemoryTestResultRepo) CreateIfAbsent(_ context.Context, res models.TestResult) (models.TestResult, bool, error) {
	if existing, exists := m.byJob[res.JobID]; exists {
		return existing, false, nil
	}
	res.CreatedAt = time.Now().UTC()
	m.byJob[res.JobID] = res
	return res, true, nil
}

func (m *inMemoryTestResultRepo) GetByJobID(_ context.Context, jobID string) (models.TestResult, error) {
	res, ok := m.byJob[jobID]
	if !ok {
		return models.TestResult{}, repository.ErrTestResultNotFound
	}
	return res, nil
}

func (m *inMemoryTestResultRepo) GetDashboardSummary(_ context.Context, _ string) (repository.DashboardSummary, error) {
	return repository.DashboardSummary{RecentTests: []models.TestJob{}}, nil
}

func TestRouterTestResultsEndpoint(t *testing.T) {
	var logBuf bytes.Buffer
	logger := log.New(&logBuf, "", 0)

	healthSvc := service.NewHealthServiceWithDeps("pertaas-backend", stubDBPinger{}, nil)
	authSvc, _ := service.NewAuthService(newInMemoryUserRepo(), config.AuthConfig{
		JWTSecret:  "0123456789abcdef0123456789abcdef",
		JWTExpiry:  time.Hour,
		JWTIssuer:  "pertaas-test",
		BcryptCost: bcrypt.MinCost,
	})
	validator := security.NewURLValidatorWithResolver(&stubIPResolver{
		ips: map[string][]net.IPAddr{"test.k6.io": {{IP: net.ParseIP("93.184.216.34")}}},
	}, time.Second)
	limits := config.TestLimitsConfig{
		MaxVirtualUsers: 50, MaxTestDurationSeconds: 120, MaxRequestTimeoutSeconds: 30, MaxRequestSizeBytes: 4096, MaxActiveJobsPerUser: 5,
	}
	tcSvc := service.NewTestConfigService(newInMemoryTestConfigRepo(), validator, nil, limits)
	jobRepo := newInMemoryTestJobRepo()
	resRepo := newInMemoryTestResultRepo()
	jobSvc := service.NewTestJobService(jobRepo, newInMemoryAppRepo(), tcSvc, limits)
	resSvc := service.NewTestResultService(jobRepo, resRepo)

	router := NewRouterWithDeps(RouterDeps{
		Health:        handlers.NewHealthHandler(healthSvc),
		Ready:         handlers.NewReadyHandler(healthSvc),
		Auth:          handlers.NewAuthHandler(authSvc),
		TestJobs:      handlers.NewTestJobHandler(jobSvc),
		TestResults:   handlers.NewTestResultHandler(resSvc),
		Authenticator: authSvc,
	}, config.Config{ServiceName: "pertaas-backend", CORSAllowedOrigins: []string{"http://localhost:5173"}}, logger)

	reg := func(email string) string {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/auth/register", bytes.NewBufferString(`{"name":"Tester","email":"`+email+`","password":"Password123!"}`)))
		if rec.Code != http.StatusCreated {
			t.Fatalf("register %s = %d: %s", email, rec.Code, rec.Body.String())
		}
		var res service.AuthResult
		_ = json.NewDecoder(rec.Body).Decode(&res)
		return res.Token
	}
	tokenA := reg("resa@example.com")
	tokenB := reg("resb@example.com")

	subReq := httptest.NewRequest(http.MethodPost, "/api/tests", bytes.NewBufferString(`{"url":"https://test.k6.io","method":"GET","virtual_users":5,"duration_seconds":10,"timeout_seconds":5}`))
	subReq.Header.Set("Authorization", "Bearer "+tokenA)
	subRec := httptest.NewRecorder()
	router.ServeHTTP(subRec, subReq)
	if subRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/tests = %d: %s", subRec.Code, subRec.Body.String())
	}
	var subBody map[string]models.TestJob
	_ = json.NewDecoder(subRec.Body).Decode(&subBody)
	jobID := subBody["job"].ID

	// No results yet -> 404
	r1 := httptest.NewRequest(http.MethodGet, "/api/tests/"+jobID+"/results", nil)
	r1.Header.Set("Authorization", "Bearer "+tokenA)
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, r1)
	if rec1.Code != http.StatusNotFound {
		t.Fatalf("GET results before completion = %d, want 404", rec1.Code)
	}

	// Complete job & store result
	_, _ = jobRepo.TransitionStatus(context.Background(), jobID, models.JobStatusQueued, models.JobStatusRunning, "")
	_, _ = jobRepo.TransitionStatus(context.Background(), jobID, models.JobStatusRunning, models.JobStatusCompleted, "")
	_, _, _ = resRepo.CreateIfAbsent(context.Background(), models.TestResult{
		ID:                 "res-1",
		JobID:              jobID,
		TotalRequests:      42,
		SuccessfulRequests: 42,
		P95Latency:         12.3,
		ThresholdsPassed:   true,
		TestStartedAt:      time.Now().UTC(),
		TestEndedAt:        time.Now().UTC(),
	})

	// Non-owner -> 403
	rB := httptest.NewRequest(http.MethodGet, "/api/tests/"+jobID+"/results", nil)
	rB.Header.Set("Authorization", "Bearer "+tokenB)
	recB := httptest.NewRecorder()
	router.ServeHTTP(recB, rB)
	if recB.Code != http.StatusForbidden {
		t.Fatalf("User B GET results = %d, want 403", recB.Code)
	}

	// Owner -> 200
	rA := httptest.NewRequest(http.MethodGet, "/api/tests/"+jobID+"/results", nil)
	rA.Header.Set("Authorization", "Bearer "+tokenA)
	recA := httptest.NewRecorder()
	router.ServeHTTP(recA, rA)
	if recA.Code != http.StatusOK {
		t.Fatalf("User A GET results = %d: %s", recA.Code, recA.Body.String())
	}
	var resp service.TestResultResponse
	_ = json.NewDecoder(recA.Body).Decode(&resp)
	if !resp.ExecutionSucceeded || !resp.ThresholdsPassed || resp.Results.TotalRequests != 42 {
		t.Fatalf("unexpected results payload: %+v", resp)
	}

	// Dashboard summary endpoint returns 200 for authenticated user
	sumReq := httptest.NewRequest(http.MethodGet, "/api/dashboard/summary", nil)
	sumReq.Header.Set("Authorization", "Bearer "+tokenA)
	sumRec := httptest.NewRecorder()
	router.ServeHTTP(sumRec, sumReq)
	if sumRec.Code != http.StatusOK {
		t.Fatalf("GET /api/dashboard/summary = %d: %s", sumRec.Code, sumRec.Body.String())
	}
}
