package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"openttd-server-manager/internal/config"
	"openttd-server-manager/internal/events"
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

func newTestServer(t *testing.T, cfg config.Config, files fs.FS, logger *slog.Logger) (*httptest.Server, *events.Bus) {
	t.Helper()
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	bus := events.NewBus(logger)
	hub, err := ws.NewHub(ws.Options{Bus: bus, Version: "9.9.9", Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	api, err := New(Options{Config: cfg, WebSocket: hub, WebFS: files, Version: "9.9.9", Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := hub.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		srv.Close()
		bus.Close()
	})
	return srv, bus
}

func do(t *testing.T, method, url string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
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

func TestNewValidatesOptions(t *testing.T) {
	if _, err := New(Options{WebFS: builtFS()}); err == nil {
		t.Error("missing websocket handler: expected an error")
	}
	if _, err := New(Options{WebSocket: http.NotFoundHandler()}); err == nil {
		t.Error("missing web filesystem: expected an error")
	}
}

func TestHealth(t *testing.T) {
	srv, _ := newTestServer(t, testConfig(), builtFS(), nil)
	resp, body := do(t, http.MethodGet, srv.URL+"/api/health")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if got := strings.TrimSpace(body); got != `{"status":"ok","version":"9.9.9"}` {
		t.Errorf("body = %s", got)
	}
}

func TestSystemInfo(t *testing.T) {
	srv, _ := newTestServer(t, testConfig(), builtFS(), nil)
	resp, body := do(t, http.MethodGet, srv.URL+"/api/v1/system/info")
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
	}
	want.UptimeSeconds = got.UptimeSeconds
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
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
	srv, _ := newTestServer(t, cfg, builtFS(), nil)

	// The second request is answered from the cache.
	for range 2 {
		_, body := do(t, http.MethodGet, srv.URL+"/api/v1/system/info")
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
	available, version := newOpenTTDProbe(self, slog.New(slog.DiscardHandler)).check(t.Context())
	if !available || version != "" {
		t.Errorf("available = %v, version = %q", available, version)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("probe took %v", elapsed)
	}
}

func TestParseVersion(t *testing.T) {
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
	srv, _ := newTestServer(t, testConfig(), builtFS(), nil)
	for _, p := range []string{"/api", "/api/", "/api/nope", "/api/v1/nope", "/api/health/x"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			resp, body := do(t, method, srv.URL+p)
			expectError(t, resp, body, http.StatusNotFound, CodeNotFound)
		}
	}
}

func TestMethodNotAllowed(t *testing.T) {
	srv, _ := newTestServer(t, testConfig(), builtFS(), nil)
	for _, p := range []string{"/api/health", "/api/v1/system/info", "/api/ws", "/", "/servers"} {
		resp, body := do(t, http.MethodPost, srv.URL+p)
		expectError(t, resp, body, http.StatusMethodNotAllowed, CodeMethodNotAllowed)
	}
}

func TestSPA(t *testing.T) {
	srv, _ := newTestServer(t, testConfig(), builtFS(), nil)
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
		resp, body := do(t, http.MethodGet, srv.URL+tc.path)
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
	srv, _ := newTestServer(t, testConfig(), fstest.MapFS{".gitkeep": {}}, nil)
	for _, p := range []string{"/", "/servers"} {
		resp, body := do(t, http.MethodGet, srv.URL+p)
		if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "npm run build") {
			t.Errorf("%s: status %d, body %q", p, resp.StatusCode, body)
		}
	}
	resp, body := do(t, http.MethodGet, srv.URL+"/api/nope")
	expectError(t, resp, body, http.StatusNotFound, CodeNotFound)
}

func TestEmbeddedDist(t *testing.T) {
	files, err := web.DistFS()
	if err != nil {
		t.Fatal(err)
	}
	srv, _ := newTestServer(t, testConfig(), files, nil)
	resp, _ := do(t, http.MethodGet, srv.URL+"/")
	// 503 before the frontend is built, 200 afterwards.
	want := http.StatusOK
	if _, err := fs.Stat(files, "index.html"); err != nil {
		want = http.StatusServiceUnavailable
	}
	if resp.StatusCode != want {
		t.Errorf("status = %d, want %d", resp.StatusCode, want)
	}
}

func TestWebSocketRoute(t *testing.T) {
	srv, bus := newTestServer(t, testConfig(), builtFS(), nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/ws", nil)
	if err != nil {
		t.Fatalf("Dial through middleware: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	next := func(want string) {
		t.Helper()
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if got := decode[ws.ServerMessage](t, string(data)); got.Type != want {
			t.Fatalf("message = %s, want type %s", data, want)
		}
	}
	next("system.hello")
	next("snapshot")
	bus.Publish(events.Event{Type: events.TypeServerStateChanged, ServerID: "a"})
	next("server.state_changed")
}

func TestPanicRecovery(t *testing.T) {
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
