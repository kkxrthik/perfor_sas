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

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
)

const (
	maxCapturedOutputBytes = 2 * 1024 * 1024 // retain bounded custom histogram summaries
	k6ExitThresholdsFailed = 99
)

// RunResult holds the separated stdout/stderr output, summary JSON, timing, and outcome of a k6 run.
type RunResult struct {
	Stdout            string
	Stderr            string
	SummaryJSON       []byte
	ExitCode          int
	ThresholdsFailed  bool
	TimedOut          bool
	Cancelled         bool
	StartedAt         time.Time
	EndedAt           time.Time
	Err               error
	AggregatedMetrics *ParsedMetrics
}

// Runner executes generated k6 scripts inside isolated temporary directories using os/exec.
type Runner struct {
	cfg       config.K6Config
	resources WorkerResourceRecorder
}

// SetResourceRecorder attaches optional worker CPU and memory telemetry recording.
func (r *Runner) SetResourceRecorder(rec WorkerResourceRecorder) {
	r.resources = rec
}

// NewRunner constructs a k6 Runner from K6Config.
func NewRunner(cfg config.K6Config) *Runner {
	if cfg.BinaryPath == "" {
		cfg.BinaryPath = "k6"
	}
	if cfg.UseWSL == "" {
		cfg.UseWSL = "auto"
	}
	if cfg.ExecutionGracePeriod <= 0 {
		cfg.ExecutionGracePeriod = 15 * time.Second
	}
	return &Runner{cfg: cfg}
}

// Run generates the k6 script into a private temporary directory, runs k6 with explicit CLI flags
// (never a shell command), captures stdout, stderr, and --summary-export JSON, and cleans up all temp files.
func (r *Runner) Run(ctx context.Context, spec ExecutionSpec) RunResult {
	startedAt := time.Now().UTC()

	script, err := GenerateScript(spec)
	if err != nil {
		return RunResult{ExitCode: -1, StartedAt: startedAt, EndedAt: time.Now().UTC(), Err: fmt.Errorf("generate k6 script: %w", err)}
	}

	dirPrefix := "pertaas-k6-" + sanitizeDirPrefix(spec.JobID) + "-"
	tempDir, err := os.MkdirTemp("", dirPrefix)
	if err != nil {
		return RunResult{ExitCode: -1, StartedAt: startedAt, EndedAt: time.Now().UTC(), Err: fmt.Errorf("create temp execution dir: %w", err)}
	}
	defer removeDirWithRetry(tempDir)

	if err := os.Chmod(tempDir, 0o700); err != nil && runtime.GOOS != "windows" {
		return RunResult{ExitCode: -1, StartedAt: startedAt, EndedAt: time.Now().UTC(), Err: fmt.Errorf("restrict temp dir permissions: %w", err)}
	}

	scriptPath := filepath.Join(tempDir, "test.js")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		return RunResult{ExitCode: -1, StartedAt: startedAt, EndedAt: time.Now().UTC(), Err: fmt.Errorf("write k6 script: %w", err)}
	}

	summaryPath := filepath.Join(tempDir, "summary.json")
	binary, args, err := r.buildCommand(scriptPath, summaryPath, spec.VirtualUsers, spec.DurationSeconds)
	if err != nil {
		return RunResult{ExitCode: -1, StartedAt: startedAt, EndedAt: time.Now().UTC(), Err: err}
	}

	totalTimeout := time.Duration(spec.DurationSeconds+spec.TimeoutSeconds)*time.Second + r.cfg.ExecutionGracePeriod
	execCtx, cancelTimeout := context.WithTimeout(ctx, totalTimeout)
	defer cancelTimeout()

	cmd := exec.CommandContext(execCtx, binary, args...)
	cmd.WaitDelay = 5 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := cmd.Process.Signal(os.Interrupt); err == nil {
			return nil
		}
		return cmd.Process.Kill()
	}

	stdoutBuf := &limitedBuffer{max: maxCapturedOutputBytes}
	stderrBuf := &limitedBuffer{max: maxCapturedOutputBytes}
	cmd.Stdout = stdoutBuf
	cmd.Stderr = stderrBuf

	runErr := cmd.Run()
	endedAt := time.Now().UTC()
	if r.resources != nil && cmd.ProcessState != nil {
		cpuSeconds := cmd.ProcessState.UserTime().Seconds() + cmd.ProcessState.SystemTime().Seconds()
		peakMem := processPeakMemoryBytes(cmd.ProcessState)
		if cpuSeconds > 0 || peakMem > 0 {
			r.resources.ObserveWorkerResourceUsage("local", cpuSeconds, peakMem)
		}
	}
	stdout := stdoutBuf.String()
	stderr := stderrBuf.String()
	summaryJSON, _ := os.ReadFile(summaryPath)

	if errors.Is(ctx.Err(), context.Canceled) {
		return RunResult{
			Stdout:      stdout,
			Stderr:      stderr,
			SummaryJSON: summaryJSON,
			ExitCode:    extractExitCode(runErr),
			Cancelled:   true,
			StartedAt:   startedAt,
			EndedAt:     endedAt,
			Err:         context.Canceled,
		}
	}

	if errors.Is(execCtx.Err(), context.DeadlineExceeded) {
		return RunResult{
			Stdout:      stdout,
			Stderr:      stderr,
			SummaryJSON: summaryJSON,
			ExitCode:    extractExitCode(runErr),
			TimedOut:    true,
			StartedAt:   startedAt,
			EndedAt:     endedAt,
			Err:         context.DeadlineExceeded,
		}
	}

	exitCode := extractExitCode(runErr)
	if runErr != nil {
		if exitCode == k6ExitThresholdsFailed {
			// Execution completed cleanly; performance thresholds failed.
			return RunResult{
				Stdout:           stdout,
				Stderr:           stderr,
				SummaryJSON:      summaryJSON,
				ExitCode:         exitCode,
				ThresholdsFailed: true,
				StartedAt:        startedAt,
				EndedAt:          endedAt,
			}
		}
		return RunResult{
			Stdout:      stdout,
			Stderr:      stderr,
			SummaryJSON: summaryJSON,
			ExitCode:    exitCode,
			StartedAt:   startedAt,
			EndedAt:     endedAt,
			Err:         fmt.Errorf("k6 execution failed: %w", runErr),
		}
	}

	return RunResult{
		Stdout:      stdout,
		Stderr:      stderr,
		SummaryJSON: summaryJSON,
		ExitCode:    0,
		StartedAt:   startedAt,
		EndedAt:     endedAt,
	}
}

func (r *Runner) buildCommand(scriptPath, summaryPath string, vus, durationSeconds int) (string, []string, error) {
	useWSL := strings.ToLower(strings.TrimSpace(r.cfg.UseWSL))
	binary := strings.TrimSpace(r.cfg.BinaryPath)
	if binary == "" {
		binary = "k6"
	}

	buildK6Args := func(scriptArg, summaryArg string) []string {
		return []string{
			"run",
			"--vus", strconv.Itoa(vus),
			"--duration", fmt.Sprintf("%ds", durationSeconds),
			"--summary-trend-stats", "avg,min,med,max,p(90),p(95),p(99)",
			"--summary-time-unit", "ms",
			"--summary-export", summaryArg,
			"--no-color",
			scriptArg,
		}
	}

	if useWSL == "true" {
		if _, err := exec.LookPath("wsl.exe"); err != nil {
			return "", nil, fmt.Errorf("K6_USE_WSL=true but wsl.exe not found: %w", err)
		}
		wslScript, err := toWSLPath(scriptPath)
		if err != nil {
			return "", nil, err
		}
		wslSummary, err := toWSLPath(summaryPath)
		if err != nil {
			return "", nil, err
		}
		args := append([]string{"--exec", binary}, buildK6Args(wslScript, wslSummary)...)
		return "wsl.exe", args, nil
	}

	if resolved, err := exec.LookPath(binary); err == nil {
		return resolved, buildK6Args(scriptPath, summaryPath), nil
	}

	if useWSL == "auto" && runtime.GOOS == "windows" {
		if wslBin, err := exec.LookPath("wsl.exe"); err == nil {
			wslScript, pathErr := toWSLPath(scriptPath)
			if pathErr != nil {
				return "", nil, pathErr
			}
			wslSummary, sumErr := toWSLPath(summaryPath)
			if sumErr != nil {
				return "", nil, sumErr
			}
			args := append([]string{"--exec", binary}, buildK6Args(wslScript, wslSummary)...)
			return wslBin, args, nil
		}
	}

	return "", nil, fmt.Errorf("k6 binary %q not found in PATH", binary)
}

func toWSLPath(winPath string) (string, error) {
	abs, err := filepath.Abs(winPath)
	if err != nil {
		return "", fmt.Errorf("resolve absolute script path: %w", err)
	}
	vol := filepath.VolumeName(abs)
	if len(vol) == 2 && vol[1] == ':' {
		drive := strings.ToLower(string(vol[0]))
		rest := filepath.ToSlash(abs[len(vol):])
		return "/mnt/" + drive + rest, nil
	}
	return filepath.ToSlash(abs), nil
}

func sanitizeDirPrefix(jobID string) string {
	var b strings.Builder
	for _, r := range jobID {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
		if b.Len() >= 16 {
			break
		}
	}
	if b.Len() == 0 {
		return "job"
	}
	return b.String()
}

func removeDirWithRetry(dir string) {
	for i := 0; i < 5; i++ {
		if err := os.RemoveAll(dir); err == nil {
			return
		}
		time.Sleep(time.Duration(i+1) * 50 * time.Millisecond)
	}
}

func extractExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

type limitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.buf.Len() < l.max {
		remaining := l.max - l.buf.Len()
		if len(p) > remaining {
			_, _ = l.buf.Write(p[:remaining])
			l.truncated = true
		} else {
			_, _ = l.buf.Write(p)
		}
	} else if len(p) > 0 {
		l.truncated = true
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.truncated {
		return l.buf.String() + "\n...[output truncated]"
	}
	return l.buf.String()
}
