package process

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Output stream names passed to RunConfig.OnOutput.
const (
	StreamStdout = "stdout"
	StreamStderr = "stderr"
)

const (
	// DefaultMetricsInterval is used when RunConfig.MetricsInterval is not set.
	DefaultMetricsInterval = 5 * time.Second

	// waitDelay bounds how long the output pipes are drained after the process
	// exited, in case a descendant keeps them open.
	waitDelay = 3 * time.Second
	// killTimeout bounds the wait for a killed process to be reaped.
	killTimeout = 10 * time.Second
)

// ErrNotRunning reports an operation that needs a live process.
var ErrNotRunning = errors.New("process is not running")

// RunConfig describes a child process. All callbacks are optional.
type RunConfig struct {
	Binary string
	Args   []string
	Dir    string
	// Env replaces the environment of the child; nil inherits ours.
	Env []string
	// OnOutput receives every output line, without its line terminator. Calls
	// are serialised; stream is StreamStdout or StreamStderr. A slow callback
	// eventually blocks the child.
	OnOutput func(stream, line string)
	// OnExit is called once, after all output has been delivered and before
	// Done is closed. exitCode is -1 if the process was ended by a signal; err
	// is nil for exit code 0. It must not call Runner.Stop or wait for Done.
	OnExit func(exitCode int, err error)
	// OnMetrics receives a sample every MetricsInterval while the process runs.
	OnMetrics       func(Metrics)
	MetricsInterval time.Duration
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

// Runner is one execution of a child process. Its methods are safe for
// concurrent use.
type Runner struct {
	cmd       *exec.Cmd
	logger    *slog.Logger
	startedAt time.Time

	stdinMu sync.Mutex
	stdin   io.WriteCloser

	outputMu sync.Mutex

	exited chan struct{} // closed once the process has been reaped
	done   chan struct{} // closed after OnExit returned
}

// Start launches the process. ctx only governs the launch: cancelling it later
// does not affect the child, use Stop for that.
func Start(ctx context.Context, cfg RunConfig) (*Runner, error) {
	if cfg.Binary == "" {
		return nil, errors.New("start process: empty binary")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("start process: %w", err)
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.MetricsInterval <= 0 {
		cfg.MetricsInterval = DefaultMetricsInterval
	}

	// Deliberately not CommandContext, which would SIGKILL on cancellation.
	cmd := exec.Command(cfg.Binary, cfg.Args...)
	cmd.Dir = cfg.Dir
	cmd.Env = cfg.Env
	cmd.WaitDelay = waitDelay
	prepare(cmd)

	r := &Runner{cmd: cmd, logger: cfg.Logger, exited: make(chan struct{}), done: make(chan struct{})}
	writer := func(stream string) *lineWriter {
		return &lineWriter{emit: func(line string) {
			if cfg.OnOutput == nil {
				return
			}
			r.outputMu.Lock()
			defer r.outputMu.Unlock()
			cfg.OnOutput(stream, line)
		}}
	}
	stdout, stderr := writer(StreamStdout), writer(StreamStderr)
	cmd.Stdout, cmd.Stderr = stdout, stderr

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("start process: create stdin pipe: %w", err)
	}
	r.stdin = stdin

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start process %q: %w", cfg.Binary, err)
	}
	r.startedAt = time.Now().UTC()

	var metrics sync.WaitGroup
	if cfg.OnMetrics != nil {
		metrics.Go(func() { r.sampleLoop(cfg.MetricsInterval, cfg.OnMetrics) })
	}
	go func() {
		// Wait also waits until the output has been copied into the writers.
		waitErr := cmd.Wait()
		close(r.exited)
		metrics.Wait()
		stdout.flush()
		stderr.flush()

		code := cmd.ProcessState.ExitCode()
		if errors.Is(waitErr, exec.ErrWaitDelay) {
			r.logger.Warn("process output still open after exit, giving up on it", "pid", r.PID())
			waitErr = nil
		}
		if cfg.OnExit != nil {
			cfg.OnExit(code, waitErr)
		}
		close(r.done)
	}()
	return r, nil
}

func (r *Runner) sampleLoop(interval time.Duration, report func(Metrics)) {
	s := newSampler(r.PID(), r.startedAt)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-r.exited:
			return
		case <-ticker.C:
		}
		m, err := s.sample()
		if err != nil {
			// Expected when the process exits while being sampled.
			r.logger.Debug("sample process metrics", "pid", r.PID(), "error", err)
			continue
		}
		if r.Running() {
			report(m)
		}
	}
}

// PID returns the process ID, which stays available after the exit.
func (r *Runner) PID() int { return r.cmd.Process.Pid }

// StartedAt returns when the process was started, in UTC.
func (r *Runner) StartedAt() time.Time { return r.startedAt }

// Done is closed after the process exited, its output was delivered and OnExit
// returned.
func (r *Runner) Done() <-chan struct{} { return r.done }

// Running reports whether the process has not exited yet.
func (r *Runner) Running() bool {
	select {
	case <-r.exited:
		return false
	default:
		return true
	}
}

// WriteLine writes s and a newline to the standard input of the process.
func (r *Runner) WriteLine(s string) error {
	if strings.ContainsAny(s, "\r\n") {
		return errors.New("write to process: input contains a line break")
	}
	r.stdinMu.Lock()
	defer r.stdinMu.Unlock()
	if !r.Running() {
		return fmt.Errorf("write to process: %w", ErrNotRunning)
	}
	if _, err := io.WriteString(r.stdin, s+"\n"); err != nil {
		return fmt.Errorf("write to process: %w", err)
	}
	return nil
}

// Stop asks the process to exit (SIGTERM on Unix) and kills it if it is still
// alive after grace or when ctx is done. It returns once Done is closed, with
// nil if the process is gone. Calling it again, or after the exit, is harmless.
func (r *Runner) Stop(ctx context.Context, grace time.Duration) error {
	if r.Running() {
		if err := terminate(r.cmd.Process); err != nil {
			r.logger.Warn("terminate process", "pid", r.PID(), "error", err)
		}
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-r.exited:
		case <-timer.C:
			r.logger.Warn("process did not exit in time, killing it", "pid", r.PID(), "grace", grace)
		case <-ctx.Done():
			r.logger.Warn("stop interrupted, killing process", "pid", r.PID(), "reason", ctx.Err())
		}
	}
	var killErr error
	if r.Running() {
		killErr = kill(r.cmd.Process)
	}
	limit := time.NewTimer(killTimeout)
	defer limit.Stop()
	select {
	case <-r.done:
		return nil
	case <-limit.C:
		return errors.Join(fmt.Errorf("stop process %d: still not finished %s after kill", r.PID(), killTimeout), killErr)
	}
}
