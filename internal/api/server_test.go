package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"openttd-server-manager/internal/auth"
	"openttd-server-manager/internal/backup"
	"openttd-server-manager/internal/bananas"
	"openttd-server-manager/internal/config"
	"openttd-server-manager/internal/db"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/newgrf"
	"openttd-server-manager/internal/server"
	"openttd-server-manager/internal/updates"
	"openttd-server-manager/internal/webhooks"
	"openttd-server-manager/internal/ws"
	"openttd-server-manager/web"
)

// fakeOpenTTDEnv makes the test binary impersonate "openttd -h".
const fakeOpenTTDEnv = "API_TEST_FAKE_OPENTTD"

func TestMain(m *testing.M) {
	switch os.Getenv(fakeOpenTTDEnv) {
	case "version":
		fmt.Print("OpenTTD 14.1\n\nCommand line options:\n  -h  help\n")
		os.Exit(1) // the exit status must not matter
	case "hang":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "dedicated":
		// The manager always passes -D first, the go tool never does.
		if len(os.Args) > 1 && os.Args[1] == "-D" {
			runFakeDedicated()
		}
	}
	os.Exit(m.Run())
}

func testConfig() config.Config {
	return config.Config{
		ListenAddr:     ":8080",
		DataDir:        "/data",
		OpenTTDBin:     "definitely-not-an-openttd-binary",
		PortRangeStart: 3979,
		PortRangeEnd:   3999,
		LogLevel:       "info",
		AdminPassword:  "hunter2",
	}
}

func builtFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":       {Data: []byte("<!doctype html><title>app</title>")},
		"favicon.svg":      {Data: []byte("<svg/>")},
		"assets/app-1a.js": {Data: []byte("console.log(1)")},
		".gitkeep":         {Data: []byte("keep")},
	}
}

const (
	testUser     = "admin"
	testPassword = "correct-horse-battery"
)

type testEnv struct {
	url     string
	srv     *httptest.Server
	bus     *events.Bus
	db      *sql.DB
	auth    *auth.Service
	servers *fakeServers
	// webhooks is only used without testOptions.webhooks.
	webhooks *fakeWebhooks
}

type testOptions struct {
	cfg        *config.Config
	files      fs.FS
	logger     *slog.Logger
	limit      LoginRateLimit
	setupToken string
	bananas    *bananas.Client
	updates    *updates.Checker
	// commands serves WebSocket console commands.
	commands ws.CommandHandler
	// servers builds the server service; nil selects a fakeServers.
	servers func(config.Config, *sql.DB, *events.Bus) ServerService
	// webhooks builds the webhook service; nil selects a fakeWebhooks.
	webhooks func(*sql.DB, *events.Bus) WebhookService
}

func newTestEnv(t *testing.T, o testOptions) *testEnv {
	t.Helper()
	if o.cfg == nil {
		cfg := testConfig()
		o.cfg = &cfg
	}
	if o.files == nil {
		o.files = builtFS()
	}
	if o.logger == nil {
		o.logger = slog.New(slog.DiscardHandler)
	}
	conn, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	if err := db.Migrate(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	authSvc, err := auth.NewService(conn, auth.Options{
		Logger:     o.logger,
		HashParams: &auth.ArgonParams{Memory: 64, Time: 1, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus(o.logger)
	t.Cleanup(bus.Close)
	env := &testEnv{bus: bus, db: conn, auth: authSvc, servers: &fakeServers{}}
	var service ServerService = env.servers
	if o.servers != nil {
		service = o.servers(*o.cfg, conn, bus)
	}
	hub, err := ws.NewHub(ws.Options{
		Bus: bus, Version: "9.9.9", Logger: o.logger, Commands: o.commands,
		// As wired up in cmd/server.
		SessionExtractor: func(r *http.Request) (string, time.Time) {
			session, _ := auth.SessionFromContext(r.Context())
			return session.TokenHash, session.ExpiresAt
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	env.webhooks = &fakeWebhooks{}
	var webhookService WebhookService = env.webhooks
	if o.webhooks != nil {
		webhookService = o.webhooks(conn, bus)
	}
	api, err := New(Options{
		Config: *o.cfg, WebSocket: hub, WebFS: o.files, Version: "9.9.9", Logger: o.logger,
		Auth: authSvc, SetupToken: o.setupToken, Servers: service, Webhooks: webhookService,
		LoginRateLimit: o.limit, Bananas: o.bananas, Updates: o.updates, MaxUploadBytes: testMaxUpload,
	})
	if err != nil {
		t.Fatal(err)
	}
	env.srv = httptest.NewServer(api.Handler())
	env.url = env.srv.URL
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := hub.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		env.srv.Close()
	})
	return env
}

// client returns an HTTP client with its own, empty cookie jar.
func (e *testEnv) client(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar, Transport: e.srv.Client().Transport}
}

// login creates the admin account and returns a client holding a session.
func (e *testEnv) login(t *testing.T) *http.Client {
	t.Helper()
	client := e.client(t)
	resp, body := send(t, client, http.MethodPost, e.url+"/api/v1/auth/setup", credentials(testUser, testPassword))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup: status %d, body %s", resp.StatusCode, body)
	}
	return client
}

func credentials(username, password string) string {
	return fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
}

func send(t *testing.T, client *http.Client, method, url, payload string) (*http.Response, string) {
	t.Helper()
	var reader io.Reader
	if payload != "" {
		reader = strings.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(body)
}

func do(t *testing.T, method, url string) (*http.Response, string) {
	t.Helper()
	return send(t, http.DefaultClient, method, url, "")
}

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return v
}

func expectError(t *testing.T, resp *http.Response, body string, status int, code string) {
	t.Helper()
	if resp.StatusCode != status {
		t.Errorf("status = %d, want %d", resp.StatusCode, status)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	got := decode[ErrorResponse](t, body)
	if got.Error.Code != code || got.Error.Message == "" {
		t.Errorf("error = %+v, want code %s", got.Error, code)
	}
}

type route struct{ method, path string }

// expectRoutesRequireAuth checks that routes reject anonymous requests and
// unknown methods, without reaching a fake service.
func expectRoutesRequireAuth(t *testing.T, env *testEnv, client *http.Client, routes []route) {
	t.Helper()
	for _, route := range routes {
		resp, body := do(t, route.method, env.url+route.path)
		expectError(t, resp, body, http.StatusUnauthorized, CodeUnauthorized)
		resp, body = send(t, client, "TRACE", env.url+route.path, "")
		expectError(t, resp, body, http.StatusMethodNotAllowed, CodeMethodNotAllowed)
		if resp.Header.Get("Allow") == "" {
			t.Errorf("%s: no Allow header", route.path)
		}
	}
	if calls := append(env.servers.recorded(), env.webhooks.recorded()...); len(calls) != 0 {
		t.Errorf("calls = %q", calls)
	}
}

// patientTempDir is t.TempDir with patience: on Windows a file system filter may
// briefly hold freshly written files, which makes removing their directory fail.
func patientTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ottd-api-test-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		var err error
		for range 100 {
			if err = os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Errorf("remove %s: %v", dir, err)
	})
	return dir
}

// newRealEnv serves the API on top of the real manager and stores, with an
// optional content client.
func newRealEnv(t *testing.T, client *bananas.Client) *testEnv {
	t.Helper()
	cfg := testConfig()
	cfg.DataDir = patientTempDir(t)
	logger := newTextLogger(&syncBuffer{})
	var manager *server.Manager
	return newTestEnv(t, testOptions{
		cfg:     &cfg,
		bananas: client,
		servers: func(cfg config.Config, conn *sql.DB, bus *events.Bus) ServerService {
			library, err := newgrf.NewStore(cfg.NewGRFsDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := library.Close(); err != nil {
					t.Error(err)
				}
			})
			backups, err := backup.NewStore(conn, cfg.BackupsDir(), logger)
			if err != nil {
				t.Fatal(err)
			}
			manager, err = server.NewManager(server.Options{
				Config: cfg, DB: conn, Bus: bus, Logger: logger, NewGRFs: library, Backups: backups,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := manager.Shutdown(ctx); err != nil {
					t.Errorf("manager shutdown: %v", err)
				}
			})
			return manager
		},
		webhooks: func(conn *sql.DB, bus *events.Bus) WebhookService {
			store, err := webhooks.NewStore(conn)
			if err != nil {
				t.Fatal(err)
			}
			dispatcher, err := webhooks.NewDispatcher(webhooks.DispatcherOptions{
				Store: store, Bus: bus, ServerName: manager.ServerName, Logger: logger,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := dispatcher.Shutdown(ctx); err != nil {
					t.Error(err)
				}
			})
			return struct {
				*webhooks.Store
				*webhooks.Dispatcher
			}{store, dispatcher}
		},
	})
}

func TestNewValidatesOptions(t *testing.T) {
	t.Parallel()
	valid := Options{
		WebSocket: http.NotFoundHandler(), WebFS: builtFS(),
		Auth: &auth.Service{}, Servers: &fakeServers{}, Webhooks: &fakeWebhooks{},
	}
	if _, err := New(valid); err != nil {
		t.Fatalf("valid options: %v", err)
	}
	for name, breakIt := range map[string]func(*Options){
		"websocket handler": func(o *Options) { o.WebSocket = nil },
		"web filesystem":    func(o *Options) { o.WebFS = nil },
		"auth service":      func(o *Options) { o.Auth = nil },
		"server service":    func(o *Options) { o.Servers = nil },
		"webhook service":   func(o *Options) { o.Webhooks = nil },
	} {
		opts := valid
		breakIt(&opts)
		if _, err := New(opts); err == nil {
			t.Errorf("missing %s: expected an error", name)
		}
	}
}

func TestHealth(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	resp, body := do(t, http.MethodGet, env.url+"/api/health")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if got := strings.TrimSpace(body); got != `{"status":"ok","version":"9.9.9"}` {
		t.Errorf("body = %s", got)
	}
}

func TestSystemInfo(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	resp, body := send(t, env.login(t), http.MethodGet, env.url+"/api/v1/system/info", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if strings.Contains(body, "hunter2") {
		t.Error("response leaks the admin password")
	}
	fields := decode[map[string]any](t, body)
	for _, key := range []string{"version", "goVersion", "os", "arch", "openttdBin", "openttdAvailable",
		"openttdVersion", "dataDir", "portRange", "uptimeSeconds"} {
		if _, ok := fields[key]; !ok {
			t.Errorf("missing field %q", key)
		}
	}
	got := decode[SystemInfo](t, body)
	want := SystemInfo{
		Version:    "9.9.9",
		GoVersion:  runtime.Version(),
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		OpenTTDBin: "definitely-not-an-openttd-binary",
		DataDir:    "/data",
		PortRange:  PortRange{Start: 3979, End: 3999},
		Update:     updates.Status{CurrentVersion: "9.9.9"},
	}
	want.UptimeSeconds = got.UptimeSeconds
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestSystemUpdateCheck(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	tag, hits := "v10.0.0", 0
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		hits++
		fmt.Fprintf(w, `{"tag_name":%q,"html_url":"https://example.com/r"}`, tag)
	}))
	t.Cleanup(github.Close)
	env := newTestEnv(t, testOptions{updates: updates.NewChecker(updates.Options{
		CurrentVersion: "9.9.9", Repo: "owner/repo", APIBaseURL: github.URL,
	})})
	client := env.login(t)

	for range 2 { // the second answer is cached
		_, body := send(t, client, http.MethodGet, env.url+"/api/v1/system/info", "")
		if got := decode[SystemInfo](t, body).Update; !got.Enabled || !got.UpdateAvailable || got.LatestVersion != "v10.0.0" {
			t.Errorf("update = %+v", got)
		}
	}
	mu.Lock()
	tag = "v11.0.0"
	mu.Unlock()
	_, body := send(t, client, http.MethodPost, env.url+"/api/v1/system/check-update", "")
	if got := decode[updates.Status](t, body); got.LatestVersion != "v11.0.0" {
		t.Errorf("forced check = %+v", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 2 {
		t.Errorf("requests = %d, want 2", hits)
	}
}

func TestUpdateCheckRouteRequiresAuthAndMethods(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	expectRoutesRequireAuth(t, env, client, []route{
		{http.MethodPost, "/api/v1/system/check-update"},
	})
}

func TestUpdateCheckWithoutChecker(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	resp, body := send(t, client, http.MethodPost, env.url+"/api/v1/system/check-update", "")
	want := updates.Status{CurrentVersion: "9.9.9"}
	if got := decode[updates.Status](t, body); resp.StatusCode != 200 || got != want {
		t.Errorf("check = %d %+v", resp.StatusCode, got)
	}
}

func TestSystemInfoWithBinary(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeOpenTTDEnv, "version")
	cfg := testConfig()
	cfg.OpenTTDBin = self
	env := newTestEnv(t, testOptions{cfg: &cfg})
	client := env.login(t)

	// The second request is answered from the cache.
	for range 2 {
		_, body := send(t, client, http.MethodGet, env.url+"/api/v1/system/info", "")
		got := decode[SystemInfo](t, body)
		if !got.OpenTTDAvailable || got.OpenTTDVersion != "OpenTTD 14.1" {
			t.Errorf("available = %v, version = %q", got.OpenTTDAvailable, got.OpenTTDVersion)
		}
	}
}

func TestHangingBinaryTimesOut(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeOpenTTDEnv, "hang")
	start := time.Now()
	p := newOpenTTDProbe(self, slog.New(slog.DiscardHandler))
	p.timeout = 80 * time.Millisecond
	available, version := p.check(t.Context())
	if !available || version != "" {
		t.Errorf("available = %v, version = %q", available, version)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("probe took %v", elapsed)
	}
}

func TestParseVersion(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"OpenTTD 14.1\n\nCommand line options:": "OpenTTD 14.1",
		"warning\r\n  OpenTTD 15.0-beta1\r\n":   "OpenTTD 15.0-beta1",
		"OpenTTD dedicated server\nno revision": "",
		"":                                      "",
	}
	for in, want := range tests {
		if got := parseVersion(in); got != want {
			t.Errorf("parseVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUnknownAPIPaths(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	for _, p := range []string{"/api", "/api/", "/api/nope", "/api/v1/nope", "/api/health/x"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			resp, body := do(t, method, env.url+p)
			expectError(t, resp, body, http.StatusNotFound, CodeNotFound)
		}
	}
}

func TestMethodNotAllowed(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	for _, p := range []string{"/api/health", "/api/v1/system/info", "/api/ws", "/", "/servers"} {
		resp, body := do(t, http.MethodPost, env.url+p)
		expectError(t, resp, body, http.StatusMethodNotAllowed, CodeMethodNotAllowed)
	}
}

func TestSPA(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	const index = "<!doctype html><title>app</title>"
	tests := []struct{ path, body, contentType, cache string }{
		{"/", index, "text/html", "no-cache"},
		{"/index.html", index, "text/html", "no-cache"},
		{"/servers/abc/console", index, "text/html", "no-cache"},
		{"/assets", index, "text/html", "no-cache"},
		{"/.gitkeep", index, "text/html", "no-cache"},
		{"/..%2f..%2fgo.mod", index, "text/html", "no-cache"},
		{"/apiary", index, "text/html", "no-cache"},
		{"/favicon.svg", "<svg/>", "image/svg+xml", "no-cache"},
		{"/assets/app-1a.js", "console.log(1)", "text/javascript", "immutable"},
	}
	for _, tc := range tests {
		resp, body := do(t, http.MethodGet, env.url+tc.path)
		if resp.StatusCode != http.StatusOK || body != tc.body {
			t.Errorf("%s: status %d, body %q", tc.path, resp.StatusCode, body)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, tc.contentType) {
			t.Errorf("%s: Content-Type = %q", tc.path, ct)
		}
		if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, tc.cache) {
			t.Errorf("%s: Cache-Control = %q", tc.path, cc)
		}
	}
}

func TestSPANotBuilt(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{files: fstest.MapFS{".gitkeep": {}}})
	for _, p := range []string{"/", "/servers"} {
		resp, body := do(t, http.MethodGet, env.url+p)
		if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "npm run build") {
			t.Errorf("%s: status %d, body %q", p, resp.StatusCode, body)
		}
	}
	resp, body := do(t, http.MethodGet, env.url+"/api/nope")
	expectError(t, resp, body, http.StatusNotFound, CodeNotFound)
}

func TestEmbeddedDist(t *testing.T) {
	t.Parallel()
	files, err := web.DistFS()
	if err != nil {
		t.Fatal(err)
	}
	env := newTestEnv(t, testOptions{files: files})
	resp, _ := do(t, http.MethodGet, env.url+"/")
	// 503 before the frontend is built, 200 afterwards.
	want := http.StatusOK
	if _, err := fs.Stat(files, "index.html"); err != nil {
		want = http.StatusServiceUnavailable
	}
	if resp.StatusCode != want {
		t.Errorf("status = %d, want %d", resp.StatusCode, want)
	}
}

// dialWS connects to /api/ws with the cookies of client.
func dialWS(ctx context.Context, env *testEnv, client *http.Client) (*websocket.Conn, *http.Response, error) {
	return websocket.Dial(ctx, "ws"+strings.TrimPrefix(env.url, "http")+"/api/ws",
		&websocket.DialOptions{HTTPClient: client})
}

func expectWS(ctx context.Context, t *testing.T, conn *websocket.Conn, want string) {
	t.Helper()
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got := decode[ws.ServerMessage](t, string(data)); got.Type != want {
		t.Fatalf("message = %s, want type %s", data, want)
	}
}

func TestWebSocketRoute(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, _, err := dialWS(ctx, env, env.login(t))
	if err != nil {
		t.Fatalf("Dial through middleware: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	expectWS(ctx, t, conn, "system.hello")
	expectWS(ctx, t, conn, "snapshot")
	env.bus.Publish(events.Event{Type: events.TypeServerStateChanged, ServerID: "a"})
	expectWS(ctx, t, conn, "server.state_changed")
}

func TestPanicRecovery(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	s := &Server{logger: slog.New(slog.NewTextHandler(&logs, nil))}
	handler := s.logRequests(s.recoverPanics(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x?token=secret", nil))

	expectError(t, rec.Result(), rec.Body.String(), http.StatusInternalServerError, CodeInternal)
	out := logs.String()
	if !strings.Contains(out, "boom") || !strings.Contains(out, "status=500") {
		t.Errorf("logs = %s", out)
	}
	if strings.Contains(out, "secret") {
		t.Error("query string was logged")
	}
}

func TestPanicAfterWriteAborts(t *testing.T) {
	t.Parallel()
	s := &Server{logger: slog.New(slog.DiscardHandler)}
	handler := s.logRequests(s.recoverPanics(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		panic("late")
	})))
	defer func() {
		if v := recover(); v != http.ErrAbortHandler {
			t.Errorf("recovered %v, want ErrAbortHandler", v)
		}
	}()
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
}

func TestHealthIsLoggedAtDebugOnly(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	s := &Server{logger: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))}
	handler := s.logRequests(http.NotFoundHandler())
	for _, p := range []string{"/api/health", "/other"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, p, nil))
	}
	if out := logs.String(); strings.Contains(out, "/api/health") || !strings.Contains(out, "/other") {
		t.Errorf("logs = %s", out)
	}
}
