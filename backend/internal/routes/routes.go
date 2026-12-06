package routes

import (
	"log"
	"net/http"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/handlers"
	"github.com/kkxrthik/perfor_sas/backend/internal/middleware"
)

// NewRouter registers health routes and wraps them with core middleware.
func NewRouter(
	healthHandler *handlers.HealthHandler,
	readyHandler *handlers.ReadyHandler,
	cfg config.Config,
	logger *log.Logger,
) http.Handler {
	return NewRouterWithAuth(healthHandler, readyHandler, nil, nil, cfg, logger)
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
	mux := http.NewServeMux()
	mux.Handle("GET /health", healthHandler)
	if readyHandler != nil {
		mux.Handle("GET /health/ready", readyHandler)
	}

	if authHandler != nil {
		requireAuth := middleware.RequireAuth(authenticator)
		mux.HandleFunc("POST /api/auth/register", authHandler.Register)
		mux.HandleFunc("POST /api/auth/login", authHandler.Login)
		mux.Handle("POST /api/auth/logout", requireAuth(http.HandlerFunc(authHandler.Logout)))
		mux.Handle("GET /api/auth/me", requireAuth(http.HandlerFunc(authHandler.Me)))
	}

	return middleware.Chain(
		mux,
		middleware.RequestLogger(logger),
		middleware.CORS(cfg.CORSAllowedOrigins),
		middleware.Recover(logger),
	)
}
