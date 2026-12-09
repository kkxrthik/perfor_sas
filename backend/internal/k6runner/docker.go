package k6runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/kkxrthik/perfor_sas/backend/internal/config"
)

// DockerRunner runs one k6 test in a disposable, resource-limited container.
// The generated script is mounted read-only at /work and summary output is written to /out.
type DockerRunner struct {
	cfg       config.K6Config
	resources WorkerResourceRecorder
}

// SetResourceRecorder attaches optional worker CPU and memory telemetry recording.
func (r *DockerRunner) SetResourceRecorder(rec WorkerResourceRecorder) {
	r.resources = rec
}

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

func (r *DockerRunner) buildRunArgs(name, workDir, outDir string, spec ExecutionSpec) []string {
	args := []string{
		"run",
		"--name", name,
	}
	if spec.JobID != "" {
		args = append(args, "--label", "pertaas.job_id="+spec.JobID)
	}
	args = append(args,
		"--network", r.cfg.WorkerNetwork,
		"--cpus", r.cfg.WorkerCPUs,
		"--memory", r.cfg.WorkerMemory,
		"--pids-limit", "128",
		"--read-only",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges:true",
		"--user", "12345:12345",
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=64m",
		"--mount", "type=bind,src="+workDir+",dst=/work,readonly",
		"--mount", "type=bind,src="+outDir+",dst=/out",
		r.cfg.WorkerImage,
		"run",
		"--quiet",
		"--vus", strconv.Itoa(spec.VirtualUsers),
		"--duration", fmt.Sprintf("%ds", spec.DurationSeconds),
		"--summary-trend-stats", "avg,min,med,max,p(90),p(95),p(99)",
		"--summary-time-unit", "ms",
		"--summary-export", "/out/summary.json",
		"--no-color",
		"/work/test.js",
	)
	return args
}

func (r *DockerRunner) Run(ctx context.Context, spec ExecutionSpec) RunResult {
	started := time.Now().UTC()
	script, err := GenerateScript(spec)
	if err != nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("generate k6 script: %w", err)}
	}
	dirPrefix := "pertaas-worker-" + sanitizeDirPrefix(spec.JobID) + "-"
	dir, err := os.MkdirTemp("", dirPrefix)
	if err != nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("create worker config directory: %w", err)}
	}
	defer removeDirWithRetry(dir)
	if runtime.GOOS != "windows" {
		if err = os.Chmod(dir, 0o700); err != nil {
			return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("restrict worker directory permissions: %w", err)}
		}
	}

	workDir := filepath.Join(dir, "work")
	outDir := filepath.Join(dir, "out")
	if err = os.Mkdir(workDir, 0o755); err != nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("create worker script directory: %w", err)}
	}
	if err = os.Mkdir(outDir, 0o777); err != nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("create worker output directory: %w", err)}
	}
	if runtime.GOOS != "windows" {
		if err = os.Chmod(outDir, 0o777); err != nil {
			return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("set worker output directory permissions: %w", err)}
		}
	}
	if err = os.WriteFile(filepath.Join(workDir, "test.js"), []byte(script), 0o644); err != nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("write worker script: %w", err)}
	}

	name := "pertaas-k6-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	defer removeContainer(r.cfg.DockerBinary, name)

	total := time.Duration(spec.DurationSeconds+spec.TimeoutSeconds)*time.Second + r.cfg.ExecutionGracePeriod
	runCtx, cancel := context.WithTimeout(ctx, total)
	defer cancel()

	args := r.buildRunArgs(name, workDir, outDir, spec)
	cmd := exec.CommandContext(runCtx, r.cfg.DockerBinary, args...)
	cmd.WaitDelay = 5 * time.Second
	cmd.Cancel = func() error {
		removeContainer(r.cfg.DockerBinary, name)
		if cmd.Process != nil {
			return cmd.Process.Kill()
		}
		return nil
	}

	var stdoutBuf, stderrBuf limitedBuffer
	stdoutBuf.max, stderrBuf.max = maxCapturedOutputBytes, maxCapturedOutputBytes
	cmd.Stdout, cmd.Stderr = &stdoutBuf, &stderrBuf

	jobKey := spec.JobID
	if jobKey == "" {
		jobKey = name
	}
	var sampleWG sync.WaitGroup
	sampleCtx, sampleCancel := context.WithCancel(runCtx)
	if r.resources != nil {
		sampleWG.Add(1)
		go func() {
			defer sampleWG.Done()
			r.sampleDockerContainerStats(sampleCtx, name, jobKey)
		}()
	}

	runErr := cmd.Run()
	sampleCancel()
	sampleWG.Wait()
	ended := time.Now().UTC()
	stdout, stderr := redactOutput(stdoutBuf.String(), spec), redactOutput(stderrBuf.String(), spec)
	summary, sumErr := os.ReadFile(filepath.Join(outDir, "summary.json"))

	if errors.Is(ctx.Err(), context.Canceled) {
		return RunResult{Stdout: stdout, Stderr: stderr, SummaryJSON: summary, ExitCode: extractExitCode(runErr), Cancelled: true, StartedAt: started, EndedAt: ended, Err: context.Canceled}
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return RunResult{Stdout: stdout, Stderr: stderr, SummaryJSON: summary, ExitCode: extractExitCode(runErr), TimedOut: true, StartedAt: started, EndedAt: ended, Err: context.DeadlineExceeded}
	}
	if runErr != nil {
		code := extractExitCode(runErr)
		if code == k6ExitThresholdsFailed {
			// A threshold failure is a completed test; keep its summary when possible.
			return RunResult{Stdout: stdout, Stderr: stderr, SummaryJSON: summary, ExitCode: code, ThresholdsFailed: true, StartedAt: started, EndedAt: ended}
		}
		return RunResult{Stdout: stdout, Stderr: stderr, SummaryJSON: summary, ExitCode: code, StartedAt: started, EndedAt: ended, Err: fmt.Errorf("docker k6 worker failed: %w", runErr)}
	}
	if sumErr != nil {
		return RunResult{Stdout: stdout, Stderr: stderr, ExitCode: 0, StartedAt: started, EndedAt: ended, Err: fmt.Errorf("read worker metrics: %w", sumErr)}
	}
	if len(bytes.TrimSpace(summary)) == 0 {
		return RunResult{Stdout: stdout, Stderr: stderr, ExitCode: 0, StartedAt: started, EndedAt: ended, Err: errors.New("read worker metrics: empty summary output")}
	}
	return RunResult{Stdout: stdout, Stderr: stderr, SummaryJSON: summary, ExitCode: 0, StartedAt: started, EndedAt: ended}
}

func removeContainer(dockerBinary, name string) {
	rmCtx, rmCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer rmCancel()
	_ = exec.CommandContext(rmCtx, dockerBinary, "rm", "-f", name).Run()
}

func (r *DockerRunner) sampleDockerContainerStats(ctx context.Context, containerName, jobKey string) {
	var (
		totalCPUSeconds float64
		peakMemBytes    uint64
		lastSample      = time.Now()
	)
	defer func() {
		r.resources.ClearWorkerResources("docker", jobKey)
		if totalCPUSeconds > 0 || peakMemBytes > 0 {
			r.resources.ObserveWorkerResourceUsage("docker", totalCPUSeconds, peakMemBytes)
		}
	}()

	pollOnce := func() {
		cmdCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(
			cmdCtx,
			r.cfg.DockerBinary,
			"stats",
			"--no-stream",
			"--format",
			"{{.CPUPerc}}|{{.MemUsage}}",
			containerName,
		).Output()
		if err != nil {
			return
		}
		cpuPct, memBytes, ok := ParseDockerStatsLine(string(out))
		if !ok {
			return
		}
		now := time.Now()
		elapsed := now.Sub(lastSample).Seconds()
		lastSample = now
		if elapsed > 0 && cpuPct > 0 {
			totalCPUSeconds += (cpuPct / 100.0) * elapsed
		}
		if memBytes > peakMemBytes {
			peakMemBytes = memBytes
		}
		r.resources.UpdateWorkerResources("docker", jobKey, cpuPct, memBytes)
	}

	initialTimer := time.NewTimer(250 * time.Millisecond)
	defer initialTimer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-initialTimer.C:
		pollOnce()
	}

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pollOnce()
		}
	}
}

func redactOutput(output string, spec ExecutionSpec) string {
	for key, value := range spec.Headers {
		if value == "" {
			continue
		}
		lowerKey := strings.ToLower(key)
		isAuth := lowerKey == "authorization" || strings.Contains(lowerKey, "key") || strings.Contains(lowerKey, "token") || strings.Contains(lowerKey, "secret")
		if isAuth || len(value) >= 8 {
			output = strings.ReplaceAll(output, value, "[REDACTED]")
		}
	}
	if len(spec.Body) >= 4 {
		output = strings.ReplaceAll(output, spec.Body, "[REDACTED]")
	}
	if spec.URL != "" {
		output = strings.ReplaceAll(output, spec.URL, "[TARGET]")
	}
	return output
}
