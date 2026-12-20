//go:build integration

// Tests of the manager against a real OpenTTD dedicated server.
//
//	go test -tags integration -v -run Integration ./internal/server/
//
// On Linux with OpenTTD installed (OPENTTD_BIN or "openttd" in PATH) the tests
// run natively. Everywhere else they cross compile themselves and run inside
// the container image OPENTTD_TEST_IMAGE (default openttd-manager:m0-test).
package server

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/process"
)

const (
	itInContainerEnv = "OPENTTD_SERVER_IT_IN_CONTAINER"
	itPlayerName     = "m1d-player"
)

// itBinary returns the native OpenTTD binary, or runs the calling test in a
// container and reports false.
func itBinary(t *testing.T) (string, bool) {
	t.Helper()
	if runtime.GOOS == "linux" {
		if path, err := exec.LookPath(cmp.Or(os.Getenv("OPENTTD_BIN"), "openttd")); err == nil {
			return path, true
		}
	}
	if os.Getenv(itInContainerEnv) != "" {
		t.Fatal("no OpenTTD binary inside the container")
	}
	runInContainer(t)
	return "", false
}

// itVersion returns the release of the OpenTTD binary.
func itVersion(t *testing.T, binary string) string {
	t.Helper()
	out, err := exec.Command(binary, "-h").CombinedOutput()
	for line := range strings.Lines(string(out)) {
		if version, ok := strings.CutPrefix(strings.TrimSpace(line), "OpenTTD "); ok {
			return version
		}
	}
	t.Fatalf("%s -h does not tell its version: %v: %s", binary, err, out)
	return ""
}

func runInContainer(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	image := cmp.Or(os.Getenv("OPENTTD_TEST_IMAGE"), "openttd-manager:m0-test")
	if out, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", image).CombinedOutput(); err != nil {
		t.Skipf("no native OpenTTD and docker image %s is not available: %v: %s", image, err, out)
	}

	dir := tempDir(t)
	if err := os.Chmod(dir, 0o755); err != nil { // the image runs as another user
		t.Fatal(err)
	}
	build := exec.CommandContext(ctx, "go", "test", "-c", "-tags", "integration", "-o", filepath.Join(dir, "server.test"), ".")
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("cross compile the tests: %v: %s", err, out)
	}

	name := fmt.Sprintf("ottd-server-it-%d-%d", os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() {
		// Normally gone already thanks to --rm.
		_ = exec.Command("docker", "rm", "-f", name).Run()
	})
	run := exec.CommandContext(ctx, "docker", "run", "--rm", "--name", name,
		"-v", dir+":/it:ro", "-e", itInContainerEnv+"=1", "--entrypoint", "/it/server.test", image,
		"-test.v", "-test.timeout=6m", "-test.run=^"+t.Name()+"$")
	out, err := run.CombinedOutput()
	t.Logf("inside %s:\n%s", image, out)
	if err != nil {
		t.Fatalf("tests in the container: %v", err)
	}
	if !bytes.Contains(out, []byte("--- PASS: "+t.Name())) {
		t.Fatal("the test did not run in the container")
	}
}

func newRealHarness(t *testing.T, binary string) *harness {
	t.Helper()
	return newHarness(t, func(o *Options) {
		o.Config.OpenTTDBin = binary
		o.DefaultVersion = itVersion(t, binary)
		o.AdminDialer = nil
		o.Timing = Timing{MetricsInterval: 500 * time.Millisecond, RestartBackoff: []time.Duration{500 * time.Millisecond}}
		o.Logger = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
}

func dumpLogsOnFailure(t *testing.T, h *harness, id string) {
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		entries, err := h.m.Logs(id)
		if err != nil {
			return
		}
		for _, e := range entries {
			t.Logf("%4d %-8s %-8s %s", e.ID, e.Source, e.Origin, e.Line)
		}
	})
}

func readConfigFiles(t *testing.T, dir string) string {
	t.Helper()
	var all strings.Builder
	for _, name := range []string{"openttd.cfg", "private.cfg", "secrets.cfg"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		all.Write(data)
	}
	return all.String()
}

func TestIntegrationLifecycle(t *testing.T) {
	binary, native := itBinary(t)
	if !native {
		return
	}
	h := newRealHarness(t, binary)
	ctx := context.Background()
	v := h.create(t, CreateRequest{
		Name: "M1D Integration", RconPassword: "it-rcon", MapX: 7, MapY: 8,
		Landscape: "arctic", StartingYear: 1962, MaxClients: 8,
	}, "")
	dumpLogsOnFailure(t, h, v.ID)
	dir := filepath.Join(h.opts.Config.ServersDir(), v.ID)
	configs := readConfigFiles(t, dir)

	h.start(t, v.ID)
	r := h.await(t, v.ID, "admin connection", func(r RuntimeState) bool { return r.State == StateRunning && r.AdminConnected })
	t.Logf("runtime: %+v", r)
	if r.OpenTTDVersion != h.opts.DefaultVersion || r.MapWidth != 128 || r.MapHeight != 256 || r.Landscape != "arctic" ||
		!strings.HasPrefix(r.GameDate, "1962-") || r.PID <= 0 {
		t.Fatalf("runtime does not match the configuration: %+v", r)
	}
	// The daily date subscription moves the date on.
	first := r.GameDate
	h.await(t, v.ID, "next day", func(r RuntimeState) bool { return r.GameDate > first })
	eventually(t, "date event", func() bool { return len(h.rec.of(events.TypeServerDateChanged, v.ID)) > 0 })
	m := h.await(t, v.ID, "metrics", func(r RuntimeState) bool { return r.Metrics.MemoryBytes > 0 }).Metrics
	t.Logf("metrics: %+v", m)

	lines, err := h.m.RunCommand(ctx, v.ID, "server_info")
	if err != nil {
		t.Fatalf("server_info: %v", err)
	}
	var out strings.Builder
	for _, l := range lines {
		out.WriteString(l.Output + "\n")
	}
	t.Logf("server_info:\n%s", out.String())
	if !strings.Contains(out.String(), "Current/maximum clients") {
		t.Fatalf("unexpected server_info: %q", out.String())
	}
	h.awaitLog(t, v.ID, SourceCommand, "server_info")
	h.awaitLog(t, v.ID, SourceRcon, "Current/maximum clients")

	// A second OpenTTD with null drivers is a headless game client.
	before := h.logs(t, v.ID)
	mark := before[len(before)-1].ID
	clientDir := t.TempDir()
	for name, content := range map[string]string{
		"openttd.cfg": "[version]\nini_version = 7\n",
		"private.cfg": "[network]\nclient_name = " + itPlayerName + "\n",
	} {
		if err := os.WriteFile(filepath.Join(clientDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	client, err := process.Start(ctx, process.RunConfig{
		Binary: binary,
		Args: []string{"-v", "null:ticks=1000000000", "-s", "null", "-m", "null", "-x",
			"-c", filepath.Join(clientDir, "openttd.cfg"), "-n", fmt.Sprintf("127.0.0.1:%d", v.GamePort)},
		Dir: clientDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Stop(context.Background(), 0) })
	r = h.await(t, v.ID, "player", func(r RuntimeState) bool {
		return r.PlayerCount == 1 && r.Players[0].Name == itPlayerName && r.Players[0].CompanyID < 254
	})
	t.Logf("players: %+v", r.Players)
	if r.Players[0].ClientID == 1 || !strings.HasPrefix(r.Players[0].JoinDate, "1962-") {
		t.Errorf("player: %+v", r.Players[0])
	}
	h.awaitLog(t, v.ID, SourceConsole, itPlayerName)
	time.Sleep(time.Second)
	if err := client.Stop(ctx, 0); err != nil {
		t.Fatal(err)
	}
	h.await(t, v.ID, "player gone", func(r RuntimeState) bool { return r.PlayerCount == 0 })

	// With the admin console connected nothing is recorded twice.
	for _, e := range h.logs(t, v.ID) {
		if e.ID > mark && (e.Source == process.StreamStdout || e.Source == process.StreamStderr) {
			t.Errorf("process output recorded despite the admin console: %s %q", e.Source, e.Line)
		}
	}
	t.Logf("history:")
	for _, e := range h.logs(t, v.ID) {
		t.Logf("%4d %-8s %-8s %q", e.ID, e.Source, e.Origin, e.Line)
	}

	// "quit" over rcon is enough: no fallback to stdin or signals.
	start := time.Now()
	h.stop(t, v.ID)
	elapsed := time.Since(start)
	r = h.view(t, v.ID).Runtime
	t.Logf("stopped in %s: %+v", elapsed, r)
	if r.State != StateStopped || r.ExitCode == nil || *r.ExitCode != 0 || r.PID != 0 || r.AdminConnected {
		t.Fatalf("runtime after stop: %+v", r)
	}
	if elapsed >= h.m.timing.QuitTimeout {
		t.Errorf("stop took %s, the rcon quit did not work", elapsed)
	}
	if got := readConfigFiles(t, dir); got != configs {
		t.Errorf("OpenTTD rewrote the configuration despite -x:\n%s", got)
	}
	if info, err := os.Stat(filepath.Join(dir, "save", "autosave")); err != nil || !info.IsDir() {
		t.Errorf("OpenTTD does not use the server directory for its data: %v", err)
	}
	h.rec.awaitStates(t, v.ID, StateStarting, StateRunning, StateStopping, StateStopped)

	// The game was saved before the stop, and the next start resumes it.
	if files, err := h.m.ListSaves(v.ID); err != nil || !slices.Contains(savePaths(files), exitSavePath) {
		t.Fatalf("saves after the stop = %v, %v; want %s", savePaths(files), err, exitSavePath)
	}
	h.start(t, v.ID)
	h.awaitLog(t, v.ID, SourceSystem, "Loading latest autosave: "+exitSavePath)
	h.await(t, v.ID, "resumed", func(r RuntimeState) bool { return r.State == StateRunning && r.AdminConnected })
	h.stop(t, v.ID)

	if err := h.m.Delete(ctx, v.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("server directory still there: %v", err)
	}
}

func TestIntegrationSupervision(t *testing.T) {
	binary, native := itBinary(t)
	if !native {
		return
	}
	h := newRealHarness(t, binary)
	ctx := context.Background()
	connected := func(r RuntimeState) bool { return r.State == StateRunning && r.AdminConnected }

	// Two servers side by side, one of them restarted after being killed.
	a := h.create(t, CreateRequest{Name: "A", AutoRestart: true, MapX: 6, MapY: 6}, "")
	b := h.create(t, CreateRequest{Name: "B", MapX: 6, MapY: 6}, "")
	dumpLogsOnFailure(t, h, a.ID)
	h.start(t, a.ID)
	h.start(t, b.ID)
	old := h.await(t, a.ID, "A running", connected).PID
	h.await(t, b.ID, "B running", connected)

	victim, err := os.FindProcess(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := victim.Kill(); err != nil {
		t.Fatal(err)
	}
	r := h.await(t, a.ID, "A restarted", func(r RuntimeState) bool { return connected(r) && r.PID != old })
	t.Logf("restarted: %+v", r)
	h.rec.awaitStates(t, a.ID, StateStarting, StateRunning, StateCrashed, StateStarting, StateRunning)

	// The console command "exit" is a deliberate stop.
	if _, err := h.m.RunCommand(ctx, a.ID, "exit"); err != nil {
		t.Logf("exit: %v", err) // the server may hang up before answering
	}
	h.awaitState(t, a.ID, StateStopped)

	// Stopping while the map is still being generated.
	big := h.create(t, CreateRequest{Name: "Big", MapX: 11, MapY: 11}, "")
	dumpLogsOnFailure(t, h, big.ID)
	h.start(t, big.ID)
	h.awaitLog(t, big.ID, process.StreamStderr, "dbg:")
	start := time.Now()
	h.stop(t, big.ID)
	r = h.view(t, big.ID).Runtime
	t.Logf("stopped while starting in %s: %+v", time.Since(start), r)
	if r.State != StateStopped || r.PID != 0 {
		t.Errorf("runtime: %+v", r)
	}

	shutdownCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if err := h.m.Shutdown(shutdownCtx); err != nil {
		t.Fatal(err)
	}
	if r := h.view(t, b.ID).Runtime; r.State != StateStopped || r.ExitCode == nil || *r.ExitCode != 0 {
		t.Errorf("B after shutdown: %+v", r)
	}
}
