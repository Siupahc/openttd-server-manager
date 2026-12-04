package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"openttd-server-manager/internal/backup"
	"openttd-server-manager/internal/config"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/newgrf"
	"openttd-server-manager/internal/server"
	"openttd-server-manager/internal/webhooks"
)

func (f *fakeServers) ListLibraryNewGRFs() ([]server.LibraryNewGRF, error) {
	return nil, f.record("newgrfs")
}

func (f *fakeServers) UploadNewGRF(_ context.Context, filename string, r io.Reader, overwrite bool) ([]newgrf.Item, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	f.upload = data
	return []newgrf.Item{{Filename: filename}}, f.record("upload-newgrf %s %v", filename, overwrite)
}

func (f *fakeServers) DeleteNewGRF(_ context.Context, filename string, force bool) error {
	return f.record("delete-newgrf %s %v", filename, force)
}

func (f *fakeServers) GetServerNewGRFs(id string) ([]server.ServerNewGRFEntry, error) {
	return nil, f.record("server-newgrfs %s", id)
}

func (f *fakeServers) SetServerNewGRFs(_ context.Context, id string, inputs []server.ServerNewGRFInput) ([]server.ServerNewGRFEntry, server.ServerView, error) {
	return nil, server.ServerView{ID: id}, f.record("set-newgrfs %s %v", id, inputs)
}

func (f *fakeServers) ListBackups(_ context.Context, id string) (backup.Schedule, []backup.BackupFile, error) {
	return backup.Schedule{ServerID: id}, nil, f.record("backups %s", id)
}

func (f *fakeServers) SaveBackupSchedule(_ context.Context, id string, s backup.Schedule) (backup.Schedule, error) {
	return s, f.record("schedule %s %v %d %d %v", id, s.Enabled, s.IntervalMinutes, s.KeepCount, s.IncludeAutosaves)
}

func (f *fakeServers) CreateBackup(_ context.Context, id string, includeAutosaves bool) (backup.BackupFile, error) {
	return backup.BackupFile{Name: "backup-a.tar.gz"}, f.record("backup %s %v", id, includeAutosaves)
}

// OpenBackup serves the file f.download.
func (f *fakeServers) OpenBackup(id, name string) (*os.File, backup.BackupFile, error) {
	if err := f.record("open-backup %s %s", id, name); err != nil {
		return nil, backup.BackupFile{}, err
	}
	file, err := os.Open(f.download)
	if err != nil {
		return nil, backup.BackupFile{}, err
	}
	info, err := file.Stat()
	if err != nil {
		return nil, backup.BackupFile{}, errors.Join(err, file.Close())
	}
	return file, backup.BackupFile{Name: name, SizeBytes: info.Size()}, nil
}

func (f *fakeServers) DeleteBackup(_ context.Context, id, name string) error {
	return f.record("delete-backup %s %s", id, name)
}

// fakeWebhooks is a WebhookService that records its calls in order.
type fakeWebhooks struct {
	fakeServers // only for record, recorded and reset
}

func (f *fakeWebhooks) List(context.Context) ([]webhooks.Webhook, error) {
	return nil, f.record("list")
}

func (f *fakeWebhooks) Create(_ context.Context, req webhooks.CreateRequest) (webhooks.Webhook, error) {
	return webhooks.Webhook{ID: "wh_1", Name: req.Name}, f.record("create %s", req.Name)
}

func (f *fakeWebhooks) Update(_ context.Context, id string, _ webhooks.UpdateRequest) (webhooks.Webhook, error) {
	return webhooks.Webhook{ID: id}, f.record("update %s", id)
}

// Delete shadows the method of fakeServers.
func (f *fakeWebhooks) Delete(_ context.Context, id string) error {
	return f.record("delete %s", id)
}

func (f *fakeWebhooks) SendTest(_ context.Context, id string) (webhooks.TestResult, error) {
	return webhooks.TestResult{OK: true, StatusCode: 204}, f.record("test %s", id)
}

var m4Routes = []struct{ method, path string }{
	{http.MethodGet, "/api/v1/newgrfs"},
	{http.MethodPost, "/api/v1/newgrfs/upload"},
	{http.MethodDelete, "/api/v1/newgrfs?filename=a.grf"},
	{http.MethodGet, "/api/v1/servers/a/newgrfs"},
	{http.MethodPut, "/api/v1/servers/a/newgrfs"},
	{http.MethodGet, "/api/v1/servers/a/backups"},
	{http.MethodPut, "/api/v1/servers/a/backups/schedule"},
	{http.MethodPost, "/api/v1/servers/a/backups"},
	{http.MethodGet, "/api/v1/servers/a/backups/download?name=x"},
	{http.MethodDelete, "/api/v1/servers/a/backups?name=x"},
	{http.MethodGet, "/api/v1/webhooks"},
	{http.MethodPost, "/api/v1/webhooks"},
	{http.MethodPatch, "/api/v1/webhooks/w"},
	{http.MethodDelete, "/api/v1/webhooks/w"},
	{http.MethodPost, "/api/v1/webhooks/w/test"},
}

func TestM4RoutesRequireAuthAndMethods(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	for _, route := range m4Routes {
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

func TestM4ServerRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	call := routeCaller(t, env, client)
	expect := func(got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("body = %s, want %s", got, want)
		}
	}

	expect(call(http.MethodGet, "/api/v1/newgrfs", "", 200, "newgrfs"), `{"items":[]}`)
	call(http.MethodDelete, "/api/v1/newgrfs?filename=a.grf", "", 204, "delete-newgrf a.grf false")
	call(http.MethodDelete, "/api/v1/newgrfs?filename=a.grf&force=true", "", 204, "delete-newgrf a.grf true")
	call(http.MethodDelete, "/api/v1/newgrfs", "", 400)

	env.servers.reset(nil)
	resp, body := postForm(t, client, env.url+"/api/v1/newgrfs/upload?overwrite=true", fileField("a.grf", "content"))
	if resp.StatusCode != http.StatusCreated || !strings.Contains(body, `"items":[{`) || string(env.servers.upload) != "content" {
		t.Errorf("upload = %d %s", resp.StatusCode, body)
	}
	if got := env.servers.recorded(); !slices.Equal(got, []string{"upload-newgrf a.grf true"}) {
		t.Errorf("calls = %q", got)
	}
	resp, body = postForm(t, client, env.url+"/api/v1/newgrfs/upload", textField("other", "x"))
	expectError(t, resp, body, http.StatusBadRequest, CodeInvalidInput)
	resp, body = postForm(t, client, env.url+"/api/v1/newgrfs/upload",
		formField{name: "file", filename: "big.grf", content: io.LimitReader(zeros{}, maxNewGRFBodyBytes+1)})
	expectError(t, resp, body, http.StatusRequestEntityTooLarge, CodeTooLarge)
	call(http.MethodPost, "/api/v1/newgrfs/upload", `{}`, 400)

	expect(call(http.MethodGet, "/api/v1/servers/a/newgrfs", "", 200, "server-newgrfs a"), `{"entries":[]}`)
	body = call(http.MethodPut, "/api/v1/servers/a/newgrfs", `{"entries":[{"grfid":"g","md5":"m","params":[4294967295]}]}`,
		200, "set-newgrfs a [{g m [4294967295]}]")
	if !strings.HasPrefix(body, `{"entries":[],"server":{"id":"a"`) {
		t.Errorf("set = %s", body)
	}
	for _, bad := range []string{"", `{}`, `{"entries":null}`, `{"entries":[{"params":[-1]}]}`, `{"entries":[{"params":[4294967296]}]}`} {
		call(http.MethodPut, "/api/v1/servers/a/newgrfs", bad, 400)
	}

	body = call(http.MethodGet, "/api/v1/servers/a/backups", "", 200, "backups a")
	if !strings.Contains(body, `"schedule":{"serverId":"a"`) || !strings.Contains(body, `"backups":[]`) {
		t.Errorf("backups = %s", body)
	}
	call(http.MethodPut, "/api/v1/servers/a/backups/schedule",
		`{"enabled":true,"intervalMinutes":60,"keepCount":3,"includeAutosaves":true}`, 200, "schedule a true 60 3 true")
	call(http.MethodPut, "/api/v1/servers/a/backups/schedule", "", 400)
	call(http.MethodPost, "/api/v1/servers/a/backups", "", 201, "backup a false")
	call(http.MethodPost, "/api/v1/servers/a/backups", `{"includeAutosaves":true}`, 201, "backup a true")
	call(http.MethodPost, "/api/v1/servers/a/backups", `[]`, 400)
	call(http.MethodDelete, "/api/v1/servers/a/backups?name=backup-a.tar.gz", "", 204, "delete-backup a backup-a.tar.gz")
	call(http.MethodDelete, "/api/v1/servers/a/backups", "", 400)
	call(http.MethodGet, "/api/v1/servers/a/backups/download", "", 400)

	env.servers.download = filepath.Join(t.TempDir(), "archive")
	if err := os.WriteFile(env.servers.download, []byte("gzipped"), 0o600); err != nil {
		t.Fatal(err)
	}
	for method, want := range map[string]string{http.MethodGet: "gzipped", http.MethodHead: ""} {
		resp, body := send(t, client, method, env.url+"/api/v1/servers/a/backups/download?name=backup-a.tar.gz", "")
		h := resp.Header
		if resp.StatusCode != 200 || body != want || h.Get("Content-Type") != "application/gzip" || resp.ContentLength != 7 ||
			h.Get("Content-Disposition") != `attachment; filename="backup-a.tar.gz"` {
			t.Errorf("%s: %d %q %v", method, resp.StatusCode, body, h)
		}
	}

	for _, tc := range []struct {
		err     error
		status  int
		message string
	}{
		{fmt.Errorf("%w: %w", server.ErrNotFound, backup.ErrNotFound), 404, "backup not found"},
		{fmt.Errorf("%w: %w", server.ErrNotFound, newgrf.ErrNotFound), 404, "newgrf not found"},
		{server.ErrConflict, 409, "conflict"},
		{server.ErrTooLarge, 413, "too large"},
		{errors.New("disk on fire"), 500, "internal server error"},
	} {
		env.servers.reset(tc.err)
		resp, body := send(t, client, http.MethodDelete, env.url+"/api/v1/newgrfs?filename=a.grf", "")
		if got := errorOf(t, body); resp.StatusCode != tc.status || got.Message != tc.message {
			t.Errorf("%v: %d %+v", tc.err, resp.StatusCode, got)
		}
	}
}

func TestWebhookRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	check := func(method, path, payload string, status int, calls ...string) string {
		t.Helper()
		env.webhooks.reset(nil)
		resp, body := send(t, client, method, env.url+path, payload)
		if got := env.webhooks.recorded(); resp.StatusCode != status || !slices.Equal(got, calls) {
			t.Errorf("%s %s: %d %q %s", method, path, resp.StatusCode, got, body)
		}
		return body
	}
	body := check(http.MethodGet, "/api/v1/webhooks", "", 200, "list")
	if !strings.Contains(body, `"webhooks":[]`) || !strings.Contains(body, `"supportedEvents":["*"`) {
		t.Errorf("list = %s", body)
	}
	check(http.MethodPost, "/api/v1/webhooks", `{"name":"n"}`, 201, "create n")
	check(http.MethodPost, "/api/v1/webhooks", `{"events":"x"}`, 400)
	check(http.MethodPatch, "/api/v1/webhooks/w", `{"enabled":false}`, 200, "update w")
	check(http.MethodPatch, "/api/v1/webhooks/w", "", 400)
	check(http.MethodDelete, "/api/v1/webhooks/w", "", 204, "delete w")
	check(http.MethodPost, "/api/v1/webhooks/w/test", "", 200, "test w")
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

// newM4Env serves the API on top of the real manager and stores.
func newM4Env(t *testing.T) *testEnv {
	t.Helper()
	cfg := testConfig()
	cfg.DataDir = patientTempDir(t)
	logger := newTextLogger(&syncBuffer{})
	var manager *server.Manager
	return newTestEnv(t, testOptions{
		cfg: &cfg,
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

// minimalGRF is a NewGRF in container version 1.
func minimalGRF() string {
	var b bytes.Buffer
	for _, sprite := range [][]byte{binary.LittleEndian.AppendUint32(nil, 1), []byte("\x08\x08AB\x01\x02Set\x00\x00")} {
		b.Write(binary.LittleEndian.AppendUint16(nil, uint16(len(sprite))))
		b.WriteByte(0xFF)
		b.Write(sprite)
	}
	b.Write(make([]byte, 6))
	return b.String()
}

func TestM4WithRealServices(t *testing.T) {
	t.Parallel()
	env := newM4Env(t)
	client := env.login(t)
	call := caller(t, client, env.url)
	view := decode[server.ServerView](t, call(http.MethodPost, "/api/v1/servers", `{"name":"One"}`, 201))
	base := "/api/v1/servers/" + view.ID

	// NewGRFs: upload, activate, protect and remove.
	resp, body := postForm(t, client, env.url+"/api/v1/newgrfs/upload", fileField("set.grf", minimalGRF()))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload = %d %s", resp.StatusCode, body)
	}
	item := decode[NewGRFUploadResponse](t, body).Items[0]
	resp, body = postForm(t, client, env.url+"/api/v1/newgrfs/upload", fileField("set.grf", minimalGRF()))
	expectError(t, resp, body, http.StatusConflict, CodeConflict)
	resp, body = postForm(t, client, env.url+"/api/v1/newgrfs/upload", fileField("bad.grf", "nonsense"))
	expectError(t, resp, body, http.StatusBadRequest, CodeInvalidInput)

	payload := fmt.Sprintf(`{"entries":[{"grfid":%q,"md5":%q,"params":[7]}]}`, item.GRFID, item.MD5)
	body = call(http.MethodPut, base+"/newgrfs", payload, 200)
	for _, got := range []string{body, call(http.MethodGet, base+"/newgrfs", "", 200)} {
		for _, field := range []string{`"params":[7]`, `"name":"Set"`, `"inLibrary":true`, `"filename":"set.grf"`} {
			if !strings.Contains(got, field) {
				t.Errorf("%s lacks %s", got, field)
			}
		}
	}
	call(http.MethodPut, base+"/newgrfs", `{"entries":[{"grfid":"zz","md5":"zz"}]}`, 400)
	call(http.MethodPut, base+"/newgrfs", strings.Replace(payload, item.GRFID, "00000000", 1), 404)
	if body = call(http.MethodGet, "/api/v1/newgrfs", "", 200); !strings.Contains(body, `"usedBy":[{"id":"`+view.ID+`","name":"One"}]`) {
		t.Errorf("library = %s", body)
	}
	call(http.MethodDelete, "/api/v1/newgrfs?filename=set.grf", "", 409)
	call(http.MethodDelete, "/api/v1/newgrfs?filename=set.grf&force=true", "", 204)
	call(http.MethodDelete, "/api/v1/newgrfs?filename=set.grf", "", 409) // still configured
	call(http.MethodDelete, "/api/v1/newgrfs?filename=set.grf&force=true", "", 404)

	// Backups.
	call(http.MethodPut, base+"/backups/schedule", `{"enabled":true,"intervalMinutes":1,"keepCount":3}`, 400)
	call(http.MethodPut, base+"/backups/schedule", `{"enabled":true,"intervalMinutes":60,"keepCount":3}`, 200)
	file := decode[backup.BackupFile](t, call(http.MethodPost, base+"/backups", "", 201))
	list := decode[BackupListResponse](t, call(http.MethodGet, base+"/backups", "", 200))
	if !list.Schedule.Enabled || len(list.Backups) != 1 || list.Backups[0].Name != file.Name {
		t.Errorf("list = %+v", list)
	}
	query := "?name=" + url.QueryEscape(file.Name)
	if archive := call(http.MethodGet, base+"/backups/download"+query, "", 200); !strings.HasPrefix(archive, "\x1f\x8b") {
		t.Error("download is not gzipped")
	}
	call(http.MethodGet, base+"/backups/download?name=..%2Fsecrets.cfg", "", 400)
	call(http.MethodDelete, base+"/backups"+query, "", 204)
	if body = call(http.MethodGet, base+"/backups/download"+query, "", 404); errorOf(t, body).Message != "backup not found" {
		t.Errorf("missing backup = %s", body)
	}
	call(http.MethodGet, "/api/v1/servers/nope/backups", "", 404)

	// Webhooks.
	received := make(chan string, 8)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		select {
		case received <- string(data):
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(target.Close)
	call(http.MethodPost, "/api/v1/webhooks", `{"name":"x","url":"ftp://x","events":["*"]}`, 400)
	body = call(http.MethodPost, "/api/v1/webhooks",
		fmt.Sprintf(`{"name":"x","url":%q,"secret":"s3cret-hook","events":["*"]}`, target.URL), 201)
	hook := decode[webhooks.Webhook](t, body)
	if !hook.HasSecret || strings.Contains(body, "s3cret") {
		t.Errorf("create = %s", body)
	}
	path := "/api/v1/webhooks/" + hook.ID
	if body = call(http.MethodPatch, path, `{"name":"renamed"}`, 200); !strings.Contains(body, `"name":"renamed"`) {
		t.Errorf("update = %s", body)
	}
	if result := decode[webhooks.TestResult](t, call(http.MethodPost, path+"/test", "", 200)); !result.OK || result.StatusCode != 204 {
		t.Errorf("test = %+v", result)
	}
	if got := <-received; !strings.Contains(got, "webhook.test") {
		t.Errorf("delivery = %s", got)
	}
	if body = call(http.MethodGet, "/api/v1/webhooks", "", 200); !strings.Contains(body, `"lastStatus":204`) || strings.Contains(body, "s3cret") {
		t.Errorf("list = %s", body)
	}
	call(http.MethodDelete, path, "", 204)
	call(http.MethodDelete, path, "", 404)
	call(http.MethodPost, path+"/test", "", 404)
	call(http.MethodPatch, path, `{}`, 404)
}
