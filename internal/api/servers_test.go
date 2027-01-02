package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/config"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/openttd/settings"
	"openttd-server-manager/internal/process"
	"openttd-server-manager/internal/saves"
	"openttd-server-manager/internal/server"
	"openttd-server-manager/internal/stats"
)

// fakeServers is a ServerService that records its calls.
type fakeServers struct {
	mu      sync.Mutex
	calls   []string
	err     error // returned by every fallible method
	views   []server.ServerView
	entries []process.LogEntry
	lines   []admin.RconLine
	created server.CreateRequest
	updated server.UpdateServerRequest
	patch   map[string]any
	content string // of the last PutRawConfig
	files   []saves.SaveFile
	upload  []byte // as read by the last UploadSave
	// download is the path of the file OpenSave opens, described by meta.
	download string
	meta     saves.SaveFile
	// onContext observes the context of lifecycle operations.
	onContext func(context.Context)

	bans     []string // returned by the ban list operations
	bannedIP string
	evicted  int // returned by EvictCompanyPlayers
	economy  server.EconomyResponse
	chat     []server.ChatMessage
	sent     server.SendChatRequest // of the last SendChat
	activity []activity.Entry
	filter   activity.ListFilter // of the last ListActivity
	// public is what GetPublicStatus serves; absent servers are not found.
	public map[string]server.PublicServerStatus
}

func (f *fakeServers) record(format string, args ...any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
	return f.err
}

func (f *fakeServers) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// reset forgets the recorded calls and selects the error of further ones.
func (f *fakeServers) reset(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls, f.err = nil, err
}

func (f *fakeServers) observe(ctx context.Context) {
	if f.onContext != nil {
		f.onContext(ctx)
	}
}

func (f *fakeServers) List() []server.ServerView { return f.views }

func (f *fakeServers) Get(id string) (server.ServerView, error) {
	err := f.record("get %s", id)
	return server.ServerView{ID: id}, err
}

func (f *fakeServers) GetPublicStatus(id string) (server.PublicServerStatus, error) {
	if err := f.record("public-status %s", id); err != nil {
		return server.PublicServerStatus{}, err
	}
	status, ok := f.public[id]
	if !ok {
		return server.PublicServerStatus{}, fmt.Errorf("%w: %q", server.ErrNotFound, id)
	}
	return status, nil
}

func (f *fakeServers) Create(_ context.Context, req server.CreateRequest) (server.ServerView, error) {
	f.created = req
	err := f.record("create")
	return server.ServerView{ID: "new", Name: req.Name}, err
}

func (f *fakeServers) Delete(ctx context.Context, id string, force bool) error {
	f.observe(ctx)
	return f.record("delete %s %v", id, force)
}

func (f *fakeServers) Start(ctx context.Context, id string) error {
	f.observe(ctx)
	return f.record("start %s", id)
}

func (f *fakeServers) Stop(ctx context.Context, id string) error {
	f.observe(ctx)
	return f.record("stop %s", id)
}

func (f *fakeServers) Restart(ctx context.Context, id string) error {
	f.observe(ctx)
	return f.record("restart %s", id)
}

func (f *fakeServers) Pause(ctx context.Context, id string) error {
	f.observe(ctx)
	return f.record("pause %s", id)
}

func (f *fakeServers) Unpause(ctx context.Context, id string) error {
	f.observe(ctx)
	return f.record("unpause %s", id)
}

func (f *fakeServers) Logs(id string) ([]process.LogEntry, error) {
	err := f.record("logs %s", id)
	return f.entries, err
}

func (f *fakeServers) RunCommand(_ context.Context, id, command string) ([]admin.RconLine, error) {
	err := f.record("command %s %s", id, command)
	return f.lines, err
}

func (f *fakeServers) UpdateServer(_ context.Context, id string, req server.UpdateServerRequest) (server.ServerView, error) {
	f.updated = req
	err := f.record("update %s", id)
	return server.ServerView{ID: id}, err
}

func (f *fakeServers) GetSettings(id string) (server.SettingsResponse, error) {
	err := f.record("settings %s", id)
	return server.SettingsResponse{Values: map[string]any{"network.max_clients": 25}}, err
}

func (f *fakeServers) GetAdminAccess(id string) (server.AdminAccess, error) {
	err := f.record("admin access %s", id)
	return server.AdminAccess{Port: 14000, Password: "admin-secret"}, err
}

func (f *fakeServers) RotateAdminPassword(_ context.Context, id string) error {
	return f.record("rotate admin password %s", id)
}

func (f *fakeServers) PatchSettings(_ context.Context, id string, patch map[string]any) (server.PatchSettingsResult, error) {
	f.patch = patch
	err := f.record("patch %s", id)
	return server.PatchSettingsResult{AppliedLive: []string{}, PendingRestart: []string{}}, err
}

func (f *fakeServers) GetRawConfig(id string, file settings.ConfigFile) (server.RawConfigResponse, error) {
	err := f.record("raw %s %s", id, file)
	return server.RawConfigResponse{File: file, Content: "[version]\n"}, err
}

func (f *fakeServers) PutRawConfig(_ context.Context, id string, file settings.ConfigFile, content string) (server.ServerView, error) {
	f.content = content
	err := f.record("put %s %s", id, file)
	return server.ServerView{ID: id}, err
}

func (f *fakeServers) ListSaves(id string) ([]saves.SaveFile, error) {
	err := f.record("saves %s", id)
	return f.files, err
}

func (f *fakeServers) SaveNow(_ context.Context, id, name string) (saves.SaveFile, error) {
	err := f.record("save-now %s %s", id, name)
	return saves.SaveFile{Path: name + ".sav"}, err
}

// UploadSave reads the upload, as the real manager does, unless it is set to
// fail.
func (f *fakeServers) UploadSave(_ context.Context, id, filename string, r io.Reader, overwrite bool) (saves.SaveFile, error) {
	if err := f.record("upload %s %s %v", id, filename, overwrite); err != nil {
		return saves.SaveFile{}, err
	}
	content, err := io.ReadAll(r)
	if err != nil {
		return saves.SaveFile{}, fmt.Errorf("upload %s: %w", filename, err)
	}
	f.upload = content
	return saves.SaveFile{Path: filename, Name: filename, SizeBytes: int64(len(content))}, nil
}

func (f *fakeServers) OpenSave(id, savePath string) (*os.File, saves.SaveFile, error) {
	if err := f.record("open %s %s", id, savePath); err != nil {
		return nil, saves.SaveFile{}, err
	}
	file, err := os.Open(f.download)
	return file, f.meta, err
}

func (f *fakeServers) RenameSave(_ context.Context, id, savePath, newName string) (saves.SaveFile, error) {
	err := f.record("rename %s %s %s", id, savePath, newName)
	return saves.SaveFile{Path: newName}, err
}

func (f *fakeServers) DeleteSave(_ context.Context, id, savePath string) error {
	return f.record("delete-save %s %s", id, savePath)
}

func (f *fakeServers) LoadSave(_ context.Context, id, savePath string) error {
	return f.record("load %s %s", id, savePath)
}

func (f *fakeServers) KickPlayer(ctx context.Context, id string, clientID uint32, reason string) error {
	f.observe(ctx)
	return f.record("kick %s %d %q", id, clientID, reason)
}

func (f *fakeServers) BanPlayer(ctx context.Context, id string, clientID uint32, reason string) (string, error) {
	f.observe(ctx)
	err := f.record("ban %s %d %q", id, clientID, reason)
	return f.bannedIP, err
}

func (f *fakeServers) BanIP(ctx context.Context, id, ip, reason string) ([]string, error) {
	f.observe(ctx)
	err := f.record("ban-ip %s %s %q", id, ip, reason)
	return f.bans, err
}

func (f *fakeServers) Unban(ctx context.Context, id, ip string) ([]string, error) {
	f.observe(ctx)
	err := f.record("unban %s %s", id, ip)
	return f.bans, err
}

func (f *fakeServers) ListBans(_ context.Context, id string) ([]string, error) {
	err := f.record("bans %s", id)
	return f.bans, err
}

func (f *fakeServers) MovePlayer(ctx context.Context, id string, clientID uint32, companyID uint8) error {
	f.observe(ctx)
	return f.record("move %s %d %d", id, clientID, companyID)
}

func (f *fakeServers) ResetCompany(ctx context.Context, id string, companyID uint8, force bool) error {
	f.observe(ctx)
	if force {
		return f.record("reset %s %d force", id, companyID)
	}
	return f.record("reset %s %d", id, companyID)
}

func (f *fakeServers) EvictCompanyPlayers(ctx context.Context, id string, companyID uint8) (int, error) {
	f.observe(ctx)
	err := f.record("evict %s %d", id, companyID)
	return f.evicted, err
}

func (f *fakeServers) GetEconomy(_ context.Context, id string, gameID int64) (server.EconomyResponse, error) {
	err := f.record("economy %s %d", id, gameID)
	return f.economy, err
}

func (f *fakeServers) GetBuildActivity(_ context.Context, id string, period stats.Range) (stats.Activity, error) {
	err := f.record("build-activity %s %q", id, period)
	return stats.Activity{}, err
}

func (f *fakeServers) ChatHistory(id string) ([]server.ChatMessage, error) {
	err := f.record("chat-history %s", id)
	return f.chat, err
}

func (f *fakeServers) SendChat(ctx context.Context, id string, req server.SendChatRequest) (server.ChatMessage, error) {
	f.observe(ctx)
	f.sent = req
	err := f.record("chat %s %s", id, req.Message)
	return server.ChatMessage{ID: 1, Scope: req.Scope, SenderName: server.ActorFromContext(ctx), Message: req.Message}, err
}

func (f *fakeServers) ListActivity(_ context.Context, filter activity.ListFilter) ([]activity.Entry, error) {
	f.filter = filter
	err := f.record("activity %q %q %d %d", filter.ServerID, filter.Action, filter.BeforeID, filter.Limit)
	return f.activity, err
}

func TestServerRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	call := func(method, path, payload string, status int, calls ...string) string {
		t.Helper()
		env.servers.reset(nil)
		resp, body := send(t, client, method, env.url+path, payload)
		if resp.StatusCode != status {
			t.Errorf("%s %s: status %d, want %d, body %s", method, path, resp.StatusCode, status, body)
		}
		if got := env.servers.recorded(); !slices.Equal(got, calls) {
			t.Errorf("%s %s: calls %q, want %q", method, path, got, calls)
		}
		return strings.TrimSpace(body)
	}

	// Empty collections are arrays, never null.
	if got := call(http.MethodGet, "/api/v1/servers", "", 200); got != `{"servers":[]}` {
		t.Errorf("list = %s", got)
	}
	if got := call(http.MethodGet, "/api/v1/servers/a/logs", "", 200, "logs a"); got != `{"entries":[]}` {
		t.Errorf("logs = %s", got)
	}
	if got := call(http.MethodPost, "/api/v1/servers/a/command", `{"command":"pause"}`, 200, "command a pause"); got != `{"command":"pause","lines":[]}` {
		t.Errorf("command = %s", got)
	}

	env.servers.views = []server.ServerView{{ID: "a"}}
	env.servers.entries = []process.LogEntry{{ID: 1, Line: "hello"}}
	env.servers.lines = []admin.RconLine{{Colour: 7, Output: "ok"}}
	if got := decode[ServerListResponse](t, call(http.MethodGet, "/api/v1/servers", "", 200)); len(got.Servers) != 1 || got.Servers[0].ID != "a" {
		t.Errorf("list = %+v", got)
	}
	if got := decode[LogsResponse](t, call(http.MethodGet, "/api/v1/servers/a/logs", "", 200, "logs a")); len(got.Entries) != 1 || got.Entries[0].Line != "hello" {
		t.Errorf("logs = %+v", got)
	}
	if got := call(http.MethodPost, "/api/v1/servers/a/command", `{"command":"status"}`, 200, "command a status"); got != `{"command":"status","lines":[{"colour":7,"output":"ok"}]}` {
		t.Errorf("command = %s", got)
	}

	body := call(http.MethodPost, "/api/v1/servers", `{"name":"New","gamePort":3980,"autoStart":true}`, 201, "create")
	if got := decode[server.ServerView](t, body); got.ID != "new" || got.Name != "New" {
		t.Errorf("create = %+v", got)
	}
	if got := env.servers.created; got.GamePort != 3980 || !got.AutoStart {
		t.Errorf("create request = %+v", got)
	}
	if got := decode[server.ServerView](t, call(http.MethodGet, "/api/v1/servers/a", "", 200, "get a")); got.ID != "a" {
		t.Errorf("get = %+v", got)
	}
	call(http.MethodDelete, "/api/v1/servers/a", "", 204, "delete a false")
	call(http.MethodDelete, "/api/v1/servers/a?force=1", "", 204, "delete a false")
	call(http.MethodDelete, "/api/v1/servers/a?force=true", "", 204, "delete a true")
	for _, op := range []string{"start", "stop", "restart"} {
		body := call(http.MethodPost, "/api/v1/servers/a/"+op, "", 200, op+" a", "get a")
		if got := decode[server.ServerView](t, body); got.ID != "a" {
			t.Errorf("%s = %+v", op, got)
		}
	}
	// Pausing has nothing to say beyond its status, as the state follows on the
	// WebSocket.
	for _, op := range []string{"pause", "unpause"} {
		if got := call(http.MethodPost, "/api/v1/servers/a/"+op, "", 204, op+" a"); got != "" {
			t.Errorf("%s = %q", op, got)
		}
	}
}

// missing is a server.ErrNotFound about something else than a server.
type missing string

func (m missing) Error() string { return string(m) }

func (missing) Unwrap() error { return server.ErrNotFound }

func TestServerErrorMapping(t *testing.T) {
	t.Parallel()
	var logs syncBuffer
	env := newTestEnv(t, testOptions{logger: newTextLogger(&logs)})
	client := env.login(t)
	tests := []struct {
		err     error
		status  int
		code    string
		message string
	}{
		{fmt.Errorf("%w: %q", server.ErrNotFound, "a"), 404, CodeNotFound, "server not found"},
		// Anything else that is missing is named.
		{fmt.Errorf("kick client 2 of server a: %w", missing("not found: OpenTTD: Invalid client-id.")), 404, CodeNotFound,
			"kick client 2 of server a: not found: OpenTTD: Invalid client-id."},
		{fmt.Errorf("%w: %w", server.ErrInvalidInput, errors.Join(errors.New("bad x"), errors.New("bad y"))), 400, CodeInvalidInput, "invalid input: bad x; bad y"},
		{fmt.Errorf("%w: range full", server.ErrNoPortsAvailable), 409, CodeNoPortsAvailable, "no ports available: range full"},
		{fmt.Errorf("%w: server a is stopped", server.ErrNotRunning), 409, CodeServerNotRunning, "server is not running"},
		{fmt.Errorf("%w: server a is running", server.ErrConflict), 409, CodeConflict, "conflict: server a is running"},
		{fmt.Errorf("%w: %w", server.ErrAdminUnavailable, errors.New("dial 127.0.0.1:14000")), 503, CodeAdminUnavailable, "admin connection unavailable"},
		{fmt.Errorf("%w: only openttd.cfg", server.ErrForbidden), 403, CodeForbidden, "forbidden: only openttd.cfg"},
		{fmt.Errorf("%w: limit is 1 byte", server.ErrTooLarge), 413, CodeTooLarge, "too large: limit is 1 byte"},
		// As the manager wraps it: matching both must name the savegame.
		{fmt.Errorf("%w: %w", server.ErrNotFound, fmt.Errorf("open savegame: %w: x.sav", saves.ErrNotFound)), 404, CodeNotFound, "savegame not found"},
		{errors.New("open /data/servers/a: private detail"), 500, CodeInternal, "internal server error"},
	}
	routes := []struct{ method, path, payload string }{
		{http.MethodPost, "/api/v1/servers", `{"name":"x"}`},
		{http.MethodGet, "/api/v1/servers/a", ""},
		{http.MethodDelete, "/api/v1/servers/a", ""},
		{http.MethodPost, "/api/v1/servers/a/start", ""},
		{http.MethodPost, "/api/v1/servers/a/stop", ""},
		{http.MethodPost, "/api/v1/servers/a/restart", ""},
		{http.MethodPost, "/api/v1/servers/a/pause", ""},
		{http.MethodPost, "/api/v1/servers/a/unpause", ""},
		{http.MethodGet, "/api/v1/servers/a/logs", ""},
		{http.MethodPost, "/api/v1/servers/a/command", `{"command":"x"}`},
		{http.MethodPatch, "/api/v1/servers/a", `{}`},
		{http.MethodGet, "/api/v1/servers/a/settings", ""},
		{http.MethodPatch, "/api/v1/servers/a/settings", `{"values":{}}`},
		{http.MethodGet, "/api/v1/servers/a/config/openttd.cfg", ""},
		{http.MethodPut, "/api/v1/servers/a/config/openttd.cfg", `{"content":""}`},
		{http.MethodGet, "/api/v1/servers/a/saves", ""},
		{http.MethodPost, "/api/v1/servers/a/saves/save-now", `{"name":"x"}`},
		{http.MethodGet, "/api/v1/servers/a/saves/download?path=x.sav", ""},
		{http.MethodPost, "/api/v1/servers/a/saves/rename", `{"path":"x.sav","newName":"y"}`},
		{http.MethodPost, "/api/v1/servers/a/saves/load", `{"path":"x.sav"}`},
		{http.MethodDelete, "/api/v1/servers/a/saves?path=x.sav", ""},
		{http.MethodPost, "/api/v1/servers/a/players/2/kick", ""},
		{http.MethodPost, "/api/v1/servers/a/players/2/ban", ""},
		{http.MethodPost, "/api/v1/servers/a/players/2/move", `{"companyId":0}`},
		{http.MethodGet, "/api/v1/servers/a/bans", ""},
		{http.MethodPost, "/api/v1/servers/a/bans", `{"ip":"192.0.2.1"}`},
		{http.MethodDelete, "/api/v1/servers/a/bans?ip=192.0.2.1", ""},
		{http.MethodGet, "/api/v1/servers/a/economy", ""},
		{http.MethodPost, "/api/v1/servers/a/companies/0/reset", ""},
		{http.MethodPost, "/api/v1/servers/a/companies/0/evict", ""},
		{http.MethodGet, "/api/v1/servers/a/chat", ""},
		{http.MethodPost, "/api/v1/servers/a/chat", `{"message":"hi"}`},
		{http.MethodGet, "/api/v1/activity", ""},
		{http.MethodGet, "/api/v1/servers/a/activity", ""},
	}
	for _, tc := range tests {
		for _, route := range routes {
			env.servers.reset(tc.err)
			resp, body := send(t, client, route.method, env.url+route.path, route.payload)
			expectError(t, resp, body, tc.status, tc.code)
			if got := decode[ErrorResponse](t, body).Error.Message; got != tc.message {
				t.Errorf("%s %s: message %q, want %q", route.method, route.path, got, tc.message)
			}
		}
	}
	if !strings.Contains(logs.String(), "private detail") {
		t.Error("internal errors must be logged in full")
	}
}

func TestMethodNotAllowedListsMethods(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	for path, allow := range map[string]string{
		"/api/health":               "GET, HEAD",
		"/api/ws":                   "GET, HEAD",
		"/api/v1/auth/status":       "GET, HEAD",
		"/api/v1/auth/me":           "GET, HEAD, PATCH",
		"/api/v1/auth/setup":        "POST",
		"/api/v1/auth/login":        "POST",
		"/api/v1/auth/logout":       "POST",
		"/api/v1/system/info":       "GET, HEAD",
		"/api/v1/servers":           "GET, HEAD, POST",
		"/api/v1/servers/a":         "GET, HEAD, DELETE, PATCH",
		"/api/v1/servers/a/start":   "POST",
		"/api/v1/servers/a/stop":    "POST",
		"/api/v1/servers/a/restart": "POST",
		"/api/v1/servers/a/pause":   "POST",
		"/api/v1/servers/a/unpause": "POST",
		"/api/v1/servers/a/logs":    "GET, HEAD",
		"/api/v1/servers/a/command": "POST",

		"/api/v1/servers/a/settings":           "GET, HEAD, PATCH",
		"/api/v1/servers/a/config/openttd.cfg": "GET, HEAD, PUT",
		"/api/v1/servers/a/saves":              "GET, HEAD, DELETE",
		"/api/v1/servers/a/saves/save-now":     "POST",
		"/api/v1/servers/a/saves/upload":       "POST",
		"/api/v1/servers/a/saves/download":     "GET, HEAD",
		"/api/v1/servers/a/saves/rename":       "POST",
		"/api/v1/servers/a/saves/load":         "POST",
	} {
		// A method no route supports.
		resp, body := do(t, http.MethodOptions, env.url+path)
		expectError(t, resp, body, http.StatusMethodNotAllowed, CodeMethodNotAllowed)
		if got := resp.Header.Get("Allow"); got != allow {
			t.Errorf("%s: Allow = %q, want %q", path, got, allow)
		}
	}
}

// A client that gives up must not cancel, and thereby turn into a kill, an
// operation that stops a server.
func TestStoppingOutlivesTheRequest(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	for _, tc := range []struct {
		method, path string
		limit        time.Duration
	}{
		{http.MethodPost, "/api/v1/servers/a/stop", stopTimeout},
		{http.MethodPost, "/api/v1/servers/a/restart", restartTimeout},
		{http.MethodDelete, "/api/v1/servers/a?force=true", deleteTimeout},
	} {
		reqCtx, cancel := context.WithCancel(t.Context())
		observed := make(chan error, 1)
		env.servers.onContext = func(ctx context.Context) {
			deadline, ok := ctx.Deadline()
			cancel() // the client goes away
			select {
			case <-ctx.Done():
				observed <- fmt.Errorf("operation cancelled: %w", ctx.Err())
			case <-time.After(200 * time.Millisecond):
				if left := time.Until(deadline); !ok || left > tc.limit || left < tc.limit-5*time.Second {
					observed <- fmt.Errorf("deadline in %v (set: %v), want %v", left, ok, tc.limit)
					return
				}
				observed <- nil
			}
		}
		req, err := http.NewRequestWithContext(reqCtx, tc.method, env.url+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if resp, err := client.Do(req); err == nil {
			_ = resp.Body.Close()
		}
		if err := <-observed; err != nil {
			t.Errorf("%s: %v", tc.path, err)
		}
		cancel()
	}
}

// newManagerEnv serves the API on top of the real manager, without an OpenTTD
// binary.
func newManagerEnv(t *testing.T) (*testEnv, config.Config) {
	t.Helper()
	cfg := testConfig()
	cfg.DataDir = t.TempDir()
	env := newTestEnv(t, testOptions{cfg: &cfg, servers: func(cfg config.Config, conn *sql.DB, bus *events.Bus) ServerService {
		mgr, err := server.NewManager(server.Options{Config: cfg, DB: conn, Bus: bus, Logger: newTextLogger(&syncBuffer{}), MaxSaveUploadBytes: testMaxUpload})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := mgr.Shutdown(ctx); err != nil {
				t.Errorf("manager shutdown: %v", err)
			}
		})
		return mgr
	}})
	return env, cfg
}

// caller returns a function sending requests that must be answered with the
// given status.
func caller(t *testing.T, client *http.Client, base string) func(method, path, payload string, status int) string {
	return func(method, path, payload string, status int) string {
		t.Helper()
		resp, body := send(t, client, method, base+path, payload)
		if resp.StatusCode != status {
			t.Fatalf("%s %s: status %d, want %d, body %.500s", method, path, resp.StatusCode, status, body)
		}
		return body
	}
}

func TestWithServerManager(t *testing.T) {
	t.Parallel()
	env, cfg := newManagerEnv(t)
	call := caller(t, env.login(t), env.url)

	body := call(http.MethodPost, "/api/v1/servers", `{"name":"One","serverPassword":"s3cret-join","rconPassword":"s3cret-rcon"}`, 201)
	view := decode[server.ServerView](t, body)
	if view.ID == "" || view.GamePort != cfg.PortRangeStart || !view.Config.HasRconPassword || strings.Contains(body, "s3cret") {
		t.Fatalf("create = %s", body)
	}
	base := "/api/v1/servers/" + view.ID
	call(http.MethodPost, "/api/v1/servers", `{"name":""}`, 400)
	body = call(http.MethodPost, "/api/v1/servers", `{"name":"x","maxClients":1,"serverPassword":"s3cret-join"}`, 400)
	if strings.Contains(body, "s3cret") {
		t.Errorf("validation error leaks a password: %s", body)
	}
	call(http.MethodPost, "/api/v1/servers", fmt.Sprintf(`{"name":"Two","gamePort":%d}`, view.GamePort), 409)
	call(http.MethodPost, base+"/stop", "", 409)
	call(http.MethodPost, base+"/command", `{"command":"status"}`, 409)
	call(http.MethodPost, base+"/command", `{"command":""}`, 400)
	call(http.MethodPost, base+"/start", "", 500) // the binary does not exist
	if body := call(http.MethodGet, base+"/logs", "", 200); !strings.Contains(body, "Failed to start") {
		t.Errorf("logs = %s", body)
	}
	call(http.MethodDelete, base, "", 204)
	call(http.MethodGet, base, "", 404)
	call(http.MethodGet, "/api/v1/servers/..%2f..%2fetc", "", 404)
}
