package k6runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kkxrthik/perfor_sas/backend/internal/config"
)

// DockerRunner runs one k6 test in a disposable, resource-limited container.
// The only mounted content is the generated script, mounted read-only.
type DockerRunner struct{ cfg config.K6Config }

func NewDockerRunner(cfg config.K6Config) *DockerRunner {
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
	if cfg.ExecutionGracePeriod <= 0 {
		cfg.ExecutionGracePeriod = 15 * time.Second
	}
	return &DockerRunner{cfg: cfg}
}

func (r *DockerRunner) Run(ctx context.Context, spec ExecutionSpec) RunResult {
	started := time.Now().UTC()
	script, err := GenerateScript(spec)
	if err != nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("generate k6 script: %w", err)}
	}
	dir, err := os.MkdirTemp("", "pertaas-worker-")
	if err != nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("create worker config directory: %w", err)}
	}
	defer os.RemoveAll(dir)
	if err = os.Chmod(dir, 0700); err == nil {
		err = os.WriteFile(filepath.Join(dir, "test.js"), []byte(script), 0600)
	}
	if err != nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("write worker script: %w", err)}
	}

	name := "pertaas-k6-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	defer func() { _ = exec.Command(r.cfg.DockerBinary, "rm", "-f", name).Run() }()
	total := time.Duration(spec.DurationSeconds+spec.TimeoutSeconds)*time.Second + r.cfg.ExecutionGracePeriod
	runCtx, cancel := context.WithTimeout(ctx, total)
	defer cancel()
	args := []string{"run", "--name", name, "--network", r.cfg.WorkerNetwork,
		"--cpus", r.cfg.WorkerCPUs, "--memory", r.cfg.WorkerMemory, "--pids-limit", "128",
		"--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges:true",
		"--user", "12345:12345", "--tmpfs", "/tmp:rw,noexec,nosuid,size=64m",
		"--mount", "type=bind,src=" + dir + ",dst=/work,readonly", r.cfg.WorkerImage,
		"run", "--quiet", "--vus", strconv.Itoa(spec.VirtualUsers), "--duration", fmt.Sprintf("%ds", spec.DurationSeconds),
		"--summary-trend-stats", "avg,min,med,max,p(90),p(95),p(99)", "--summary-time-unit", "ms",
		"--summary-export", "/tmp/summary.json", "--no-color", "/work/test.js"}
	cmd := exec.CommandContext(runCtx, r.cfg.DockerBinary, args...)
	var stdoutBuf, stderrBuf limitedBuffer
	stdoutBuf.max, stderrBuf.max = maxCapturedOutputBytes, maxCapturedOutputBytes
	cmd.Stdout, cmd.Stderr = &stdoutBuf, &stderrBuf
	runErr := cmd.Run()
	ended := time.Now().UTC()
	stdout, stderr := redactOutput(stdoutBuf.String(), spec), redactOutput(stderrBuf.String(), spec)
	if errors.Is(ctx.Err(), context.Canceled) {
		return RunResult{Stdout: stdout, Stderr: stderr, ExitCode: -1, Cancelled: true, StartedAt: started, EndedAt: ended, Err: context.Canceled}
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return RunResult{Stdout: stdout, Stderr: stderr, ExitCode: -1, TimedOut: true, StartedAt: started, EndedAt: ended, Err: context.DeadlineExceeded}
	}
	if runErr != nil {
		code := extractExitCode(runErr)
		if code == k6ExitThresholdsFailed {
			// A threshold failure is a completed test; keep its summary when possible.
			_ = exec.Command(r.cfg.DockerBinary, "cp", name+":/tmp/summary.json", filepath.Join(dir, "summary.json")).Run()
			summary, _ := os.ReadFile(filepath.Join(dir, "summary.json"))
			return RunResult{Stdout: stdout, Stderr: stderr, SummaryJSON: summary, ExitCode: code, ThresholdsFailed: true, StartedAt: started, EndedAt: ended}
		}
		return RunResult{Stdout: stdout, Stderr: stderr, ExitCode: code, StartedAt: started, EndedAt: ended, Err: fmt.Errorf("docker k6 worker failed: %w", runErr)}
	}
	if err := exec.Command(r.cfg.DockerBinary, "cp", name+":/tmp/summary.json", filepath.Join(dir, "summary.json")).Run(); err != nil {
		return RunResult{Stdout: stdout, Stderr: stderr, ExitCode: 0, StartedAt: started, EndedAt: ended, Err: fmt.Errorf("collect worker metrics: %w", err)}
	}
	summary, err := os.ReadFile(filepath.Join(dir, "summary.json"))
	if err != nil {
		return RunResult{Stdout: stdout, Stderr: stderr, ExitCode: 0, StartedAt: started, EndedAt: ended, Err: fmt.Errorf("read worker metrics: %w", err)}
	}
	return RunResult{Stdout: stdout, Stderr: stderr, SummaryJSON: summary, ExitCode: 0, StartedAt: started, EndedAt: ended}
}

func redactOutput(output string, spec ExecutionSpec) string {
	for _, value := range spec.Headers {
		if value != "" {
			output = strings.ReplaceAll(output, value, "[REDACTED]")
		}
	}
	if spec.Body != "" {
		output = strings.ReplaceAll(output, spec.Body, "[REDACTED]")
	}
	if spec.URL != "" {
		output = strings.ReplaceAll(output, spec.URL, "[TARGET]")
	}
	return output
}
