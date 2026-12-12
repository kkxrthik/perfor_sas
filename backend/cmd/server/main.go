package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/database"
	"github.com/kkxrthik/perfor_sas/backend/internal/handlers"
	"github.com/kkxrthik/perfor_sas/backend/internal/k6runner"
	"github.com/kkxrthik/perfor_sas/backend/internal/metrics"
	"github.com/kkxrthik/perfor_sas/backend/internal/middleware"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/routes"
	"github.com/kkxrthik/perfor_sas/backend/internal/security"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
	"github.com/kkxrthik/perfor_sas/backend/internal/worker"
)

func main() {
	logger := log.New(os.Stdout, "", log.LstdFlags|log.LUTC)

	if err := config.LoadDotEnv(); err != nil {
		logger.Fatalf("failed to load .env file: %v", err)
	}

	cfg, err := config.Load()
	if err != nil {
		logger.Fatalf("failed to load configuration: %v", err)
	}

	var dbPinger service.DBPinger
	var userRepo repository.UserRepository
	var appRepo repository.ApplicationRepository
	var testConfigRepo repository.TestConfigRepository
	var testJobRepo repository.TestJobRepository
	var testResultRepo repository.TestResultRepository
	var apiTokenRepo repository.APITokenRepository
	var testScheduleRepo repository.TestScheduleRepository
	var testTemplateRepo repository.TestTemplateRepository
	db, err := database.OpenPool(cfg.DB)
	if err != nil {
		logger.Printf("warning: PostgreSQL pool not initialized (%v); /health/ready will report unavailable", err)
	} else {
		defer func() {
			if closeErr := db.Close(); closeErr != nil {
				logger.Printf("warning: error closing PostgreSQL pool: %v", closeErr)
			}
		}()
		dbPinger = db
		userRepo = repository.NewPostgresUserRepository(db.SQL())
		appRepo = repository.NewPostgresApplicationRepository(db.SQL())
		testConfigRepo = repository.NewPostgresTestConfigRepository(db.SQL())
		testJobRepo = repository.NewPostgresTestJobRepository(db.SQL())
		testResultRepo = repository.NewPostgresTestResultRepository(db.SQL())
		apiTokenRepo = repository.NewPostgresAPITokenRepository(db.SQL())
		testScheduleRepo = repository.NewPostgresTestScheduleRepository(db.SQL())
		testTemplateRepo = repository.NewPostgresTestTemplateRepository(db.SQL())

		if pingErr := db.Ping(context.Background()); pingErr != nil {
			logger.Printf("warning: initial PostgreSQL ping failed (%v); /health/ready will retry on requests", pingErr)
		} else {
			logger.Printf("connected to PostgreSQL at %s", db.SafeTarget())
		}
	}

	var authHandler *handlers.AuthHandler
	var apiTokenHandler *handlers.APITokenHandler
	var authenticator middleware.TokenAuthenticator
	if authSvc, authErr := service.NewAuthService(userRepo, cfg.Auth); authErr != nil {
		logger.Printf("warning: authentication disabled (%v)", authErr)
	} else {
		authHandler = handlers.NewAuthHandler(authSvc)
		apiTokenHandler = handlers.NewAPITokenHandler(service.NewAPITokenService(apiTokenRepo, userRepo))
		authenticator = service.APITokenAuthenticator{JWT: authSvc, Repo: apiTokenRepo, Users: userRepo}
	}

	urlValidator := security.NewURLValidator()
	appSvc := service.NewApplicationService(appRepo, urlValidator)
	appHandler := handlers.NewApplicationHandler(appSvc)

	secretCipher, cipherErr := security.NewSecretCipher(cfg.TestLimits.EncryptionKey)
	if cipherErr != nil {
		logger.Printf("warning: test configuration secret encryption not configured (%v)", cipherErr)
	}
	testConfigSvc := service.NewTestConfigService(testConfigRepo, urlValidator, secretCipher, cfg.TestLimits)
	testConfigHandler := handlers.NewTestConfigHandler(testConfigSvc)

	testJobSvc := service.NewTestJobService(testJobRepo, appRepo, testConfigSvc, cfg.TestLimits)
	testJobSvc.SetDistributedExecutionEnabled(cfg.K6.ExecutionMode == "kubernetes")
	testJobHandler := handlers.NewTestJobHandler(testJobSvc)

	testResultSvc := service.NewTestResultService(testJobRepo, testResultRepo)
	testResultHandler := handlers.NewTestResultHandler(testResultSvc)
	scheduleSvc := service.NewTestScheduleService(testScheduleRepo, testConfigSvc, testJobSvc)
	scheduleHandler := handlers.NewTestScheduleHandler(scheduleSvc)
	templateSvc := service.NewTestTemplateService(testTemplateRepo, testConfigSvc)
	templateHandler := handlers.NewTestTemplateHandler(templateSvc)

	var queueReader metrics.JobQueueCountReader
	if qr, ok := testJobRepo.(metrics.JobQueueCountReader); ok {
		queueReader = qr
	}
	metricsCollector := metrics.NewCollector(queueReader)
	scheduleSvc.SetMetrics(metricsCollector)

	var execWorker *worker.Worker
	if testJobRepo != nil && cfg.K6.WorkerEnabled {
		var runner worker.JobExecutor
		switch cfg.K6.ExecutionMode {
		case "local":
			localRunner := k6runner.NewRunner(cfg.K6)
			localRunner.SetResourceRecorder(metricsCollector)
			runner = localRunner
		case "kubernetes":
			k8sClient, k8sErr := k6runner.NewK8sClientset(cfg.K8s)
			if k8sErr != nil {
				logger.Fatalf("failed to initialize Kubernetes client: %v", k8sErr)
			}
			k8sMetaStore, _ := testJobRepo.(repository.K8sMetadataStore)
			k8sRunner := k6runner.NewK8sRunner(cfg.K8s, cfg.K6, k8sClient, k8sMetaStore)
			k8sRunner.SetDistributedMetrics(metricsCollector)
			if nsErr := k8sRunner.EnsureNamespace(context.Background()); nsErr != nil {
				logger.Printf("warning: failed to ensure Kubernetes worker namespace %q (%v)", cfg.K8s.Namespace, nsErr)
			}
			runner = k8sRunner
		default:
			dockerRunner := k6runner.NewDockerRunner(cfg.K6)
			dockerRunner.SetResourceRecorder(metricsCollector)
			runner = dockerRunner
		}
		execWorker = worker.NewWorker(testJobRepo, testConfigSvc, urlValidator, runner, cfg.TestLimits, cfg.K6.WorkerPollInterval, logger)
		if cfg.K6.ExecutionMode == "kubernetes" {
			execWorker.SetReconcileInterval(cfg.K8s.ReconcileInterval)
		}
		execWorker.SetMetricsCollector(metricsCollector, cfg.K6.ExecutionMode)
		execWorker.SetResultRepository(testResultRepo)
		testJobSvc.SetExecutionHooks(execWorker)
	}

	healthService := service.NewHealthServiceWithDeps(cfg.ServiceName, dbPinger, nil)
	router := routes.NewRouterWithDeps(routes.RouterDeps{
		Health:           handlers.NewHealthHandler(healthService),
		Ready:            handlers.NewReadyHandler(healthService),
		MetricsCollector: metricsCollector,
		Auth:             authHandler,
		APITokens:        apiTokenHandler,
		Applications:     appHandler,
		TestConfigs:      testConfigHandler,
		TestJobs:         testJobHandler,
		TestResults:      testResultHandler,
		TestSchedules:    scheduleHandler,
		TestTemplates:    templateHandler,
		Authenticator:    authenticator,
	}, cfg, logger)

	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var workerWG sync.WaitGroup
	if execWorker != nil {
		workerWG.Add(1)
		go func() {
			defer workerWG.Done()
			execWorker.Start(ctx)
		}()
	}
	if testScheduleRepo != nil {
		workerWG.Add(1)
		go func() {
			defer workerWG.Done()
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					scheduleSvc.RunDue(ctx)
				}
			}
		}()
	}

	serverErr := make(chan error, 1)
	go func() {
		logger.Printf("starting %s on :%s (env=%s)", cfg.ServiceName, cfg.Port, cfg.AppEnv)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
		close(serverErr)
	}()

	select {
	case err := <-serverErr:
		stop()
		workerWG.Wait()
		if err != nil {
			logger.Fatalf("server failed: %v", err)
		}
	case <-ctx.Done():
		logger.Printf("shutdown signal received, draining connections (timeout=%s)", cfg.ShutdownTimeout)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()

		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Fatalf("graceful shutdown failed: %v", err)
		}
		workerWG.Wait()
		logger.Printf("server stopped gracefully")
	}
}
