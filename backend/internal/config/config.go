package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds environment-driven runtime settings for the backend server.
type Config struct {
	Port               string
	AppEnv             string
	ServiceName        string
	CORSAllowedOrigins []string
	ReadHeaderTimeout  time.Duration
	ReadTimeout        time.Duration
	WriteTimeout       time.Duration
	IdleTimeout        time.Duration
	ShutdownTimeout    time.Duration
	DB                 DatabaseConfig
	Auth               AuthConfig
	TestLimits         TestLimitsConfig
	K6                 K6Config
	K8s                K8sConfig
}

// K8sConfig configures Kubernetes client connectivity and isolated k6 worker Job orchestration.
type K8sConfig struct {
	Namespace          string
	KubeconfigPath     string
	Context            string
	InCluster          string
	WorkerImage        string
	ImagePullPolicy    string
	ServiceAccountName string
	CPURequest         string
	CPULimit           string
	MemoryRequest      string
	MemoryLimit        string
	JobTTLSeconds      int32
	PollInterval       time.Duration
	ReconcileInterval  time.Duration
	APITimeout         time.Duration
}

// String summarizes non-sensitive Kubernetes worker orchestration settings.
func (k K8sConfig) String() string {
	return fmt.Sprintf(
		"K8sConfig{Namespace:%s InCluster:%s WorkerImage:%s ServiceAccount:%s CPU:%s/%s Memory:%s/%s}",
		k.Namespace, k.InCluster, k.WorkerImage, k.ServiceAccountName, k.CPURequest, k.CPULimit, k.MemoryRequest, k.MemoryLimit,
	)
}

// GoString implements fmt.GoStringer.
func (k K8sConfig) GoString() string {
	return k.String()
}

// K6Config configures local k6 execution and background worker behavior.
type K6Config struct {
	ExecutionMode        string
	BinaryPath           string
	UseWSL               string
	DockerBinary         string
	WorkerImage          string
	WorkerNetwork        string
	WorkerCPUs           string
	WorkerMemory         string
	ExecutionGracePeriod time.Duration
	WorkerEnabled        bool
	WorkerPollInterval   time.Duration
}

// TestLimitsConfig defines server-enforced ceiling limits and encryption settings for test configs.
type TestLimitsConfig struct {
	MaxVirtualUsers          int
	MaxTestDurationSeconds   int
	MaxRequestTimeoutSeconds int
	MaxRequestSizeBytes      int
	MaxActiveJobsPerUser     int
	MaxConcurrentJobsGlobal  int
	MaxConcurrentJobsPerUser int
	EncryptionKey            string
}

// String redacts the encryption key when TestLimitsConfig is formatted.
func (t TestLimitsConfig) String() string {
	return fmt.Sprintf(
		"TestLimitsConfig{MaxVirtualUsers:%d MaxTestDurationSeconds:%d MaxRequestTimeoutSeconds:%d MaxRequestSizeBytes:%d MaxActiveJobsPerUser:%d MaxConcurrentJobsGlobal:%d MaxConcurrentJobsPerUser:%d EncryptionKey:[REDACTED]}",
		t.MaxVirtualUsers, t.MaxTestDurationSeconds, t.MaxRequestTimeoutSeconds, t.MaxRequestSizeBytes,
		t.MaxActiveJobsPerUser, t.MaxConcurrentJobsGlobal, t.MaxConcurrentJobsPerUser,
	)
}

// GoString implements fmt.GoStringer to ensure %#v never leaks the encryption key.
func (t TestLimitsConfig) GoString() string {
	return t.String()
}

// AuthConfig holds JWT signing and password hashing settings.
type AuthConfig struct {
	JWTSecret  string
	JWTExpiry  time.Duration
	JWTIssuer  string
	BcryptCost int
}

// Validate checks that authentication configuration is safe to use.
func (a AuthConfig) Validate() error {
	if strings.TrimSpace(a.JWTSecret) == "" {
		return errors.New("JWT_SECRET must be set")
	}
	if len(a.JWTSecret) < 32 {
		return errors.New("JWT_SECRET must be at least 32 characters")
	}
	if a.JWTExpiry <= 0 {
		return errors.New("JWT_EXPIRY must be positive")
	}
	return nil
}

// String redacts sensitive JWT signing material.
func (a AuthConfig) String() string {
	return fmt.Sprintf(
		"AuthConfig{JWTSecret:[REDACTED] JWTExpiry:%s JWTIssuer:%s BcryptCost:%d}",
		a.JWTExpiry, a.JWTIssuer, a.BcryptCost,
	)
}

// GoString implements fmt.GoStringer to ensure %#v never leaks secrets.
func (a AuthConfig) GoString() string {
	return a.String()
}

// DatabaseConfig holds PostgreSQL connection and pool settings.
type DatabaseConfig struct {
	Host            string
	Port            string
	Name            string
	User            string
	Password        string
	SSLMode         string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
	PingTimeout     time.Duration
}

// Load reads configuration from environment variables and applies safe defaults.
func Load() (Config, error) {
	port := getEnv("PORT", "8080")
	if err := validatePort("PORT", port); err != nil {
		return Config{}, err
	}

	shutdownTimeout, err := getDurationEnv("SHUTDOWN_TIMEOUT", 10*time.Second)
	if err != nil {
		return Config{}, fmt.Errorf("invalid SHUTDOWN_TIMEOUT: %w", err)
	}

	readTimeout, err := getDurationEnv("READ_TIMEOUT", 15*time.Second)
	if err != nil {
		return Config{}, fmt.Errorf("invalid READ_TIMEOUT: %w", err)
	}

	writeTimeout, err := getDurationEnv("WRITE_TIMEOUT", 15*time.Second)
	if err != nil {
		return Config{}, fmt.Errorf("invalid WRITE_TIMEOUT: %w", err)
	}

	idleTimeout, err := getDurationEnv("IDLE_TIMEOUT", 60*time.Second)
	if err != nil {
		return Config{}, fmt.Errorf("invalid IDLE_TIMEOUT: %w", err)
	}

	dbCfg, err := loadDatabaseConfig()
	if err != nil {
		return Config{}, err
	}

	authCfg, err := loadAuthConfig()
	if err != nil {
		return Config{}, err
	}

	limitsCfg, err := loadTestLimitsConfig()
	if err != nil {
		return Config{}, err
	}

	k6Cfg, err := loadK6Config()
	if err != nil {
		return Config{}, err
	}

	k8sCfg, err := loadK8sConfig(k6Cfg.WorkerImage)
	if err != nil {
		return Config{}, err
	}

	origins := parseCSV(getEnv("CORS_ALLOWED_ORIGINS", "http://localhost:5173"))

	return Config{
		Port:               port,
		AppEnv:             getEnv("APP_ENV", "development"),
		ServiceName:        getEnv("SERVICE_NAME", "pertaas-backend"),
		CORSAllowedOrigins: origins,
		ReadHeaderTimeout:  5 * time.Second,
		ReadTimeout:        readTimeout,
		WriteTimeout:       writeTimeout,
		IdleTimeout:        idleTimeout,
		ShutdownTimeout:    shutdownTimeout,
		DB:                 dbCfg,
		Auth:               authCfg,
		TestLimits:         limitsCfg,
		K6:                 k6Cfg,
		K8s:                k8sCfg,
	}, nil
}

func loadK6Config() (K6Config, error) {
	mode := strings.ToLower(getEnv("K6_EXECUTION_MODE", "docker"))
	if mode == "k8s" {
		mode = "kubernetes"
	}
	if mode != "docker" && mode != "local" && mode != "kubernetes" {
		return K6Config{}, fmt.Errorf("invalid K6_EXECUTION_MODE %q: must be docker, kubernetes, or local", mode)
	}
	useWSL := strings.ToLower(getEnv("K6_USE_WSL", "auto"))
	switch useWSL {
	case "auto", "true", "false":
	default:
		return K6Config{}, fmt.Errorf("invalid K6_USE_WSL %q: must be auto, true, or false", useWSL)
	}

	gracePeriod, err := getDurationEnv("K6_EXECUTION_GRACE_PERIOD", 15*time.Second)
	if err != nil {
		return K6Config{}, fmt.Errorf("invalid K6_EXECUTION_GRACE_PERIOD: %w", err)
	}

	pollInterval, err := getDurationEnv("WORKER_POLL_INTERVAL", time.Second)
	if err != nil {
		return K6Config{}, fmt.Errorf("invalid WORKER_POLL_INTERVAL: %w", err)
	}

	workerEnabled := true
	if raw := strings.TrimSpace(os.Getenv("WORKER_ENABLED")); raw != "" {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return K6Config{}, fmt.Errorf("invalid WORKER_ENABLED %q: %w", raw, err)
		}
		workerEnabled = b
	}

	return K6Config{
		ExecutionMode:        mode,
		BinaryPath:           getEnv("K6_BINARY_PATH", "k6"),
		UseWSL:               useWSL,
		DockerBinary:         getEnv("DOCKER_BINARY", "docker"),
		WorkerImage:          getEnv("K6_WORKER_IMAGE", "pertaas-k6-worker:local"),
		WorkerNetwork:        getEnv("K6_WORKER_NETWORK", "bridge"),
		WorkerCPUs:           getEnv("K6_WORKER_CPUS", "1.0"),
		WorkerMemory:         getEnv("K6_WORKER_MEMORY", "512m"),
		ExecutionGracePeriod: gracePeriod,
		WorkerEnabled:        workerEnabled,
		WorkerPollInterval:   pollInterval,
	}, nil
}

func loadK8sConfig(defaultWorkerImage string) (K8sConfig, error) {
	inCluster := strings.ToLower(getEnv("K8S_IN_CLUSTER", "auto"))
	switch inCluster {
	case "auto", "true", "false":
	default:
		return K8sConfig{}, fmt.Errorf("invalid K8S_IN_CLUSTER %q: must be auto, true, or false", inCluster)
	}

	namespace := getEnv("K8S_NAMESPACE", "pertaas-workers")
	if !isValidK8sLabel(namespace) {
		return K8sConfig{}, fmt.Errorf("invalid K8S_NAMESPACE %q: must be a valid Kubernetes namespace name", namespace)
	}

	pullPolicy := getEnv("K8S_WORKER_IMAGE_PULL_POLICY", "IfNotPresent")
	switch strings.ToLower(pullPolicy) {
	case "always":
		pullPolicy = "Always"
	case "ifnotpresent":
		pullPolicy = "IfNotPresent"
	case "never":
		pullPolicy = "Never"
	default:
		return K8sConfig{}, fmt.Errorf("invalid K8S_WORKER_IMAGE_PULL_POLICY %q: must be Always, IfNotPresent, or Never", pullPolicy)
	}

	ttlSeconds, err := getIntEnv("K8S_JOB_TTL_SECONDS", 300, 0)
	if err != nil {
		return K8sConfig{}, fmt.Errorf("invalid K8S_JOB_TTL_SECONDS: %w", err)
	}

	pollInterval, err := getDurationEnv("K8S_POLL_INTERVAL", 500*time.Millisecond)
	if err != nil {
		return K8sConfig{}, fmt.Errorf("invalid K8S_POLL_INTERVAL: %w", err)
	}

	reconcileInterval, err := getDurationEnv("K8S_RECONCILE_INTERVAL", 15*time.Second)
	if err != nil {
		return K8sConfig{}, fmt.Errorf("invalid K8S_RECONCILE_INTERVAL: %w", err)
	}

	apiTimeout, err := getDurationEnv("K8S_API_TIMEOUT", 10*time.Second)
	if err != nil {
		return K8sConfig{}, fmt.Errorf("invalid K8S_API_TIMEOUT: %w", err)
	}

	workerImage := getEnv("K8S_WORKER_IMAGE", defaultWorkerImage)
	if workerImage == "" {
		workerImage = "pertaas-k6-worker:local"
	}

	return K8sConfig{
		Namespace:          namespace,
		KubeconfigPath:     strings.TrimSpace(os.Getenv("K8S_KUBECONFIG")),
		Context:            strings.TrimSpace(os.Getenv("K8S_CONTEXT")),
		InCluster:          inCluster,
		WorkerImage:        workerImage,
		ImagePullPolicy:    pullPolicy,
		ServiceAccountName: getEnv("K8S_WORKER_SERVICE_ACCOUNT", "pertaas-k6-worker"),
		CPURequest:         getEnv("K8S_WORKER_CPU_REQUEST", "250m"),
		CPULimit:           getEnv("K8S_WORKER_CPU_LIMIT", "1000m"),
		MemoryRequest:      getEnv("K8S_WORKER_MEMORY_REQUEST", "128Mi"),
		MemoryLimit:        getEnv("K8S_WORKER_MEMORY_LIMIT", "512Mi"),
		JobTTLSeconds:      int32(ttlSeconds),
		PollInterval:       pollInterval,
		ReconcileInterval:  reconcileInterval,
		APITimeout:         apiTimeout,
	}, nil
}

func isValidK8sLabel(name string) bool {
	if len(name) == 0 || len(name) > 63 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '-' {
			return false
		}
		if (i == 0 || i == len(name)-1) && !isAlphaNum {
			return false
		}
	}
	return true
}

func loadTestLimitsConfig() (TestLimitsConfig, error) {
	maxVUs, err := getIntEnv("MAX_VIRTUAL_USERS", 100, 1)
	if err != nil {
		return TestLimitsConfig{}, fmt.Errorf("invalid MAX_VIRTUAL_USERS: %w", err)
	}

	maxDuration, err := getIntEnv("MAX_TEST_DURATION_SECONDS", 300, 1)
	if err != nil {
		return TestLimitsConfig{}, fmt.Errorf("invalid MAX_TEST_DURATION_SECONDS: %w", err)
	}

	maxTimeout, err := getIntEnv("MAX_REQUEST_TIMEOUT_SECONDS", 60, 1)
	if err != nil {
		return TestLimitsConfig{}, fmt.Errorf("invalid MAX_REQUEST_TIMEOUT_SECONDS: %w", err)
	}

	maxReqSize, err := getIntEnv("MAX_REQUEST_SIZE_BYTES", 1048576, 1024)
	if err != nil {
		return TestLimitsConfig{}, fmt.Errorf("invalid MAX_REQUEST_SIZE_BYTES: %w", err)
	}

	maxActivePerUser, err := getIntEnv("MAX_ACTIVE_JOBS_PER_USER", 5, 1)
	if err != nil {
		return TestLimitsConfig{}, fmt.Errorf("invalid MAX_ACTIVE_JOBS_PER_USER: %w", err)
	}

	maxConcurrentGlobal, err := getIntEnv("MAX_CONCURRENT_JOBS", 10, 1)
	if err != nil {
		return TestLimitsConfig{}, fmt.Errorf("invalid MAX_CONCURRENT_JOBS: %w", err)
	}

	maxConcurrentPerUser, err := getIntEnv("MAX_CONCURRENT_JOBS_PER_USER", 2, 1)
	if err != nil {
		return TestLimitsConfig{}, fmt.Errorf("invalid MAX_CONCURRENT_JOBS_PER_USER: %w", err)
	}

	return TestLimitsConfig{
		MaxVirtualUsers:          maxVUs,
		MaxTestDurationSeconds:   maxDuration,
		MaxRequestTimeoutSeconds: maxTimeout,
		MaxRequestSizeBytes:      maxReqSize,
		MaxActiveJobsPerUser:     maxActivePerUser,
		MaxConcurrentJobsGlobal:  maxConcurrentGlobal,
		MaxConcurrentJobsPerUser: maxConcurrentPerUser,
		EncryptionKey:            os.Getenv("TEST_AUTH_ENCRYPTION_KEY"),
	}, nil
}

func loadAuthConfig() (AuthConfig, error) {
	expiry, err := getDurationEnv("JWT_EXPIRY", 24*time.Hour)
	if err != nil {
		return AuthConfig{}, fmt.Errorf("invalid JWT_EXPIRY: %w", err)
	}

	bcryptCost, err := getIntEnv("BCRYPT_COST", 12, 4)
	if err != nil {
		return AuthConfig{}, fmt.Errorf("invalid BCRYPT_COST: %w", err)
	}
	if bcryptCost > 31 {
		return AuthConfig{}, fmt.Errorf("invalid BCRYPT_COST: value must be <= 31, got %d", bcryptCost)
	}

	return AuthConfig{
		JWTSecret:  os.Getenv("JWT_SECRET"),
		JWTExpiry:  expiry,
		JWTIssuer:  getEnv("JWT_ISSUER", "pertaas"),
		BcryptCost: bcryptCost,
	}, nil
}

func loadDatabaseConfig() (DatabaseConfig, error) {
	dbPort := getEnv("DB_PORT", "5432")
	if err := validatePort("DB_PORT", dbPort); err != nil {
		return DatabaseConfig{}, err
	}

	sslMode := getEnv("DB_SSLMODE", "disable")
	if !isValidSSLMode(sslMode) {
		return DatabaseConfig{}, fmt.Errorf("invalid DB_SSLMODE %q", sslMode)
	}

	maxOpenConns, err := getIntEnv("DB_MAX_OPEN_CONNS", 25, 1)
	if err != nil {
		return DatabaseConfig{}, fmt.Errorf("invalid DB_MAX_OPEN_CONNS: %w", err)
	}

	maxIdleConns, err := getIntEnv("DB_MAX_IDLE_CONNS", 10, 0)
	if err != nil {
		return DatabaseConfig{}, fmt.Errorf("invalid DB_MAX_IDLE_CONNS: %w", err)
	}
	if maxIdleConns > maxOpenConns {
		maxIdleConns = maxOpenConns
	}

	connMaxLifetime, err := getDurationEnv("DB_CONN_MAX_LIFETIME", 30*time.Minute)
	if err != nil {
		return DatabaseConfig{}, fmt.Errorf("invalid DB_CONN_MAX_LIFETIME: %w", err)
	}

	connMaxIdleTime, err := getDurationEnv("DB_CONN_MAX_IDLE_TIME", 5*time.Minute)
	if err != nil {
		return DatabaseConfig{}, fmt.Errorf("invalid DB_CONN_MAX_IDLE_TIME: %w", err)
	}

	pingTimeout, err := getDurationEnv("DB_PING_TIMEOUT", 5*time.Second)
	if err != nil {
		return DatabaseConfig{}, fmt.Errorf("invalid DB_PING_TIMEOUT: %w", err)
	}

	return DatabaseConfig{
		Host:            getEnv("DB_HOST", "localhost"),
		Port:            dbPort,
		Name:            getEnv("DB_NAME", "pertaas"),
		User:            strings.TrimSpace(os.Getenv("DB_USER")),
		Password:        os.Getenv("DB_PASSWORD"),
		SSLMode:         sslMode,
		MaxOpenConns:    maxOpenConns,
		MaxIdleConns:    maxIdleConns,
		ConnMaxLifetime: connMaxLifetime,
		ConnMaxIdleTime: connMaxIdleTime,
		PingTimeout:     pingTimeout,
	}, nil
}

// ValidateCredentials verifies that all required PostgreSQL connection fields are populated.
func (d DatabaseConfig) ValidateCredentials() error {
	var missing []string
	if strings.TrimSpace(d.Host) == "" {
		missing = append(missing, "DB_HOST")
	}
	if strings.TrimSpace(d.Port) == "" {
		missing = append(missing, "DB_PORT")
	}
	if strings.TrimSpace(d.Name) == "" {
		missing = append(missing, "DB_NAME")
	}
	if strings.TrimSpace(d.User) == "" {
		missing = append(missing, "DB_USER")
	}
	if d.Password == "" {
		missing = append(missing, "DB_PASSWORD")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required database configuration: %s", strings.Join(missing, ", "))
	}
	return nil
}

// DSN constructs a PostgreSQL connection URI with properly escaped credentials.
func (d DatabaseConfig) DSN() string {
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(d.User, d.Password),
		Host:   net.JoinHostPort(d.Host, d.Port),
		Path:   d.Name,
	}
	q := u.Query()
	q.Set("sslmode", d.SSLMode)
	u.RawQuery = q.Encode()
	return u.String()
}

// SafeTarget returns a redacted target description suitable for logs.
func (d DatabaseConfig) SafeTarget() string {
	return fmt.Sprintf("%s/%s?sslmode=%s", net.JoinHostPort(d.Host, d.Port), d.Name, d.SSLMode)
}

// String redacts sensitive credentials when DatabaseConfig is formatted.
func (d DatabaseConfig) String() string {
	return fmt.Sprintf(
		"DatabaseConfig{Host:%s Port:%s Name:%s User:[REDACTED] Password:[REDACTED] SSLMode:%s MaxOpenConns:%d MaxIdleConns:%d}",
		d.Host, d.Port, d.Name, d.SSLMode, d.MaxOpenConns, d.MaxIdleConns,
	)
}

// GoString implements fmt.GoStringer to ensure %#v never leaks credentials.
func (d DatabaseConfig) GoString() string {
	return d.String()
}

func getEnv(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func getDurationEnv(key string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}

	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("duration must be positive, got %s", raw)
	}
	return d, nil
}

func getIntEnv(key string, fallback, min int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}

	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, err
	}
	if v < min {
		return 0, fmt.Errorf("value must be >= %d, got %d", min, v)
	}
	return v, nil
}

func validatePort(name, port string) error {
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return fmt.Errorf("invalid %s %q: must be an integer between 1 and 65535", name, port)
	}
	return nil
}

func isValidSSLMode(mode string) bool {
	switch mode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
		return true
	default:
		return false
	}
}

func parseCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}
