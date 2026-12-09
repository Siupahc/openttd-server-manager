package api

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"openttd-server-manager/internal/backup"
	"openttd-server-manager/internal/bananas"
	"openttd-server-manager/internal/config"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/newgrf"
	"openttd-server-manager/internal/openttd/versions"
	"openttd-server-manager/internal/server"
	"openttd-server-manager/internal/updates"
)

func (f *fakeServers) RestoreBackup(_ context.Context, id, name string) (server.RestoreBackupResult, error) {
	return server.RestoreBackupResult{BackupName: name, Server: server.ServerView{ID: id}}, f.record("restore %s %s", id, name)
}

func (f *fakeServers) ListOpenTTDVersions(_ context.Context, forceRefresh bool) (server.VersionCatalog, error) {
	return server.VersionCatalog{}, f.record("versions %v", forceRefresh)
}

func (f *fakeServers) InstallOpenTTDVersion(_ context.Context, version string) (versions.InstalledVersion, error) {
	return versions.InstalledVersion{Version: version, BinaryPath: "/secret/openttd"}, f.record("install %s", version)
}

func (f *fakeServers) DeleteOpenTTDVersion(_ context.Context, version string, force bool) error {
	return f.record("delete-version %s %v", version, force)
}

var m5Routes = []struct{ method, path string }{
	{http.MethodGet, "/api/v1/versions"},
	{http.MethodPost, "/api/v1/versions/install"},
	{http.MethodDelete, "/api/v1/versions/15.3"},
	{http.MethodPost, "/api/v1/servers/a/backups/restore"},
	{http.MethodGet, "/api/v1/bananas"},
	{http.MethodPost, "/api/v1/bananas/install"},
	{http.MethodPost, "/api/v1/system/check-update"},
}

func TestM5RoutesRequireAuthAndMethods(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	for _, route := range m5Routes {
		resp, body := do(t, route.method, env.url+route.path)
		expectError(t, resp, body, http.StatusUnauthorized, CodeUnauthorized)
		resp, body = send(t, client, "TRACE", env.url+route.path, "")
		expectError(t, resp, body, http.StatusMethodNotAllowed, CodeMethodNotAllowed)
		if resp.Header.Get("Allow") == "" {
			t.Errorf("%s: no Allow header", route.path)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		resp, body := send(t, client, method, env.url+"/api/v1/versions/install", "")
		expectError(t, resp, body, http.StatusMethodNotAllowed, CodeMethodNotAllowed)
		if got := resp.Header.Get("Allow"); got != "POST" {
			t.Errorf("%s install: Allow = %q", method, got)
		}
	}
	if calls := env.servers.recorded(); len(calls) != 0 {
		t.Errorf("calls = %q", calls)
	}
}

func TestM5ServerRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	call := routeCaller(t, env, client)

	body := call(http.MethodGet, "/api/v1/versions", "", 200, "versions false")
	for _, want := range []string{`"installed":[]`, `"available":[]`, `"usedBy":{}`} {
		if !strings.Contains(body, want) {
			t.Errorf("catalog %s lacks %s", body, want)
		}
	}
	call(http.MethodGet, "/api/v1/versions?refresh=true", "", 200, "versions true")
	body = call(http.MethodPost, "/api/v1/versions/install", `{"version":"15.3"}`, 201, "install 15.3")
	if !strings.Contains(body, `"version":"15.3"`) || strings.Contains(body, "secret") {
		t.Errorf("install = %s", body)
	}
	call(http.MethodPost, "/api/v1/versions/install", `{}`, 400)
	call(http.MethodDelete, "/api/v1/versions/15.3", "", 204, "delete-version 15.3 false")
	call(http.MethodDelete, "/api/v1/versions/15.3?force=true", "", 204, "delete-version 15.3 true")

	body = call(http.MethodPost, "/api/v1/servers/a/backups/restore", `{"name":"backup-a.tar.gz"}`, 200, "restore a backup-a.tar.gz")
	if !strings.Contains(body, `"restoredFiles":[]`) || !strings.Contains(body, `"server":{"id":"a"`) {
		t.Errorf("restore = %s", body)
	}
	call(http.MethodPost, "/api/v1/servers/a/backups/restore", `{}`, 400)
	call(http.MethodPost, "/api/v1/servers/a/backups/restore", "", 400)

	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{fmt.Errorf("%w: %w", server.ErrInvalidInput, versions.ErrUnsupportedPlatform), 400, CodeInvalidInput},
		{fmt.Errorf("%w: %w", server.ErrConflict, versions.ErrAlreadyInstalling), 409, CodeConflict},
		{fmt.Errorf("install: %w", versions.ErrChecksumMismatch), 502, CodeUpstream},
		{fmt.Errorf("%w: %w", server.ErrUpstream, versions.ErrRateLimited), 502, CodeUpstream},
		{fmt.Errorf("install: %w", versions.ErrRateLimited), 502, CodeUpstream},
		{fmt.Errorf("%w: fetch failed", server.ErrUpstream), 502, CodeUpstream},
		{fmt.Errorf("%w: %w", server.ErrNotFound, versions.ErrNotFound), 404, CodeNotFound},
		{&url.Error{Op: "Get", URL: "http://x", Err: io.ErrUnexpectedEOF}, 502, CodeUpstream},
		{errors.New("disk on fire"), 500, CodeInternal},
	} {
		env.servers.reset(tc.err)
		resp, body := send(t, client, http.MethodPost, env.url+"/api/v1/versions/install", `{"version":"15.3"}`)
		expectError(t, resp, body, tc.status, tc.code)
	}
}

func TestM5WithoutOptionalServices(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	resp, body := send(t, client, http.MethodGet, env.url+"/api/v1/bananas", "")
	expectError(t, resp, body, http.StatusServiceUnavailable, CodeUnavailable)
	resp, body = send(t, client, http.MethodPost, env.url+"/api/v1/bananas/install", `{"contentId":1}`)
	expectError(t, resp, body, http.StatusServiceUnavailable, CodeUnavailable)

	resp, body = send(t, client, http.MethodPost, env.url+"/api/v1/system/check-update", "")
	want := updates.Status{CurrentVersion: "9.9.9"}
	if got := decode[updates.Status](t, body); resp.StatusCode != 200 || got != want {
		t.Errorf("check = %d %+v", resp.StatusCode, got)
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

// content is an item of the fake BaNaNaS service.
type content struct {
	typ      bananas.ContentType
	id       uint32
	name     string
	uniqueID uint32
	md5      string // hex
	deps     []uint32
	archive  []byte // .tar.gz
}

func (c content) packet() []byte {
	p := []byte{0, 0, 4, byte(c.typ)}
	p = binary.LittleEndian.AppendUint32(p, c.id)
	p = binary.LittleEndian.AppendUint32(p, uint32(len(c.archive)))
	for _, s := range []string{c.name, "1", "", ""} {
		p = append(append(p, s...), 0)
	}
	p = binary.LittleEndian.AppendUint32(p, c.uniqueID)
	sum := make([]byte, 16)
	_, _ = hex.Decode(sum, []byte(c.md5))
	p = append(append(p, sum...), byte(len(c.deps)))
	for _, d := range c.deps {
		p = binary.LittleEndian.AppendUint32(p, d)
	}
	p = append(p, 0) // no tags
	binary.LittleEndian.PutUint16(p, uint16(len(p)))
	return p
}

// answer serves the content protocol on one connection.
func answer(conn net.Conn, items []content) {
	reader := bufio.NewReader(conn)
	for {
		var size [2]byte
		if _, err := io.ReadFull(reader, size[:]); err != nil {
			return
		}
		body := make([]byte, int(binary.LittleEndian.Uint16(size[:]))-2)
		if _, err := io.ReadFull(reader, body); err != nil {
			return
		}
		var out []byte
		switch body[0] {
		case 0: // list of a type
			for _, c := range items {
				if byte(c.typ) == body[1] {
					out = append(out, c.packet()...)
				}
			}
		case 1: // by ID
			for n := range int(binary.LittleEndian.Uint16(body[1:])) {
				id := binary.LittleEndian.Uint32(body[3+4*n:])
				if at := slices.IndexFunc(items, func(c content) bool { return c.id == id }); at >= 0 {
					out = append(out, items[at].packet()...)
				}
			}
		}
		if _, err := conn.Write(out); err != nil {
			return
		}
	}
}

// fakeBananas returns a client of a content service offering items.
func fakeBananas(t *testing.T, items []content) *bananas.Client {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			wg.Go(func() {
				defer func() { _ = conn.Close() }()
				_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
				answer(conn, items)
			})
		}
	})
	t.Cleanup(func() {
		_ = listener.Close()
		wg.Wait()
	})
	var web *httptest.Server
	web = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			for _, c := range items {
				if strconv.Itoa(int(c.id)) == strings.TrimSpace(string(body)) {
					fmt.Fprintf(w, "%d,%d,%d,%s/%s.tar.gz\n", c.id, c.typ, len(c.archive), web.URL, c.name)
				}
			}
			return
		}
		for _, c := range items {
			if r.URL.Path == "/"+c.name+".tar.gz" {
				_, _ = w.Write(c.archive)
				return
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(web.Close)
	return bananas.NewClient(bananas.Options{TCPAddr: listener.Addr().String(), DownloadIndexURL: web.URL})
}

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), zw.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// grfChecksum returns the checksum the library gives minimalGRF.
func grfChecksum(t *testing.T) string {
	t.Helper()
	library, err := newgrf.NewStore(patientTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := library.Close(); err != nil {
			t.Error(err)
		}
	}()
	items, err := library.Upload("a.grf", strings.NewReader(minimalGRF()), false)
	if err != nil {
		t.Fatal(err)
	}
	return items[0].MD5
}

func TestBananasWithRealServices(t *testing.T) {
	t.Parallel()
	sum := grfChecksum(t)
	client := fakeBananas(t, []content{
		{typ: bananas.TypeNewGRF, id: 1, name: "set", uniqueID: 0x41420102, md5: sum, deps: []uint32{2},
			archive: tarball(t, map[string]string{"set/set.grf": minimalGRF()})},
		{typ: bananas.TypeNewGRF, id: 2, name: "base", uniqueID: 0x41420102, md5: sum,
			archive: tarball(t, map[string]string{"base/base.grf": minimalGRF()})},
		{typ: bananas.TypeScenario, id: 3, name: "island", uniqueID: 3, md5: sum,
			archive: tarball(t, map[string]string{"island/island.scn": "OTTNscenario", "island/readme.txt": "hi"})},
		{typ: bananas.TypeScenario, id: 4, name: "empty", uniqueID: 4, md5: sum,
			archive: tarball(t, map[string]string{"empty/readme.txt": "hi"})},
	})

	env := newM5Env(t, client)
	http1 := env.login(t)
	request := func(method, path, payload string, status int) string {
		t.Helper()
		resp, body := send(t, http1, method, env.url+path, payload)
		if resp.StatusCode != status {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, body)
		}
		return body
	}
	search := func() BananasSearchResponse {
		t.Helper()
		return decode[BananasSearchResponse](t, request(http.MethodGet, "/api/v1/bananas?q=set", "", 200))
	}
	if got := search(); got.Total != 1 || got.Items[0].ContentID != 1 || got.Items[0].Installed || got.UpdatedAt.IsZero() {
		t.Fatalf("search = %+v", got)
	}
	request(http.MethodGet, "/api/v1/bananas?type=nonsense", "", 400)
	request(http.MethodGet, "/api/v1/bananas?limit=x", "", 400)

	// Both items are the same NewGRF, so the dependency alone lands in the
	// library without a check against what this request uploaded.
	got := decode[BananasNewGRFInstallResponse](t,
		request(http.MethodPost, "/api/v1/bananas/install", `{"contentId":1,"includeDependencies":false}`, 201))
	if len(got.Installed) != 1 || got.Installed[0].Filename != "set.tar" || got.Skipped != 0 {
		t.Fatalf("install = %+v", got)
	}
	if found := search(); !found.Items[0].Installed {
		t.Errorf("search after install = %+v", found)
	}
	got = decode[BananasNewGRFInstallResponse](t, request(http.MethodPost, "/api/v1/bananas/install", `{"contentId":1}`, 201))
	if len(got.Installed) != 0 || got.Skipped != 2 {
		t.Errorf("second install = %+v", got)
	}
	request(http.MethodPost, "/api/v1/bananas/install", `{"contentId":99}`, 404)
	request(http.MethodPost, "/api/v1/bananas/install", `{}`, 400)
	request(http.MethodPost, "/api/v1/bananas/install", `{"contentId":1,"type":"ai"}`, 400)

	created := decode[server.ServerView](t, request(http.MethodPost, "/api/v1/servers", `{"name":"Trains"}`, 201))
	request(http.MethodPost, "/api/v1/bananas/install", `{"contentId":3,"type":"scenario"}`, 400)
	request(http.MethodPost, "/api/v1/bananas/install", `{"contentId":3,"type":"scenario","serverId":"nope"}`, 404)
	body := request(http.MethodPost, "/api/v1/bananas/install",
		`{"contentId":3,"type":"scenario","serverId":"`+created.ID+`"}`, 201)
	scenario := decode[BananasScenarioInstallResponse](t, body)
	if len(scenario.InstalledSaves) != 1 || scenario.InstalledSaves[0].Path != "scenario/island.scn" {
		t.Errorf("scenario = %s", body)
	}
	request(http.MethodPost, "/api/v1/bananas/install",
		`{"contentId":4,"type":"scenario","serverId":"`+created.ID+`"}`, 502)

	// A backup of the server can be restored.
	file := decode[backup.BackupFile](t, request(http.MethodPost, "/api/v1/servers/"+created.ID+"/backups", "", 201))
	request(http.MethodDelete, "/api/v1/servers/"+created.ID+"/saves?path=scenario/island.scn", "", 204)
	restored := decode[server.RestoreBackupResult](t, request(http.MethodPost,
		"/api/v1/servers/"+created.ID+"/backups/restore", `{"name":"`+file.Name+`"}`, 200))
	if !slices.Contains(restored.RestoredFiles, "scenario/island.scn") || restored.Server.ID != created.ID {
		t.Errorf("restore = %+v", restored)
	}
}

func TestBananasUnreachable(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	env := newTestEnv(t, testOptions{bananas: bananas.NewClient(bananas.Options{TCPAddr: addr})})
	resp, body := send(t, env.login(t), http.MethodGet, env.url+"/api/v1/bananas", "")
	expectError(t, resp, body, http.StatusBadGateway, CodeUpstream)
}

func TestExtractScenariosIsBounded(t *testing.T) {
	t.Parallel()
	zr, err := gzip.NewReader(bytes.NewReader(tarball(t, map[string]string{"a.scn": "12345"})))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := extractScenarios(archive, 4); !errors.Is(err, bananas.ErrTooLarge) {
		t.Errorf("over the limit: %v", err)
	}
	if files, err := extractScenarios(archive, 5); err != nil || len(files) != 1 {
		t.Errorf("at the limit: %v, %v", files, err)
	}
}

// newM5Env serves the API on top of the real manager, with a content client.
func newM5Env(t *testing.T, client *bananas.Client) *testEnv {
	t.Helper()
	cfg := testConfig()
	cfg.DataDir = patientTempDir(t)
	logger := newTextLogger(&syncBuffer{})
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
			manager, err := server.NewManager(server.Options{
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
	})
}

func TestUpstreamErrorMessages(t *testing.T) {
	t.Parallel()
	const limited = "GitHub API rate limit exceeded; try again later or set GITHUB_TOKEN"
	rateLimited := errors.New(limited)
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"rate limit":   {fmt.Errorf("%w: install: %w: %w", server.ErrUpstream, versions.ErrRateLimited, rateLimited), limited},
		"bare":         {fmt.Errorf("fetch: %w: %w", versions.ErrRateLimited, rateLimited), limited},
		"upstream":     {fmt.Errorf("%w: the service said no", server.ErrUpstream), "the service said no"},
		"unreachable":  {&url.Error{Op: "Get", URL: "http://x", Err: io.ErrUnexpectedEOF}, ""},
		"not upstream": {errors.New("disk on fire"), ""},
	} {
		status, code, message := DescribeServerError(tc.err)
		if tc.want == "" {
			if code == CodeUpstream && name == "not upstream" {
				t.Errorf("%s: code = %s", name, code)
			}
			continue
		}
		if status != http.StatusBadGateway || code != CodeUpstream || !strings.Contains(message, tc.want) ||
			strings.HasPrefix(message, server.ErrUpstream.Error()) {
			t.Errorf("%s: %d %s %q", name, status, code, message)
		}
	}
}
