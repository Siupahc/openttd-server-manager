package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"openttd-server-manager/internal/backup"
	"openttd-server-manager/internal/server"
)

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

func (f *fakeServers) RestoreBackup(_ context.Context, id, name string) (server.RestoreBackupResult, error) {
	return server.RestoreBackupResult{BackupName: name, Server: server.ServerView{ID: id}}, f.record("restore %s %s", id, name)
}

func TestBackupRoutesRequireAuthAndMethods(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	expectRoutesRequireAuth(t, env, client, []route{
		{http.MethodGet, "/api/v1/servers/a/backups"},
		{http.MethodPut, "/api/v1/servers/a/backups/schedule"},
		{http.MethodPost, "/api/v1/servers/a/backups"},
		{http.MethodGet, "/api/v1/servers/a/backups/download?name=x"},
		{http.MethodDelete, "/api/v1/servers/a/backups?name=x"},
		{http.MethodPost, "/api/v1/servers/a/backups/restore"},
	})
}

func TestBackupRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	call := routeCaller(t, env, client)
	body := call(http.MethodGet, "/api/v1/servers/a/backups", "", 200, "backups a")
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

	body = call(http.MethodPost, "/api/v1/servers/a/backups/restore", `{"name":"backup-a.tar.gz"}`, 200, "restore a backup-a.tar.gz")
	if !strings.Contains(body, `"restoredFiles":[]`) || !strings.Contains(body, `"server":{"id":"a"`) {
		t.Errorf("restore = %s", body)
	}
	call(http.MethodPost, "/api/v1/servers/a/backups/restore", `{}`, 400)
	call(http.MethodPost, "/api/v1/servers/a/backups/restore", "", 400)
}

func TestBackupsWithRealServices(t *testing.T) {
	t.Parallel()
	env := newRealEnv(t, nil)
	client := env.login(t)
	call := caller(t, client, env.url)
	view := decode[server.ServerView](t, call(http.MethodPost, "/api/v1/servers", `{"name":"One"}`, 201))
	base := "/api/v1/servers/" + view.ID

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
	if body := call(http.MethodGet, base+"/backups/download"+query, "", 404); errorOf(t, body).Message != "backup not found" {
		t.Errorf("missing backup = %s", body)
	}
	call(http.MethodGet, "/api/v1/servers/nope/backups", "", 404)

	// A backup of the server can be restored.
	resp, body := postForm(t, client, env.url+base+"/saves/upload", fileField("island.scn", "OTTNscenario"))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload = %d %s", resp.StatusCode, body)
	}
	file = decode[backup.BackupFile](t, call(http.MethodPost, base+"/backups", "", 201))
	call(http.MethodDelete, base+"/saves?path=scenario/island.scn", "", 204)
	restored := decode[server.RestoreBackupResult](t, call(http.MethodPost,
		base+"/backups/restore", `{"name":"`+file.Name+`"}`, 200))
	if !slices.Contains(restored.RestoredFiles, "scenario/island.scn") || restored.Server.ID != view.ID {
		t.Errorf("restore = %+v", restored)
	}
}
