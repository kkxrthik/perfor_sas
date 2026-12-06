package routes

import (
	"log"
	"net/http"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/handlers"
	"github.com/kkxrthik/perfor_sas/backend/internal/middleware"
)

// NewRouter registers HTTP routes and wraps them with core middleware.
func NewRouter(healthHandler *handlers.HealthHandler, cfg config.Config, logger *log.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /health", healthHandler)

	return middleware.Chain(
		mux,
		middleware.RequestLogger(logger),
		middleware.CORS(cfg.CORSAllowedOrigins),
		middleware.Recover(logger),
	)
}
