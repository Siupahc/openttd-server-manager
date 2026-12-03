//go:build integration

// Tests against a real OpenTTD 15.3 dedicated server.
//
//	go test -tags integration -v ./internal/openttd/admin/
//
// By default every test starts, and removes, its own server container from the
// image OPENTTD_TEST_IMAGE (default openttd-manager:m0-test). Set
// OPENTTD_ADMIN_ADDR and OPENTTD_ADMIN_PASSWORD to use a running server
// instead; the parts that need control over the container are then skipped.
package admin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	itServerName = "M1C Integration"
	itPlayerName = "m1c-player"
	itStartYear  = 1962
)

type itServer struct {
	addr      string
	password  string
	container string // empty for an external server
}

func docker(t *testing.T, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func randomHex(t *testing.T, bytes int) string {
	t.Helper()
	b := make([]byte, bytes)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// startContainer runs a dedicated server whose network settings are the
// defaults, apart from the admin password.
//
// The [version] section of openttd.cfg matters: without ini_version OpenTTD
// takes the file for one that predates secrets.cfg and private.cfg and ignores
// both, which leaves the admin port closed.
func startContainer(t *testing.T, password string) itServer {
	t.Helper()
	image := os.Getenv("OPENTTD_TEST_IMAGE")
	if image == "" {
		image = "openttd-manager:m0-test"
	}
	if out, err := docker(t, "image", "inspect", "--format", "{{.Id}}", image); err != nil {
		t.Skipf("docker image %s is not available: %v: %s", image, err, out)
	}

	name := "ottd-admin-it-" + randomHex(t, 4)
	script := fmt.Sprintf(`set -e
mkdir -p /tmp/ottd /tmp/client
cd /tmp/ottd
printf '[version]\nini_version = 7\n\n[network]\nserver_admin_port = 3977\n\n[game_creation]\nstarting_year = %d\nmap_x = 7\nmap_y = 8\nlandscape = arctic\n' > openttd.cfg
printf '[network]\nadmin_password = %%s\n' "$ADMIN_PASSWORD" > secrets.cfg
printf '[network]\nserver_name = %s\n' > private.cfg
printf '[version]\nini_version = 7\n' > /tmp/client/openttd.cfg
printf '[network]\nclient_name = %s\n' > /tmp/client/private.cfg
exec /usr/local/bin/openttd -D -x -c /tmp/ottd/openttd.cfg`, itStartYear, itServerName, itPlayerName)

	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := docker(t, "logs", "--tail", "60", name)
			t.Logf("server log:\n%s", logs)
		}
		if out, err := docker(t, "rm", "-f", name); err != nil {
			t.Errorf("remove container %s: %v: %s", name, err, out)
		}
	})
	if out, err := docker(t, "run", "-d", "--name", name, "-e", "ADMIN_PASSWORD="+password,
		"-p", "127.0.0.1::3977", "--entrypoint", "sh", image, "-c", script); err != nil {
		t.Fatalf("start container: %v: %s", err, out)
	}
	out, err := docker(t, "port", name, "3977/tcp")
	if err != nil {
		t.Fatalf("find admin port: %v: %s", err, out)
	}
	addr, _, _ := strings.Cut(out, "\n")
	return itServer{addr: strings.TrimSpace(addr), password: password, container: name}
}

func startServer(t *testing.T) itServer {
	t.Helper()
	if addr := os.Getenv("OPENTTD_ADMIN_ADDR"); addr != "" {
		return itServer{addr: addr, password: os.Getenv("OPENTTD_ADMIN_PASSWORD")}
	}
	return startContainer(t, randomHex(t, 16))
}

func (s itServer) config() Config {
	return Config{
		Addr:     s.addr,
		Password: s.password,
		Logger:   slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})),
	}
}

// connectWhenReady retries while the server is still starting. Docker accepts
// connections on a published port before anything listens inside.
func connectWhenReady(t *testing.T, cfg Config) *Client {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		c, err := Connect(ctx, cfg)
		cancel()
		if err == nil {
			t.Cleanup(func() { c.Close() })
			return c
		}
		if errors.Is(err, ErrAuthFailed) || time.Now().After(deadline) {
			t.Fatalf("connect: %v", err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// recorder consumes the events of a client so that tests can wait for them.
type recorder struct {
	mu      sync.Mutex
	events  []Event
	changed chan struct{} // closed and replaced on every change
}

func record(c *Client) *recorder {
	r := &recorder{changed: make(chan struct{})}
	go func() {
		for e := range c.Events() {
			r.mu.Lock()
			r.events = append(r.events, e)
			close(r.changed)
			r.changed = make(chan struct{})
			r.mu.Unlock()
		}
	}()
	return r
}

// mark returns the position after the events received so far.
func (r *recorder) mark() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

// await returns the first event of type T from position from on that satisfies
// match.
func await[T Event](t *testing.T, r *recorder, from int, what string, match func(T) bool) T {
	t.Helper()
	timeout := time.After(30 * time.Second)
	next := from
	for {
		r.mu.Lock()
		for ; next < len(r.events); next++ {
			if e, ok := r.events[next].(T); ok && (match == nil || match(e)) {
				r.mu.Unlock()
				t.Logf("event %s: %+v", what, e)
				return e
			}
		}
		changed := r.changed
		r.mu.Unlock()
		select {
		case <-changed:
		case <-timeout:
			r.mu.Lock()
			defer r.mu.Unlock()
			for _, e := range r.events[from:] {
				t.Logf("received %T %+v", e, e)
			}
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func consoleContains(substr string) func(ConsoleEvent) bool {
	return func(e ConsoleEvent) bool { return strings.Contains(e.Message, substr) }
}

func output(lines []RconLine) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.Output)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestIntegrationOpenTTD(t *testing.T) {
	server := startServer(t)
	c := connectWhenReady(t, server.config())
	events := record(c)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	rcon := func(t *testing.T, command string) string {
		t.Helper()
		lines, err := c.Rcon(ctx, command)
		if err != nil {
			t.Fatalf("rcon %q: %v", command, err)
		}
		out := output(lines)
		t.Logf("rcon %q (%d lines):\n%s", command, len(lines), out)
		return out
	}
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// step runs a subtest and stops the whole test when it fails, because
	// the steps share one session.
	step := func(name string, fn func(t *testing.T)) {
		if !t.Run(name, fn) {
			t.FailNow()
		}
	}

	step("welcome", func(t *testing.T) {
		w := c.Welcome()
		t.Logf("protocol %d, welcome %+v, start date %s", c.ProtocolVersion(), w, FormatDate(w.StartDate))
		t.Logf("supported frequencies %v", c.SupportedFrequencies())
		if !strings.Contains(w.Version, "15.3") || !w.Dedicated {
			t.Fatalf("unexpected server: %+v", w)
		}
		if c.ProtocolVersion() != 3 {
			t.Fatalf("protocol version %d", c.ProtocolVersion())
		}
		for typ, want := range mockFrequencies {
			if got := c.SupportedFrequencies()[UpdateType(typ)]; got != want {
				t.Errorf("update type %d: frequencies %#x, mock assumes %#x", typ, got, want)
			}
		}
		if server.container != "" {
			if w.ServerName != itServerName || w.MapWidth != 128 || w.MapHeight != 256 ||
				w.Landscape != LandscapeArctic || FormatDate(w.StartDate) != "1962-01-01" {
				t.Fatalf("welcome does not match the configuration: %+v", w)
			}
		}
	})

	step("wrong password", func(t *testing.T) {
		cfg := server.config()
		cfg.Password = "definitely-wrong"
		_, err := Connect(ctx, cfg)
		t.Logf("error: %v", err)
		if !errors.Is(err, ErrAuthFailed) {
			t.Fatalf("got %v, want ErrAuthFailed", err)
		}
	})

	step("secure login is the only way in", func(t *testing.T) {
		if out := rcon(t, "setting network.allow_insecure_admin_login"); !strings.Contains(out, "is 'false'") {
			t.Fatalf("server is not running with the default: %q", out)
		}
	})

	step("subscribe and poll", func(t *testing.T) {
		must(t, c.Subscribe(ctx, UpdateConsole, FrequencyAutomatic))
		must(t, c.Subscribe(ctx, UpdateDate, FrequencyDaily))
		must(t, c.Subscribe(ctx, UpdateClientInfo, FrequencyAutomatic))
		must(t, c.Subscribe(ctx, UpdateCompanyInfo, FrequencyAutomatic))
		must(t, c.Subscribe(ctx, UpdateChat, FrequencyAutomatic))

		from := events.mark()
		must(t, c.Poll(ctx, UpdateDate, 0))
		date := await[DateEvent](t, events, from, "date", nil)
		if server.container != "" && date.Time().Year() != itStartYear {
			t.Fatalf("date %s, want a day in %d", date, itStartYear)
		}
		must(t, c.Poll(ctx, UpdateClientInfo, PollAll))
		self := await(t, events, from, "server client info", func(e ClientInfoEvent) bool { return e.ClientID == ServerClientID })
		if self.CompanyID != CompanySpectator {
			t.Errorf("server client plays company %d", self.CompanyID)
		}
		// The daily subscription pushes further dates on its own.
		await(t, events, from, "daily date", func(e DateEvent) bool { return e.Date > date.Date })
	})

	step("rcon", func(t *testing.T) {
		if out := rcon(t, "server_info"); !strings.Contains(out, "Current/maximum clients") {
			t.Fatalf("server_info: %q", out)
		}
		from := events.mark()
		rcon(t, "pause")
		// Pausing is a queued game command: the notice arrives afterwards.
		await(t, events, from, "pause notice", consoleContains("paused"))
		if out := rcon(t, "pause"); !strings.Contains(out, "Game is already paused.") {
			t.Fatalf("second pause: %q", out)
		}
		from = events.mark()
		rcon(t, "unpause")
		await(t, events, from, "unpause notice", consoleContains("unpaused"))
		if out := rcon(t, "unpause"); !strings.Contains(out, "Game is already unpaused.") {
			t.Fatalf("second unpause: %q", out)
		}
		if lines, err := c.Rcon(ctx, "help"); err != nil || len(lines) < 5 {
			t.Fatalf("help: %d lines, %v", len(lines), err)
		}
		if out := rcon(t, `echo "héllo wörld"`); !strings.Contains(out, "héllo wörld") {
			t.Fatalf("utf-8 echo: %q", out)
		}
		long := "echo " + strings.Repeat("a", MaxRconCommandLength-5)
		if out := rcon(t, long); strings.Count(out, "a") != MaxRconCommandLength-5 {
			t.Fatalf("longest command was not echoed completely: %d bytes", len(out))
		}
	})

	step("concurrent rcon and ping", func(t *testing.T) {
		var wg sync.WaitGroup
		for i := range 50 {
			wg.Add(2)
			go func() {
				defer wg.Done()
				token := fmt.Sprintf("token-%03d", i)
				lines, err := c.Rcon(ctx, "echo "+token)
				if err != nil || len(lines) != 1 || lines[0].Output != token {
					t.Errorf("%s: %v %v", token, lines, err)
				}
			}()
			go func() {
				defer wg.Done()
				if err := c.Ping(ctx, uint32(0xC0DE0000+i)); err != nil {
					t.Errorf("ping %d: %v", i, err)
				}
			}()
		}
		wg.Wait()
	})

	step("ping", func(t *testing.T) {
		start := time.Now()
		must(t, c.Ping(ctx, 0xDEADBEEF))
		t.Logf("pong after %v", time.Since(start))
	})

	step("chat", func(t *testing.T) {
		from := events.mark()
		must(t, c.SendChat(ctx, ActionChat, DestBroadcast, 0, "hello from the manager ✓"))
		await(t, events, from, "chat on console", consoleContains("hello from the manager ✓"))
		must(t, c.SendChat(ctx, ActionServerMessage, DestBroadcast, 0, "maintenance soon"))
		await(t, events, from, "server message on console", consoleContains("maintenance soon"))
		must(t, c.Ping(ctx, 1)) // still connected
	})

	step("companies", func(t *testing.T) {
		from := events.mark()
		rcon(t, "start_ai")
		created := await[CompanyNewEvent](t, events, from, "company new", nil)
		info := await(t, events, from, "company info", func(e CompanyInfoEvent) bool { return e.CompanyID == created.CompanyID })
		if !info.IsAI || info.Name == "" || info.InauguratedYear < itStartYear-1 {
			t.Errorf("company info: %+v", info)
		}
		from = events.mark()
		must(t, c.Poll(ctx, UpdateCompanyInfo, PollAll))
		polled := await(t, events, from, "polled company", func(e CompanyInfoEvent) bool { return e.CompanyID == created.CompanyID })
		if polled.Name != info.Name || !polled.IsAI {
			t.Errorf("polled company: %+v", polled)
		}
		from = events.mark()
		rcon(t, fmt.Sprintf("stop_ai %d", created.CompanyID+1))
		removed := await(t, events, from, "company remove", func(e CompanyRemoveEvent) bool { return e.CompanyID == created.CompanyID })
		if removed.Reason != CompanyRemovedManually {
			t.Errorf("remove reason %d", removed.Reason)
		}
	})

	step("player joins and leaves", func(t *testing.T) {
		if server.container == "" {
			t.Skip("needs the test container")
		}
		from := events.mark()
		// A second OpenTTD with null drivers is a headless game client.
		if out, err := docker(t, "exec", "-d", server.container, "sh", "-c",
			"echo $$ > /tmp/client/pid; exec /usr/local/bin/openttd -v null:ticks=1000000000 -s null -m null -x "+
				"-c /tmp/client/openttd.cfg -n 127.0.0.1:3979 > /tmp/client/log 2>&1"); err != nil {
			t.Fatalf("start client: %v: %s", err, out)
		}
		info := await(t, events, from, "player info", func(e ClientInfoEvent) bool { return e.Name == itPlayerName })
		await(t, events, from, "player join", func(e ClientJoinEvent) bool { return e.ClientID == info.ClientID })
		await(t, events, from, "player company", func(e ClientUpdateEvent) bool {
			return e.ClientID == info.ClientID && e.CompanyID != CompanyJoining && e.CompanyID != CompanySpectator
		})
		if info.Hostname != "127.0.0.1" {
			t.Errorf("player info: %+v", info)
		}
		// Give the client a moment to settle in, then pull the plug.
		time.Sleep(2 * time.Second)
		if out, err := docker(t, "exec", server.container, "sh", "-c", "kill -9 $(cat /tmp/client/pid)"); err != nil {
			t.Fatalf("stop client: %v: %s", err, out)
		}
		deadline := time.After(60 * time.Second)
		for gone := false; !gone; {
			events.mu.Lock()
			for _, e := range events.events[from:] {
				switch e := e.(type) {
				case ClientQuitEvent:
					gone = gone || e.ClientID == info.ClientID
				case ClientErrorEvent:
					gone = gone || e.ClientID == info.ClientID
				}
			}
			changed := events.changed
			events.mu.Unlock()
			if gone {
				break
			}
			select {
			case <-changed:
			case <-deadline:
				t.Fatal("the player never left")
			}
		}
		events.mu.Lock()
		defer events.mu.Unlock()
		for _, e := range events.events[from:] {
			switch e.(type) {
			case ConsoleEvent, DateEvent:
			default:
				t.Logf("player session: %T %+v", e, e)
			}
		}
	})

	step("new game keeps the session", func(t *testing.T) {
		from := events.mark()
		rcon(t, "newgame 12345")
		await[NewGameEvent](t, events, from, "new game", nil)
		welcome := await[WelcomeEvent](t, events, from, "new welcome", nil)
		if welcome.Seed != 12345 || c.Welcome().Seed != 12345 {
			t.Fatalf("seed %d / %d", welcome.Seed, c.Welcome().Seed)
		}
		if out := rcon(t, "server_info"); !strings.Contains(out, "Current/maximum clients") {
			t.Fatalf("server_info after new game: %q", out)
		}
	})

	step("close", func(t *testing.T) {
		start := time.Now()
		must(t, c.Close())
		must(t, c.Close())
		t.Logf("closed in %v, %d events, %d dropped", time.Since(start), events.mark(), c.Dropped())
		end := await[DisconnectEvent](t, events, 0, "disconnect", nil)
		if !errors.Is(end.Err, ErrClosed) {
			t.Fatalf("disconnect error: %v", end.Err)
		}
		if _, err := c.Rcon(ctx, "server_info"); !errors.Is(err, ErrClosed) {
			t.Fatalf("rcon after close: %v", err)
		}
	})

	step("server shutdown", func(t *testing.T) {
		if server.container == "" {
			t.Skip("will not shut down an external server")
		}
		second := connectWhenReady(t, server.config())
		secondEvents := record(second)
		lines, err := second.Rcon(ctx, "quit")
		t.Logf("rcon quit: %v %v", lines, err)
		end := await[DisconnectEvent](t, secondEvents, 0, "disconnect", nil)
		if !errors.Is(end.Err, ErrClosed) {
			t.Fatalf("disconnect error: %v", end.Err)
		}
		secondEvents.mu.Lock()
		defer secondEvents.mu.Unlock()
		for _, e := range secondEvents.events {
			t.Logf("shutdown session: %T %+v", e, e)
		}
	})
}

// OpenTTD stores at most MaxPasswordLength bytes of admin_password, which is
// why Connect refuses longer ones. Whoever generates passwords has to stay
// within that.
func TestIntegrationPasswordLength(t *testing.T) {
	if os.Getenv("OPENTTD_ADMIN_ADDR") != "" {
		t.Skip("needs to configure its own server")
	}
	long := randomHex(t, 20) // 40 bytes
	server := startContainer(t, long)

	truncated := server.config()
	truncated.Password = long[:MaxPasswordLength]
	c := connectWhenReady(t, truncated)
	t.Logf("the first %d bytes of a %d byte admin_password authenticate", MaxPasswordLength, len(long))
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
}
