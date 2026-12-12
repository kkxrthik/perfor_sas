package k6runner

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
)

func TestGenerateScriptSafeEncodingAndRedaction(t *testing.T) {
	spec := ExecutionSpec{
		JobID:           "job-123",
		URL:             `https://api.example.com/v1/items?q="test"`,
		Method:          "post",
		VirtualUsers:    5,
		DurationSeconds: 10,
		TimeoutSeconds:  4,
		Headers: map[string]string{
			"Content-Type":  "application/json",
			"Authorization": "Bearer super-secret-jwt",
			"X-Attempt-JS":  `"; console.log("pwned"); //`,
		},
		Body: `{"msg":"hello \"world\"\n${process.env.SECRET}"}`,
	}

	if strings.Contains(spec.String(), "super-secret-jwt") {
		t.Fatalf("ExecutionSpec.String() leaked secret: %s", spec.String())
	}

	script, err := GenerateScript(spec)
	if err != nil {
		t.Fatalf("GenerateScript() error: %v", err)
	}

	if !strings.Contains(script, `import http from 'k6/http';`) {
		t.Fatal("generated script missing k6/http import")
	}
	if !strings.Contains(script, "vus: 5,") || !strings.Contains(script, `duration: "10s",`) {
		t.Fatalf("generated script missing expected options:\n%s", script)
	}
	if !strings.Contains(script, `const HTTP_METHOD = "POST";`) {
		t.Fatalf("generated script did not normalize method:\n%s", script)
	}
	if strings.Contains(script, `"; console.log("pwned");`) {
		t.Fatalf("generated script allowed unescaped JS injection:\n%s", script)
	}
}

func TestGeneratedDistributedScriptUsesSharedStartAndMergeableHistogram(t *testing.T) {
	startAt := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	script, err := GenerateScript(ExecutionSpec{JobID: "child", URL: "https://example.com", Method: "GET", VirtualUsers: 334, DurationSeconds: 10, TimeoutSeconds: 5, StartAt: startAt})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"START_AT_MS = 1797076800000", "while (Date.now() < START_AT_MS)", "new Counter('latency_bucket_' + i)", "metric.values.count", "LATENCY_BUCKET_WIDTH_MS = 10", "vus: 334"} {
		if !strings.Contains(script, want) {
			t.Errorf("generated script missing %q", want)
		}
	}
}

func TestGenerateScriptValidationErrors(t *testing.T) {
	cases := []ExecutionSpec{
		{URL: "https://example.com", Method: "TRACE", VirtualUsers: 1, DurationSeconds: 1, TimeoutSeconds: 1},
		{URL: "", Method: "GET", VirtualUsers: 1, DurationSeconds: 1, TimeoutSeconds: 1},
		{URL: "https://example.com", Method: "GET", VirtualUsers: 0, DurationSeconds: 1, TimeoutSeconds: 1},
		{URL: "https://example.com", Method: "GET", VirtualUsers: 1, DurationSeconds: 0, TimeoutSeconds: 1},
		{URL: "https://example.com", Method: "GET", VirtualUsers: 1, DurationSeconds: 1, TimeoutSeconds: 0},
	}

	for i, tc := range cases {
		if _, err := GenerateScript(tc); err == nil {
			t.Errorf("case %d: expected validation error, got nil", i)
		}
	}
}

func TestToWSLPath(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-specific path translation test")
	}
	got, err := toWSLPath(`C:\Users\DELL\AppData\Local\Temp\test.js`)
	if err != nil {
		t.Fatalf("toWSLPath() error: %v", err)
	}
	want := `/mnt/c/Users/DELL/AppData/Local/Temp/test.js`
	if got != want {
		t.Errorf("toWSLPath() = %q, want %q", got, want)
	}
}

type recordedRequest struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Auth   string `json:"auth"`
	Body   string `json:"body"`
}

func startControlledHTTPServer(t *testing.T) (baseURL string, getRequests func() []recordedRequest) {
	t.Helper()

	if runtime.GOOS != "windows" || hasNativeK6() {
		var mu sync.Mutex
		var reqs []recordedRequest
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			reqs = append(reqs, recordedRequest{
				Method: r.Method,
				Path:   r.URL.Path,
				Auth:   r.Header.Get("Authorization"),
				Body:   string(body),
			})
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}))
		t.Cleanup(srv.Close)
		return srv.URL, func() []recordedRequest {
			mu.Lock()
			defer mu.Unlock()
			out := make([]recordedRequest, len(reqs))
			copy(out, reqs)
			return out
		}
	}

	// On Windows with WSL2 k6, run the controlled local test server on WSL2 loopback
	// so Windows Firewall does not block ephemeral test binary ports.
	dir := t.TempDir()
	portFile := filepath.Join(dir, "port.txt")
	logFile := filepath.Join(dir, "requests.jsonl")
	wslPortFile, err := toWSLPath(portFile)
	if err != nil {
		t.Fatalf("toWSLPath(portFile): %v", err)
	}
	wslLogFile, err := toWSLPath(logFile)
	if err != nil {
		t.Fatalf("toWSLPath(logFile): %v", err)
	}

	pyScript := fmt.Sprintf(`
import json, http.server, socketserver
LOG_PATH = %q
PORT_PATH = %q
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self._handle()
    def do_POST(self):
        self._handle()
    def _handle(self):
        length = int(self.headers.get("Content-Length", "0"))
        body = self.rfile.read(length).decode("utf-8", errors="replace") if length > 0 else ""
        rec = {"method": self.command, "path": self.path, "auth": self.headers.get("Authorization", ""), "body": body}
        with open(LOG_PATH, "a", encoding="utf-8") as f:
            f.write(json.dumps(rec) + "\n")
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(b'{"status":"ok"}')
    def log_message(self, format, *args):
        pass
class ThreadedServer(socketserver.ThreadingMixIn, http.server.HTTPServer):
    daemon_threads = True
srv = ThreadedServer(("127.0.0.1", 0), Handler)
with open(PORT_PATH, "w") as pf:
    pf.write(str(srv.server_port))
srv.serve_forever()
`, wslLogFile, wslPortFile)

	cmd := exec.Command("wsl.exe", "--exec", "python3", "-c", pyScript)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start controlled WSL test HTTP server: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_, _ = cmd.Process.Wait()
	})

	deadline := time.Now().Add(15 * time.Second)
	var port string
	for time.Now().Before(deadline) {
		raw, readErr := os.ReadFile(portFile)
		if readErr == nil && strings.TrimSpace(string(raw)) != "" {
			port = strings.TrimSpace(string(raw))
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if port == "" {
		t.Fatal("WSL test HTTP server did not report listening port in time")
	}

	return net.JoinHostPort("http://127.0.0.1", port), func() []recordedRequest {
		f, openErr := os.Open(logFile)
		if openErr != nil {
			return nil
		}
		defer f.Close()
		var out []recordedRequest
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			var rec recordedRequest
			if json.Unmarshal(scanner.Bytes(), &rec) == nil {
				out = append(out, rec)
			}
		}
		return out
	}
}

func hasNativeK6() bool {
	_, err := exec.LookPath("k6")
	return err == nil
}

func TestK6IntegrationControlledHTTPServer(t *testing.T) {
	if os.Getenv("PERTAAS_K6_INTEGRATION") != "1" {
		t.Skip("set PERTAAS_K6_INTEGRATION=1 to execute live k6 integration tests")
	}

	baseURL, getRequests := startControlledHTTPServer(t)
	// net.JoinHostPort on "http://127.0.0.1" adds brackets; normalize cleanly:
	baseURL = strings.TrimPrefix(baseURL, "[")
	baseURL = strings.Replace(baseURL, "]:", ":", 1)

	runner := NewRunner(config.K6Config{
		BinaryPath:           "k6",
		UseWSL:               "auto",
		ExecutionGracePeriod: 15 * time.Second,
	})

	uniqueRunID := fmt.Sprintf("r%d", time.Now().UnixNano()%100000000)
	spec := ExecutionSpec{
		JobID:           uniqueRunID,
		URL:             baseURL + "/load",
		Method:          "POST",
		VirtualUsers:    2,
		DurationSeconds: 2,
		TimeoutSeconds:  5,
		Headers: map[string]string{
			"Content-Type":  "application/json",
			"Authorization": "Bearer integration-secret",
		},
		Body: `{"hello":"k6"}`,
	}

	res := runner.Run(context.Background(), spec)
	if res.Err != nil || res.ExitCode != 0 {
		t.Fatalf("k6 Run() failed: exit=%d err=%v\nstdout:\n%s\nstderr:\n%s", res.ExitCode, res.Err, res.Stdout, res.Stderr)
	}

	reqs := getRequests()
	if len(reqs) == 0 {
		t.Fatalf("controlled HTTP server received 0 requests from k6\nstdout:\n%s\nstderr:\n%s", res.Stdout, res.Stderr)
	}
	if reqs[0].Auth != "Bearer integration-secret" {
		t.Errorf("server observed Authorization = %q, want Bearer integration-secret", reqs[0].Auth)
	}
	if reqs[0].Body != `{"hello":"k6"}` {
		t.Errorf("server observed body = %q", reqs[0].Body)
	}
	if !strings.Contains(res.Stdout, "http_reqs") || !strings.Contains(res.Stdout, "checks_succeeded...: 100.00%") {
		t.Errorf("expected 100%% passing k6 metrics in stdout, got:\n%s", res.Stdout)
	}

	matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "pertaas-k6-"+uniqueRunID+"-*"))
	if len(matches) != 0 {
		t.Errorf("expected temp dirs to be cleaned up, found: %v", matches)
	}

	// Verify graceful cancellation interrupts a longer k6 run cleanly.
	cancelCtx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(800*time.Millisecond, cancel)

	cancelID := fmt.Sprintf("c%d", time.Now().UnixNano()%100000000)
	cancelSpec := spec
	cancelSpec.JobID = cancelID
	cancelSpec.DurationSeconds = 20
	cancelRes := runner.Run(cancelCtx, cancelSpec)
	if !cancelRes.Cancelled {
		t.Fatalf("expected Cancelled=true, got %+v", cancelRes)
	}
	matchesCancel, _ := filepath.Glob(filepath.Join(os.TempDir(), "pertaas-k6-"+cancelID+"-*"))
	if len(matchesCancel) != 0 {
		t.Errorf("expected cancelled temp dirs to be cleaned up, found: %v", matchesCancel)
	}
}
