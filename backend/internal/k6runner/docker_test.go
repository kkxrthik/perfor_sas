package k6runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
)

func TestDockerRunnerDefaultsAndSecurityFlags(t *testing.T) {
	r := NewDockerRunner(config.K6Config{})
	if r.cfg.DockerBinary != "docker" {
		t.Fatalf("unexpected default DockerBinary: %q", r.cfg.DockerBinary)
	}
	if r.cfg.WorkerImage != "pertaas-k6-worker:local" {
		t.Fatalf("unexpected default WorkerImage: %q", r.cfg.WorkerImage)
	}
	if r.cfg.WorkerNetwork != "bridge" {
		t.Fatalf("unexpected default WorkerNetwork: %q", r.cfg.WorkerNetwork)
	}
	if r.cfg.WorkerCPUs != "1.0" || r.cfg.WorkerMemory != "512m" {
		t.Fatalf("unexpected default resource limits: cpus=%q memory=%q", r.cfg.WorkerCPUs, r.cfg.WorkerMemory)
	}

	args := r.buildRunArgs("pertaas-k6-test", "/tmp/work", "/tmp/out", ExecutionSpec{
		VirtualUsers:    4,
		DurationSeconds: 10,
	})
	joined := strings.Join(args, " ")

	requiredSnippets := []string{
		"--name pertaas-k6-test",
		"--network bridge",
		"--cpus 1.0",
		"--memory 512m",
		"--pids-limit 128",
		"--read-only",
		"--cap-drop ALL",
		"--security-opt no-new-privileges:true",
		"--user 12345:12345",
		"--tmpfs /tmp:rw,noexec,nosuid,size=64m",
		"--mount type=bind,src=/tmp/work,dst=/work,readonly",
		"--mount type=bind,src=/tmp/out,dst=/out",
		"--summary-export /out/summary.json",
		"/work/test.js",
	}
	for _, want := range requiredSnippets {
		if !strings.Contains(joined, want) {
			t.Errorf("docker run args missing %q in %q", want, joined)
		}
	}
	if strings.Contains(joined, "docker.sock") {
		t.Fatalf("docker run args must never mount docker.sock: %q", joined)
	}
}

func TestDockerRunnerRedactOutput(t *testing.T) {
	spec := ExecutionSpec{
		URL: "https://api.example.com/v1/login",
		Headers: map[string]string{
			"Authorization": "Bearer top-secret-token",
			"X-API-Key":     "abc123",
			"X-Retry":       "0",
			"X-Custom-Long": "long-sensitive-header-value",
		},
		Body: `{"password":"super-secret-password"}`,
	}

	raw := `request to https://api.example.com/v1/login failed header Bearer top-secret-token key abc123 long long-sensitive-header-value body {"password":"super-secret-password"} http_reqs: 100 failed: 0`
	got := redactOutput(raw, spec)

	for _, secret := range []string{"https://api.example.com/v1/login", "top-secret-token", "abc123", "long-sensitive-header-value", "super-secret-password"} {
		if strings.Contains(got, secret) {
			t.Fatalf("redactOutput leaked %q in %q", secret, got)
		}
	}
	if !strings.Contains(got, "http_reqs: 100 failed: 0") {
		t.Fatalf("redactOutput corrupted numeric metrics output: %q", got)
	}
}

func TestGenerateScriptIPAndHostnamePinning(t *testing.T) {
	hostScript, err := GenerateScript(ExecutionSpec{
		JobID:           "job-host",
		URL:             "http://controlled-target.test:8080/items",
		Method:          "GET",
		VirtualUsers:    1,
		DurationSeconds: 1,
		TimeoutSeconds:  2,
		ResolvedIPs:     []string{"172.17.0.99"},
	})
	if err != nil {
		t.Fatalf("GenerateScript(hostname) error: %v", err)
	}
	if !strings.Contains(hostScript, `hosts: {"controlled-target.test":"172.17.0.99"}`) {
		t.Fatalf("expected DNS host pinning in script, got:\n%s", hostScript)
	}
	if !strings.Contains(hostScript, "redirects: 0") {
		t.Fatalf("expected redirects: 0 in script, got:\n%s", hostScript)
	}

	ipScript, err := GenerateScript(ExecutionSpec{
		JobID:           "job-ip",
		URL:             "http://172.17.0.99:8080/items",
		Method:          "GET",
		VirtualUsers:    1,
		DurationSeconds: 1,
		TimeoutSeconds:  2,
		ResolvedIPs:     []string{"172.17.0.99"},
	})
	if err != nil {
		t.Fatalf("GenerateScript(IP) error: %v", err)
	}
	if !strings.Contains(ipScript, "hosts: {}") {
		t.Fatalf("expected empty hosts map for literal IP target, got:\n%s", ipScript)
	}
}

const dockerControlledServerSource = `package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"
)

type statsSnapshot struct {
	TotalHits  int64            ` + "`json:\"total_hits\"`" + `
	ByPath     map[string]int64 ` + "`json:\"by_path\"`" + `
	LastAuth   string           ` + "`json:\"last_auth\"`" + `
	LastAPIKey string           ` + "`json:\"last_api_key\"`" + `
	LastBody   string           ` + "`json:\"last_body\"`" + `
	LastMethod string           ` + "`json:\"last_method\"`" + `
}

func main() {
	var mu sync.Mutex
	var total int64
	byPath := make(map[string]int64)
	var lastAuth, lastAPIKey, lastBody, lastMethod string

	mux := http.NewServeMux()
	mux.HandleFunc("/__stats", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		cp := make(map[string]int64, len(byPath))
		for k, v := range byPath {
			cp[k] = v
		}
		snap := statsSnapshot{
			TotalHits:  total,
			ByPath:     cp,
			LastAuth:   lastAuth,
			LastAPIKey: lastAPIKey,
			LastBody:   lastBody,
			LastMethod: lastMethod,
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(snap)
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if delayStr := r.URL.Query().Get("delay_ms"); delayStr != "" {
			if ms, err := strconv.Atoi(delayStr); err == nil && ms > 0 {
				timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
				select {
				case <-timer.C:
				case <-r.Context().Done():
					timer.Stop()
					return
				}
			}
		}

		mu.Lock()
		total++
		byPath[r.URL.Path]++
		if a := r.Header.Get("Authorization"); a != "" {
			lastAuth = a
		}
		if k := r.Header.Get("X-API-Key"); k != "" {
			lastAPIKey = k
		}
		if len(bodyBytes) > 0 {
			lastBody = string(bodyBytes)
		}
		lastMethod = r.Method
		mu.Unlock()

		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(` + "`" + `{"error":"controlled failure"}` + "`" + `))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(` + "`" + `{"ok":true}` + "`" + `))
	})

	log.Fatal(http.ListenAndServe(":8080", mux))
}
`

type dockerControlledStats struct {
	TotalHits  int64            `json:"total_hits"`
	ByPath     map[string]int64 `json:"by_path"`
	LastAuth   string           `json:"last_auth"`
	LastAPIKey string           `json:"last_api_key"`
	LastBody   string           `json:"last_body"`
	LastMethod string           `json:"last_method"`
}

func startDockerControlledHTTPServer(t *testing.T) (containerIP string, getStats func() dockerControlledStats) {
	t.Helper()

	archOut, err := exec.Command("docker", "version", "--format", "{{.Server.Arch}}").CombinedOutput()
	if err != nil {
		t.Fatalf("docker daemon not accessible: %v (%s)", err, strings.TrimSpace(string(archOut)))
	}
	goarch := strings.TrimSpace(string(archOut))
	if goarch == "x86_64" || goarch == "" {
		goarch = "amd64"
	} else if goarch == "aarch64" {
		goarch = "arm64"
	}

	buildDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(buildDir, "go.mod"), []byte("module controlledsrv\n\ngo 1.22\n"), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(buildDir, "main.go"), []byte(dockerControlledServerSource), 0o600); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
	binDir := filepath.Join(buildDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir binDir: %v", err)
	}
	buildCmd := exec.Command("go", "build", "-o", filepath.Join(binDir, "server"), ".")
	buildCmd.Dir = buildDir
	buildCmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+goarch, "CGO_ENABLED=0")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build controlled Linux server failed: %v\n%s", err, string(out))
	}

	srvName := fmt.Sprintf("pertaas-test-http-%d", time.Now().UnixNano())
	runOut, err := exec.Command(
		"docker", "run", "-d", "--rm",
		"--name", srvName,
		"--network", "bridge",
		"-p", "127.0.0.1:0:8080",
		"--mount", "type=bind,src="+binDir+",dst=/app,readonly",
		"alpine:latest", "/app/server",
	).CombinedOutput()
	if err != nil {
		t.Fatalf("start controlled HTTP container failed: %v\n%s", err, string(runOut))
	}
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", srvName).Run()
	})

	ipOut, err := exec.Command("docker", "inspect", "-f", "{{.NetworkSettings.Networks.bridge.IPAddress}}", srvName).CombinedOutput()
	if err != nil {
		t.Fatalf("inspect controlled server IP failed: %v\n%s", err, string(ipOut))
	}
	containerIP = strings.TrimSpace(string(ipOut))
	if containerIP == "" {
		t.Fatal("controlled server container IP was empty")
	}

	portOut, err := exec.Command("docker", "port", srvName, "8080/tcp").CombinedOutput()
	if err != nil {
		t.Fatalf("query controlled server mapped port failed: %v\n%s", err, string(portOut))
	}
	hostAddr := strings.TrimSpace(strings.Split(strings.TrimSpace(string(portOut)), "\n")[0])
	statsURL := "http://" + hostAddr + "/__stats"

	client := &http.Client{Timeout: 2 * time.Second}
	var ready bool
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
		resp, reqErr := client.Get(statsURL)
		if reqErr == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		logs, _ := exec.Command("docker", "logs", srvName).CombinedOutput()
		t.Fatalf("controlled HTTP server did not become ready at %s; logs:\n%s", statsURL, string(logs))
	}

	getStats = func() dockerControlledStats {
		resp, err := client.Get(statsURL)
		if err != nil {
			t.Fatalf("GET %s failed: %v", statsURL, err)
		}
		defer resp.Body.Close()
		var s dockerControlledStats
		if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
			t.Fatalf("decode stats JSON: %v", err)
		}
		return s
	}
	return containerIP, getStats
}

func listContainersByJobID(jobID string) ([]string, error) {
	out, err := exec.Command("docker", "ps", "-a", "--filter", "label=pertaas.job_id="+jobID, "--format", "{{.Names}}").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("docker ps failed: %w (%s)", err, string(out))
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			names = append(names, trimmed)
		}
	}
	return names, nil
}

func dockerTestK6Config() config.K6Config {
	cfg := config.K6Config{
		ExecutionMode:        "docker",
		DockerBinary:         os.Getenv("DOCKER_BINARY"),
		WorkerImage:          os.Getenv("K6_WORKER_IMAGE"),
		WorkerNetwork:        os.Getenv("K6_WORKER_NETWORK"),
		WorkerCPUs:           os.Getenv("K6_WORKER_CPUS"),
		WorkerMemory:         os.Getenv("K6_WORKER_MEMORY"),
		ExecutionGracePeriod: 15 * time.Second,
	}
	if cfg.DockerBinary == "" {
		cfg.DockerBinary = "docker"
	}
	if cfg.WorkerImage == "" {
		cfg.WorkerImage = "pertaas-k6-worker:local"
	}
	if cfg.WorkerNetwork == "" {
		cfg.WorkerNetwork = "bridge"
	}
	if cfg.WorkerCPUs == "" {
		cfg.WorkerCPUs = "1.0"
	}
	if cfg.WorkerMemory == "" {
		cfg.WorkerMemory = "512m"
	}
	return cfg
}

func TestDockerRunnerRealExecutionSecurityAndMetrics(t *testing.T) {
	if os.Getenv("PERTAAS_DOCKER_INTEGRATION") != "1" {
		t.Skip("set PERTAAS_DOCKER_INTEGRATION=1 to run real Docker k6 integration tests")
	}

	cfg := dockerTestK6Config()

	// Verify built image security metadata and absence of baked-in secrets.
	imgInspect, err := exec.Command("docker", "inspect", cfg.WorkerImage).CombinedOutput()
	if err != nil {
		t.Fatalf("worker image %q not available (build it first): %v\n%s", cfg.WorkerImage, err, string(imgInspect))
	}
	var imgDetails []struct {
		Config struct {
			User       string   `json:"User"`
			Entrypoint []string `json:"Entrypoint"`
			Env        []string `json:"Env"`
		} `json:"Config"`
	}
	if err := json.Unmarshal(imgInspect, &imgDetails); err != nil || len(imgDetails) == 0 {
		t.Fatalf("unmarshal image inspect failed: %v", err)
	}
	if imgDetails[0].Config.User != "12345:12345" {
		t.Fatalf("worker image user = %q, want 12345:12345", imgDetails[0].Config.User)
	}
	if len(imgDetails[0].Config.Entrypoint) != 1 || imgDetails[0].Config.Entrypoint[0] != "k6" {
		t.Fatalf("worker image entrypoint = %v, want [k6]", imgDetails[0].Config.Entrypoint)
	}
	for _, envVar := range imgDetails[0].Config.Env {
		for _, forbidden := range []string{"JWT_SECRET", "DB_PASSWORD", "TEST_AUTH_ENCRYPTION_KEY"} {
			if strings.Contains(envVar, forbidden) {
				t.Fatalf("worker image must not contain application secret env var %q", envVar)
			}
		}
	}

	serverIP, getStats := startDockerControlledHTTPServer(t)
	runner := NewDockerRunner(cfg)

	const (
		secretBearer = "Bearer docker-runtime-secret-token-xyz"
		secretAPIKey = "docker-secret-api-key-987"
		secretBody   = `{"secret_payload":"top-secret-docker-body"}`
	)

	jobID := fmt.Sprintf("docker-int-job-%d", time.Now().UnixNano())
	// Run a 3s test so we can concurrently inspect the live worker container before it exits.
	spec := ExecutionSpec{
		JobID:           jobID,
		URL:             "http://controlled-target.test:8080/api/items",
		Method:          "POST",
		VirtualUsers:    2,
		DurationSeconds: 3,
		TimeoutSeconds:  5,
		Headers: map[string]string{
			"Authorization": secretBearer,
			"X-API-Key":     secretAPIKey,
			"Content-Type":  "application/json",
		},
		Body:        secretBody,
		ResolvedIPs: []string{serverIP},
	}

	resCh := make(chan RunResult, 1)
	go func() {
		resCh <- runner.Run(context.Background(), spec)
	}()

	var inspectedContainer string
	inspectDeadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(inspectDeadline) {
		names, listErr := listContainersByJobID(jobID)
		if listErr == nil {
			for _, n := range names {
				out, inspectErr := exec.Command("docker", "inspect", n).CombinedOutput()
				if inspectErr == nil {
					var cDetails []struct {
						State struct {
							Running bool `json:"Running"`
						} `json:"State"`
						Config struct {
							User string   `json:"User"`
							Env  []string `json:"Env"`
							Cmd  []string `json:"Cmd"`
						} `json:"Config"`
						HostConfig struct {
							ReadonlyRootfs bool     `json:"ReadonlyRootfs"`
							CapDrop        []string `json:"CapDrop"`
							SecurityOpt    []string `json:"SecurityOpt"`
							NanoCpus       int64    `json:"NanoCpus"`
							Memory         int64    `json:"Memory"`
							PidsLimit      int64    `json:"PidsLimit"`
						} `json:"HostConfig"`
						Mounts []struct {
							Source      string `json:"Source"`
							Destination string `json:"Destination"`
							RW          bool   `json:"RW"`
						} `json:"Mounts"`
					}
					if json.Unmarshal(out, &cDetails) == nil && len(cDetails) > 0 && cDetails[0].State.Running {
						c := cDetails[0]
						if c.Config.User != "12345:12345" {
							t.Errorf("container User = %q, want 12345:12345", c.Config.User)
						}
						if !c.HostConfig.ReadonlyRootfs {
							t.Errorf("container ReadonlyRootfs = false, want true")
						}
						if len(c.HostConfig.CapDrop) != 1 || c.HostConfig.CapDrop[0] != "ALL" {
							t.Errorf("container CapDrop = %v, want [ALL]", c.HostConfig.CapDrop)
						}
						if len(c.HostConfig.SecurityOpt) == 0 || c.HostConfig.SecurityOpt[0] != "no-new-privileges:true" {
							t.Errorf("container SecurityOpt = %v, want no-new-privileges:true", c.HostConfig.SecurityOpt)
						}
						if c.HostConfig.NanoCpus <= 0 || c.HostConfig.Memory <= 0 || c.HostConfig.PidsLimit != 128 {
							t.Errorf("unexpected container limits: NanoCpus=%d Memory=%d PidsLimit=%d", c.HostConfig.NanoCpus, c.HostConfig.Memory, c.HostConfig.PidsLimit)
						}
						var sawWorkRO bool
						for _, m := range c.Mounts {
							if strings.Contains(m.Source, "docker.sock") || strings.Contains(m.Destination, "docker.sock") {
								t.Errorf("container mounted docker.sock: %+v", m)
							}
							if m.Destination == "/work" && !m.RW {
								sawWorkRO = true
							}
						}
						if !sawWorkRO {
							t.Errorf("expected /work to be mounted read-only, mounts=%+v", c.Mounts)
						}
						joinedConfig := strings.Join(append(c.Config.Env, c.Config.Cmd...), " ")
						for _, s := range []string{secretBearer, secretAPIKey, secretBody} {
							if strings.Contains(joinedConfig, s) {
								t.Errorf("container inspect exposed secret %q", s)
							}
						}
						inspectedContainer = n
						break
					}
				}
			}
		}
		if inspectedContainer != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if inspectedContainer == "" {
		t.Fatal("failed to observe running Docker worker container during execution")
	}

	res := <-resCh
	if res.Err != nil || res.ExitCode != 0 {
		t.Fatalf("DockerRunner.Run() failed: exit=%d err=%v stderr=%s stdout=%s", res.ExitCode, res.Err, res.Stderr, res.Stdout)
	}
	if len(res.SummaryJSON) == 0 {
		t.Fatal("expected non-empty SummaryJSON from /out/summary.json")
	}

	parsed, err := ParseMetrics(res.SummaryJSON, res.Stdout, res.ExitCode)
	if err != nil {
		t.Fatalf("ParseMetrics() error: %v", err)
	}

	stats := getStats()
	if stats.ByPath["/api/items"] == 0 || parsed.TotalRequests != stats.ByPath["/api/items"] {
		t.Fatalf("metrics TotalRequests=%d does not match controlled server /api/items hits=%d", parsed.TotalRequests, stats.ByPath["/api/items"])
	}
	if stats.LastMethod != "POST" || stats.LastAuth != secretBearer || stats.LastAPIKey != secretAPIKey || stats.LastBody != secretBody {
		t.Fatalf("controlled server did not receive expected POST auth/body: %+v", stats)
	}
	if parsed.SuccessfulRequests != parsed.TotalRequests || parsed.FailedRequests != 0 {
		t.Fatalf("unexpected success/fail metrics: %+v", parsed)
	}

	for _, s := range []string{secretBearer, secretAPIKey, secretBody, spec.URL} {
		if strings.Contains(res.Stdout, s) || strings.Contains(res.Stderr, s) {
			t.Fatalf("container output leaked sensitive data %q", s)
		}
	}

	// Verify container was removed after completion.
	remaining, err := listContainersByJobID(jobID)
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 0 {
		t.Fatalf("expected worker container %q to be removed, still found %v", inspectedContainer, remaining)
	}
}

func TestDockerRunnerTimeoutAndInvalidImage(t *testing.T) {
	if os.Getenv("PERTAAS_DOCKER_INTEGRATION") != "1" {
		t.Skip("set PERTAAS_DOCKER_INTEGRATION=1 to run real Docker failure/timeout integration tests")
	}

	serverIP, _ := startDockerControlledHTTPServer(t)

	t.Run("execution timeout kills and removes container", func(t *testing.T) {
		cfg := dockerTestK6Config()
		cfg.ExecutionGracePeriod = 1 * time.Second
		runner := NewDockerRunner(cfg)

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		timeoutJobID := fmt.Sprintf("docker-timeout-%d", time.Now().UnixNano())
		res := runner.Run(ctx, ExecutionSpec{
			JobID:           timeoutJobID,
			URL:             "http://controlled-target.test:8080/slow?delay_ms=10000",
			Method:          "GET",
			VirtualUsers:    1,
			DurationSeconds: 15,
			TimeoutSeconds:  10,
			ResolvedIPs:     []string{serverIP},
		})
		if !res.TimedOut || res.Err == nil {
			t.Fatalf("expected TimedOut=true and error, got %+v", res)
		}
		// Give deferred removal a brief moment just in case, then confirm none left.
		names, err := listContainersByJobID(timeoutJobID)
		if err != nil {
			t.Fatal(err)
		}
		if len(names) != 0 {
			t.Fatalf("expected no lingering worker containers after timeout, got %v", names)
		}
	})

	t.Run("invalid worker image fails safely without leaking secrets", func(t *testing.T) {
		cfg := dockerTestK6Config()
		cfg.WorkerImage = "pertaas-nonexistent-worker:invalid-tag"
		runner := NewDockerRunner(cfg)

		const token = "Bearer fail-safe-secret-token"
		res := runner.Run(context.Background(), ExecutionSpec{
			JobID:           "docker-bad-image",
			URL:             "http://controlled-target.test:8080/api/items",
			Method:          "GET",
			VirtualUsers:    1,
			DurationSeconds: 1,
			TimeoutSeconds:  2,
			Headers:         map[string]string{"Authorization": token},
			ResolvedIPs:     []string{serverIP},
		})
		if res.Err == nil || res.ExitCode == 0 {
			t.Fatalf("expected error and non-zero exit code for invalid image, got %+v", res)
		}
		if strings.Contains(res.Stdout, token) || strings.Contains(res.Stderr, token) || strings.Contains(res.Err.Error(), token) {
			t.Fatal("failure output leaked secret token")
		}
	})
}
