package process

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const helperEnv = "GO_WANT_HELPER_PROCESS"

// TestHelperProcess is not a test: it is the child process of the tests below.
func TestHelperProcess(t *testing.T) {
	if os.Getenv(helperEnv) != "1" {
		return
	}
	args := os.Args
	if i := slices.Index(args, "--"); i >= 0 {
		args = args[i+1:]
	}
	if len(args) == 0 {
		os.Exit(2)
	}
	switch args[0] {
	case "output":
		fmt.Print("first\r\nsecond\n")
		fmt.Fprint(os.Stderr, "oops\n")
		fmt.Print("unterminated")
		os.Exit(0)
	case "long":
		fmt.Println(strings.Repeat("a", 2*MaxLineLength+10))
		fmt.Println(strings.Repeat("b", MaxLineLength))
		fmt.Println("after")
		os.Exit(0)
	case "exit3":
		os.Exit(3)
	case "echo":
		scanner := bufio.NewScanner(os.Stdin)
		fmt.Println("ready")
		for scanner.Scan() {
			if scanner.Text() == "quit" {
				os.Exit(0)
			}
			fmt.Println("echo:", scanner.Text())
		}
		os.Exit(4)
	case "sleep":
		fmt.Println("ready")
		time.Sleep(time.Minute)
		os.Exit(0)
	case "graceful":
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGTERM)
		fmt.Println("ready")
		<-ch
		fmt.Println("terminating")
		os.Exit(0)
	case "stubborn":
		signal.Ignore(syscall.SIGTERM, os.Interrupt)
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		time.Sleep(time.Minute)
		os.Exit(0)
	case "busy":
		fmt.Println("ready")
		for end := time.Now().Add(time.Minute); time.Now().Before(end); {
		}
		os.Exit(0)
	}
	os.Exit(2)
}

type capture struct {
	mu      sync.Mutex
	lines   map[string][]string
	metrics []Metrics
	exits   []int
	exitErr error
}

func startHelper(t *testing.T, mode string, mutate func(*RunConfig)) (*Runner, *capture) {
	t.Helper()
	c := &capture{lines: map[string][]string{}}
	cfg := RunConfig{
		Binary: os.Args[0],
		Args:   []string{"-test.run=^TestHelperProcess$", "--", mode},
		Env:    append(os.Environ(), helperEnv+"=1"),
		Logger: slog.New(slog.DiscardHandler),
		OnOutput: func(stream, line string) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.lines[stream] = append(c.lines[stream], line)
		},
		OnExit: func(code int, err error) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.exits = append(c.exits, code)
			c.exitErr = err
		},
	}
	if mutate != nil {
		mutate(&cfg)
	}
	r, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Stop(context.Background(), 0); err != nil {
			t.Errorf("cleanup: %v", err)
		}
	})
	return r, c
}

func (c *capture) stream(name string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.lines[name])
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func waitReady(t *testing.T, c *capture) {
	t.Helper()
	eventually(t, "helper to be ready", func() bool { return slices.Contains(c.stream(StreamStdout), "ready") })
}

func waitDone(t *testing.T, r *Runner) {
	t.Helper()
	select {
	case <-r.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("process did not finish")
	}
}

func (c *capture) checkExit(t *testing.T, want int) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.exits) != 1 || c.exits[0] != want {
		t.Fatalf("exit codes = %v (err %v), want [%d]", c.exits, c.exitErr, want)
	}
	if (want == 0) != (c.exitErr == nil) {
		t.Errorf("exit error = %v for exit code %d", c.exitErr, want)
	}
}

func TestRunnerCapturesOutput(t *testing.T) {
	r, c := startHelper(t, "output", nil)
	waitDone(t, r)
	c.checkExit(t, 0)
	if got, want := c.stream(StreamStdout), []string{"first", "second", "unterminated"}; !slices.Equal(got, want) {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if got := c.stream(StreamStderr); !slices.Equal(got, []string{"oops"}) {
		t.Errorf("stderr = %q", got)
	}
	if r.Running() || r.PID() <= 0 || r.StartedAt().IsZero() {
		t.Errorf("running=%v pid=%d startedAt=%v", r.Running(), r.PID(), r.StartedAt())
	}
	if err := r.WriteLine("late"); !errors.Is(err, ErrNotRunning) {
		t.Errorf("write after exit = %v, want ErrNotRunning", err)
	}
}

func TestRunnerLongLines(t *testing.T) {
	r, c := startHelper(t, "long", nil)
	waitDone(t, r)
	c.checkExit(t, 0)
	got := c.stream(StreamStdout)
	var lengths []int
	for _, l := range got {
		lengths = append(lengths, len(l))
	}
	want := []int{MaxLineLength, MaxLineLength, 10, MaxLineLength, len("after")}
	if !slices.Equal(lengths, want) {
		t.Errorf("line lengths = %v, want %v", lengths, want)
	}
}

func TestRunnerExitCode(t *testing.T) {
	r, c := startHelper(t, "exit3", nil)
	waitDone(t, r)
	c.checkExit(t, 3)
}

func TestRunnerStdin(t *testing.T) {
	r, c := startHelper(t, "echo", nil)
	waitReady(t, c)
	if err := r.WriteLine("hello"); err != nil {
		t.Fatal(err)
	}
	if err := r.WriteLine("a\nquit"); err == nil {
		t.Error("a line break in the input was accepted")
	}
	eventually(t, "echo", func() bool { return slices.Contains(c.stream(StreamStdout), "echo: hello") })
	if err := r.WriteLine("quit"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, r)
	c.checkExit(t, 0)
}

func TestRunnerStopGraceful(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no SIGTERM")
	}
	r, c := startHelper(t, "graceful", nil)
	waitReady(t, c)
	if err := r.Stop(context.Background(), 30*time.Second); err != nil {
		t.Fatal(err)
	}
	c.checkExit(t, 0)
	if !slices.Contains(c.stream(StreamStdout), "terminating") {
		t.Errorf("stdout = %q", c.stream(StreamStdout))
	}
}

func TestRunnerForceKill(t *testing.T) {
	for _, tc := range []struct {
		name  string
		grace time.Duration
		ctx   time.Duration
	}{
		{name: "grace expires", grace: 100 * time.Millisecond, ctx: time.Minute},
		{name: "context expires", grace: time.Minute, ctx: 100 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, c := startHelper(t, "stubborn", nil)
			waitReady(t, c)
			ctx, cancel := context.WithTimeout(context.Background(), tc.ctx)
			defer cancel()
			start := time.Now()
			var wg sync.WaitGroup
			for range 3 { // Stop is idempotent, also concurrently
				wg.Go(func() {
					if err := r.Stop(ctx, tc.grace); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			if elapsed := time.Since(start); elapsed > 15*time.Second {
				t.Errorf("stop took %s", elapsed)
			}
			select {
			case <-r.Done():
			default:
				t.Fatal("Done not closed after Stop")
			}
			if err := r.Stop(context.Background(), 0); err != nil {
				t.Errorf("stop after exit: %v", err)
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			if len(c.exits) != 1 || c.exits[0] == 0 {
				t.Errorf("exit codes = %v", c.exits)
			}
		})
	}
}

func TestStartDoesNotBindContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r, err := Start(ctx, RunConfig{
		Binary: os.Args[0],
		Args:   []string{"-test.run=^TestHelperProcess$", "--", "sleep"},
		Env:    append(os.Environ(), helperEnv+"=1"),
	})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	time.Sleep(100 * time.Millisecond)
	if !r.Running() {
		t.Error("cancelling the start context ended the process")
	}
	if err := r.Stop(context.Background(), 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if _, err := Start(ctx, RunConfig{Binary: os.Args[0]}); !errors.Is(err, context.Canceled) {
		t.Errorf("start with cancelled context = %v", err)
	}
}

func TestStartErrors(t *testing.T) {
	if _, err := Start(context.Background(), RunConfig{}); err == nil {
		t.Error("empty binary accepted")
	}
	if _, err := Start(context.Background(), RunConfig{Binary: "does-not-exist-openttd"}); err == nil {
		t.Error("missing binary accepted")
	}
}

func TestRunnerMetrics(t *testing.T) {
	r, c := startHelper(t, "busy", func(cfg *RunConfig) {
		cfg.MetricsInterval = 100 * time.Millisecond
		var mu sync.Mutex
		var seen []Metrics
		cfg.OnMetrics = func(m Metrics) {
			mu.Lock()
			defer mu.Unlock()
			seen = append(seen, m)
			if len(seen) == 4 {
				// Report through the output callback to avoid a second capture.
				var maxCPU float64
				var rss uint64
				for _, s := range seen {
					maxCPU, rss = max(maxCPU, s.CPUPercent), max(rss, s.MemoryBytes)
				}
				cfg.OnOutput("metrics", fmt.Sprintf("%t %t", maxCPU > 10, rss > 0))
			}
		}
	})
	eventually(t, "metrics", func() bool { return len(c.stream("metrics")) == 1 })
	want := "false false" // the sampler is a no-op
	if runtime.GOOS == "linux" {
		want = "true true"
	}
	if got := c.stream("metrics")[0]; got != want {
		t.Errorf("cpu busy, rss > 0 = %s, want %s", got, want)
	}
	if err := r.Stop(context.Background(), 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
}

func TestRingBuffer(t *testing.T) {
	r := NewRingBuffer(3)
	if e := r.Entries(); e == nil || len(e) != 0 {
		t.Fatalf("empty buffer entries = %#v", e)
	}
	for i := 1; i <= 5; i++ {
		e := r.Append("stdout", "process", fmt.Sprint(i))
		if e.ID != uint64(i) || e.Timestamp.Location() != time.UTC {
			t.Fatalf("entry %d = %+v", i, e)
		}
	}
	check := func(want ...string) {
		t.Helper()
		var got []string
		for _, e := range r.Entries() {
			got = append(got, e.Line)
		}
		if !slices.Equal(got, want) {
			t.Errorf("lines = %q, want %q", got, want)
		}
	}
	check("3", "4", "5")
	r.Entries()[0].Line = "mutated"
	check("3", "4", "5")
	r.Clear()
	check()
	if e := r.Append("system", "system", "x"); e.ID != 6 {
		t.Errorf("ID after Clear = %d, want 6", e.ID)
	}
	check("x")
	if got := NewRingBuffer(0).cap; got != DefaultRingCapacity {
		t.Errorf("default capacity = %d", got)
	}
}

func TestRingBufferConcurrent(t *testing.T) {
	r := NewRingBuffer(50)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 200 {
				r.Append("stdout", "process", "x")
				r.Entries()
			}
		})
	}
	wg.Wait()
	entries := r.Entries()
	if len(entries) != 50 || entries[49].ID != 1600 {
		t.Fatalf("len = %d, last = %+v", len(entries), entries[len(entries)-1])
	}
	for i := 1; i < len(entries); i++ {
		if entries[i].ID != entries[i-1].ID+1 {
			t.Fatalf("IDs not consecutive at %d", i)
		}
	}
}
