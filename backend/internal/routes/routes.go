package routes

import (
	"log"
	"net/http"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/handlers"
	"github.com/kkxrthik/perfor_sas/backend/internal/metrics"
	"github.com/kkxrthik/perfor_sas/backend/internal/middleware"
)

// RouterDeps bundles optional route handlers, metrics instrumentation, and auth middleware dependencies.
type RouterDeps struct {
	Health           *handlers.HealthHandler
	Ready            *handlers.ReadyHandler
	Metrics          http.Handler
	MetricsCollector *metrics.Collector
	Auth             *handlers.AuthHandler
	APITokens        *handlers.APITokenHandler
	Applications     *handlers.ApplicationHandler
	TestConfigs      *handlers.TestConfigHandler
	TestJobs         *handlers.TestJobHandler
	TestResults      *handlers.TestResultHandler
	TestSchedules    *handlers.TestScheduleHandler
	TestTemplates    *handlers.TestTemplateHandler
	Authenticator    middleware.TokenAuthenticator
}

// NewRouter registers health routes and wraps them with core middleware.
func NewRouter(
	healthHandler *handlers.HealthHandler,
	readyHandler *handlers.ReadyHandler,
	cfg config.Config,
	logger *log.Logger,
) http.Handler {
	return NewRouterWithDeps(RouterDeps{
		Health: healthHandler,
		Ready:  readyHandler,
	}, cfg, logger)
}

// NewRouterWithAuth registers health and authentication routes with middleware.
func NewRouterWithAuth(
	healthHandler *handlers.HealthHandler,
	readyHandler *handlers.ReadyHandler,
	authHandler *handlers.AuthHandler,
	authenticator middleware.TokenAuthenticator,
	cfg config.Config,
	logger *log.Logger,
) http.Handler {
	return NewRouterWithDeps(RouterDeps{
		Health:        healthHandler,
		Ready:         readyHandler,
		Auth:          authHandler,
		Authenticator: authenticator,
	}, cfg, logger)
}

// NewRouterWithDeps registers all configured HTTP routes and wraps them with core middleware.
func NewRouterWithDeps(deps RouterDeps, cfg config.Config, logger *log.Logger) http.Handler {
	mux := http.NewServeMux()
	if deps.Health != nil {
		mux.Handle("GET /health", deps.Health)
	}
	if deps.Ready != nil {
		mux.Handle("GET /health/ready", deps.Ready)
	}
	if deps.Metrics != nil {
		mux.Handle("GET /metrics", deps.Metrics)
	} else if deps.MetricsCollector != nil {
		mux.Handle("GET /metrics", deps.MetricsCollector.Handler())
	}

	requireAuth := middleware.RequireAuth(deps.Authenticator)
	runScope := middleware.RequireScope("tests:run")
	readScope := middleware.RequireScope("tests:read")
	userSession := middleware.RequireUserSession()

	if deps.Auth != nil {
		mux.HandleFunc("POST /api/auth/register", deps.Auth.Register)
		mux.HandleFunc("POST /api/auth/login", deps.Auth.Login)
		mux.Handle("POST /api/auth/logout", requireAuth(http.HandlerFunc(deps.Auth.Logout)))
		mux.Handle("GET /api/auth/me", requireAuth(http.HandlerFunc(deps.Auth.Me)))
	}
	if deps.APITokens != nil {
		mux.Handle("POST /api/auth/tokens", requireAuth(userSession(http.HandlerFunc(deps.APITokens.Create))))
		mux.Handle("GET /api/auth/tokens", requireAuth(userSession(http.HandlerFunc(deps.APITokens.List))))
		mux.Handle("DELETE /api/auth/tokens/{id}", requireAuth(userSession(http.HandlerFunc(deps.APITokens.Revoke))))
	}

	if deps.Applications != nil {
		mux.Handle("POST /api/applications", requireAuth(http.HandlerFunc(deps.Applications.CreateApplication)))
		mux.Handle("GET /api/applications", requireAuth(http.HandlerFunc(deps.Applications.ListApplications)))
		mux.Handle("GET /api/applications/{id}", requireAuth(http.HandlerFunc(deps.Applications.GetApplication)))
		mux.Handle("PUT /api/applications/{id}", requireAuth(http.HandlerFunc(deps.Applications.UpdateApplication)))
		mux.Handle("DELETE /api/applications/{id}", requireAuth(http.HandlerFunc(deps.Applications.DeleteApplication)))

		mux.Handle("POST /api/applications/{id}/endpoints", requireAuth(http.HandlerFunc(deps.Applications.RegisterEndpoint)))
		mux.Handle("GET /api/applications/{id}/endpoints", requireAuth(http.HandlerFunc(deps.Applications.ListEndpoints)))
		mux.Handle("PUT /api/endpoints/{id}", requireAuth(http.HandlerFunc(deps.Applications.UpdateEndpoint)))
		mux.Handle("DELETE /api/endpoints/{id}", requireAuth(http.HandlerFunc(deps.Applications.DeleteEndpoint)))
	}

	if deps.TestConfigs != nil {
		mux.Handle("POST /api/test-configs/preview", requireAuth(http.HandlerFunc(deps.TestConfigs.Preview)))
		mux.Handle("POST /api/test-configs", requireAuth(http.HandlerFunc(deps.TestConfigs.Create)))
		mux.Handle("GET /api/test-configs", requireAuth(http.HandlerFunc(deps.TestConfigs.List)))
		mux.Handle("GET /api/test-configs/{id}", requireAuth(http.HandlerFunc(deps.TestConfigs.Get)))
		mux.Handle("GET /api/test-configs/{id}/preview", requireAuth(http.HandlerFunc(deps.TestConfigs.GetPreview)))
		mux.Handle("PUT /api/test-configs/{id}", requireAuth(http.HandlerFunc(deps.TestConfigs.Update)))
		mux.Handle("DELETE /api/test-configs/{id}", requireAuth(http.HandlerFunc(deps.TestConfigs.Delete)))
	}

	if deps.TestJobs != nil {
		mux.Handle("POST /api/tests", requireAuth(runScope(http.HandlerFunc(deps.TestJobs.Submit))))
		mux.Handle("GET /api/tests", requireAuth(readScope(http.HandlerFunc(deps.TestJobs.List))))
		mux.Handle("GET /api/tests/{id}", requireAuth(readScope(http.HandlerFunc(deps.TestJobs.Get))))
		mux.Handle("GET /api/tests/{id}/workers", requireAuth(readScope(http.HandlerFunc(deps.TestJobs.Workers))))
		mux.Handle("POST /api/tests/{id}/stop", requireAuth(runScope(http.HandlerFunc(deps.TestJobs.Stop))))
	}

	if deps.TestResults != nil {
		mux.Handle("GET /api/tests/compare", requireAuth(readScope(http.HandlerFunc(deps.TestResults.Compare))))
		mux.Handle("GET /api/tests/{id}/results", requireAuth(readScope(http.HandlerFunc(deps.TestResults.GetByJob))))
		mux.Handle("GET /api/dashboard/summary", requireAuth(readScope(http.HandlerFunc(deps.TestResults.DashboardSummary))))
	}
	if deps.TestSchedules != nil {
		mux.Handle("POST /api/schedules", requireAuth(runScope(http.HandlerFunc(deps.TestSchedules.Create))))
		mux.Handle("GET /api/schedules", requireAuth(readScope(http.HandlerFunc(deps.TestSchedules.List))))
		mux.Handle("GET /api/schedules/{id}", requireAuth(readScope(http.HandlerFunc(deps.TestSchedules.Get))))
		mux.Handle("PUT /api/schedules/{id}", requireAuth(runScope(http.HandlerFunc(deps.TestSchedules.Update))))
		mux.Handle("DELETE /api/schedules/{id}", requireAuth(runScope(http.HandlerFunc(deps.TestSchedules.Delete))))
		mux.Handle("POST /api/schedules/{id}/pause", requireAuth(runScope(http.HandlerFunc(deps.TestSchedules.Pause))))
		mux.Handle("POST /api/schedules/{id}/resume", requireAuth(runScope(http.HandlerFunc(deps.TestSchedules.Resume))))
		mux.Handle("GET /api/schedules/{id}/history", requireAuth(readScope(http.HandlerFunc(deps.TestSchedules.History))))
	}
	if deps.TestTemplates != nil {
		mux.Handle("GET /api/templates", requireAuth(readScope(http.HandlerFunc(deps.TestTemplates.List))))
		mux.Handle("GET /api/templates/{id}", requireAuth(readScope(http.HandlerFunc(deps.TestTemplates.Get))))
		mux.Handle("POST /api/templates", requireAuth(runScope(http.HandlerFunc(deps.TestTemplates.Create))))
		mux.Handle("PUT /api/templates/{id}", requireAuth(runScope(http.HandlerFunc(deps.TestTemplates.Update))))
		mux.Handle("DELETE /api/templates/{id}", requireAuth(runScope(http.HandlerFunc(deps.TestTemplates.Delete))))
		mux.Handle("POST /api/templates/{id}/use", requireAuth(runScope(http.HandlerFunc(deps.TestTemplates.Use))))
	}

	return middleware.Chain(
		mux,
		middleware.RequestLogger(logger),
		middleware.Metrics(deps.MetricsCollector),
		middleware.CORS(cfg.CORSAllowedOrigins),
		middleware.Recover(logger),
	)
}
