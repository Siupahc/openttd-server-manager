package server

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/ulikunitz/xz"
	"github.com/ulikunitz/xz/lzma"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/versions"
)

const testRelease = "15.3"

// releaseServer offers testRelease, its binary being content.
func releaseServer(t *testing.T, content []byte) string {
	t.Helper()
	var buf bytes.Buffer
	compressed, err := xz.WriterConfig{DictCap: 4096, Matcher: lzma.HashTable4}.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	w := tar.NewWriter(compressed)
	top := "openttd-" + testRelease + "-linux-generic-amd64/"
	if err := w.WriteHeader(&tar.Header{Name: top + "openttd", Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(w.Close(), compressed.Close()); err != nil {
		t.Fatal(err)
	}
	id := "openttd-" + testRelease + "-linux-generic-amd64.tar.xz"
	files := map[string]string{
		"/latest.yaml":                       "latest:\n- version: " + testRelease + "\n  name: stable\n",
		"/":                                  `<a href="` + testRelease + `/">` + testRelease + `/</a>`,
		"/" + testRelease + "/manifest.yaml": fmt.Sprintf("files:\n- id: %s\n  sha256sum: %x\n", id, sha256.Sum256(buf.Bytes())),
		"/" + testRelease + "/" + id:         buf.String(),
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

// newM5Harness is newM4Harness with a version manager. The releases it installs
// run the fake OpenTTD of the test binary, through a script: compressing the
// binary itself takes a minute with the race detector.
func newM5Harness(t *testing.T) (*harness, *versions.Manager) {
	t.Helper()
	binary, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	url := releaseServer(t, fmt.Appendf(nil, "#!/bin/sh\nexec '%s' \"$@\"\n", binary))
	var releases *versions.Manager
	h := newHarness(t, func(o *Options) {
		releases, err = versions.NewManager(versions.Options{
			Dir: o.Config.VersionsDir(), BasesetDirs: []string{filepath.Join(o.Config.DataDir, "none")},
			BaseURL: url, GOOS: "linux", GOARCH: "amd64", Logger: slog.New(slog.DiscardHandler),
		})
		if err != nil {
			t.Fatal(err)
		}
		activityLog, err := activity.NewStore(o.DB, activity.Options{Logger: o.Logger})
		if err != nil {
			t.Fatal(err)
		}
		o.Versions, o.Activity = releases, activityLog
	})
	return h, releases
}

func (h *harness) install(t *testing.T, ctx context.Context) {
	t.Helper()
	installed, err := h.m.InstallOpenTTDVersion(ctx, testRelease)
	if err != nil || installed.Version != testRelease {
		t.Fatalf("install = %+v, %v", installed, err)
	}
	// Windows does not run scripts, and only starts files with an executable extension.
	if runtime.GOOS == "windows" {
		content, err := os.ReadFile(os.Args[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(installed.BinaryPath+".exe", content, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func (h *harness) pin(t *testing.T, id, version string) ServerView {
	t.Helper()
	view, err := h.m.UpdateServer(context.Background(), id, UpdateServerRequest{OpenTTDVersion: &version})
	if err != nil {
		t.Fatalf("pin %q: %v", version, err)
	}
	return view
}

func TestOpenTTDVersions(t *testing.T) {
	t.Parallel()
	h, releases := newM5Harness(t)
	ctx := WithActor(context.Background(), "alice")

	for _, bad := range []string{"../x", testRelease} {
		if _, err := h.m.Create(ctx, CreateRequest{Name: "x", OpenTTDVersion: bad}); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("create with %q: %v", bad, err)
		}
	}
	catalog, err := h.m.ListOpenTTDVersions(ctx, false)
	if err != nil || catalog.UsedBy == nil || len(catalog.UsedBy) != 0 || catalog.LatestStable != testRelease {
		t.Fatalf("catalog = %+v, %v", catalog, err)
	}
	h.install(t, ctx)
	h.awaitEvent(t, events.TypeVersionsChanged, "", 1)

	v := h.create(t, CreateRequest{Name: "Trains", OpenTTDVersion: testRelease}, "")
	if v.OpenTTDVersion != testRelease || h.stored(t, v.ID).OpenTTDVersion != testRelease {
		t.Fatalf("created = %+v", v)
	}
	catalog, err = h.m.ListOpenTTDVersions(ctx, true)
	if err != nil || !slices.Equal(catalog.UsedBy[testRelease], []ServerRef{{ID: v.ID, Name: "Trains"}}) {
		t.Fatalf("used by = %+v, %v", catalog.UsedBy, err)
	}
	missing := "14.1"
	if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{OpenTTDVersion: &missing}); !errors.Is(err, ErrInvalidInput) || errors.Is(err, ErrNotFound) {
		t.Errorf("pin a missing version: %v", err)
	}

	// The running process keeps its release until it is restarted.
	h.running(t, v.ID)
	if view := h.pin(t, v.ID, ""); !slices.Equal(view.Runtime.PendingRestart, []string{"openttd_version"}) {
		t.Errorf("pending = %v", view.Runtime.PendingRestart)
	}
	if err := h.m.DeleteOpenTTDVersion(ctx, testRelease, true); !errors.Is(err, ErrConflict) {
		t.Errorf("delete of the running release: %v", err)
	}
	if view := h.pin(t, v.ID, testRelease); len(view.Runtime.PendingRestart) != 0 {
		t.Errorf("pending after going back = %v", view.Runtime.PendingRestart)
	}
	h.stop(t, v.ID)

	if err := h.m.DeleteOpenTTDVersion(ctx, testRelease, false); !errors.Is(err, ErrConflict) {
		t.Errorf("delete of a pinned release: %v", err)
	}
	if err := h.m.DeleteOpenTTDVersion(ctx, testRelease, true); err != nil {
		t.Fatal(err)
	}
	// The server keeps its release, which it needs to start: another one could
	// upgrade its savegames for good.
	if h.view(t, v.ID).OpenTTDVersion != testRelease || h.stored(t, v.ID).OpenTTDVersion != testRelease {
		t.Error("the server was unpinned")
	}
	if err := h.m.Start(ctx, v.ID); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "not available") {
		t.Errorf("start without the release: %v", err)
	}
	h.awaitEvent(t, events.TypeVersionsChanged, "", 2)
	// The server is still pinned to it: only a forced deletion finds it gone.
	if err := h.m.DeleteOpenTTDVersion(ctx, testRelease, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
	all := h.actions(t, "")
	for _, want := range []string{"alice " + activity.ActionVersionInstalled, "alice " + activity.ActionVersionDeleted} {
		if !slices.Contains(all, want) {
			t.Errorf("activity %v lacks %q", all, want)
		}
	}

	// A pinned release that disappeared stops the server from starting.
	h.install(t, ctx)
	h.pin(t, v.ID, testRelease)
	if err := releases.Delete(testRelease); err != nil {
		t.Fatal(err)
	}
	if err := h.m.Start(ctx, v.ID); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "not available") {
		t.Errorf("start without the release: %v", err)
	}
	description := "still editable"
	if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{Description: &description}); err != nil {
		t.Errorf("update with a missing release: %v", err)
	}
}

func TestWithoutVersionManager(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	if _, err := h.m.Create(context.Background(), CreateRequest{Name: "x", OpenTTDVersion: testRelease}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("create: %v", err)
	}
	if _, err := h.m.ListOpenTTDVersions(context.Background(), false); err == nil {
		t.Error("catalog without a version manager")
	}
}

func TestRestoreBackup(t *testing.T) {
	t.Parallel()
	h := newM4Harness(t)
	ctx := WithActor(context.Background(), "alice")
	v := h.create(t, CreateRequest{Name: "Trains"}, "")
	if _, err := h.m.UploadSave(ctx, v.ID, "kept.sav", strings.NewReader("OTTNkept"), false); err != nil {
		t.Fatal(err)
	}
	file, err := h.m.CreateBackup(ctx, v.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.PatchSettings(ctx, v.ID, map[string]any{"network.server_name": "Planes", "network.max_clients": 7}); err != nil {
		t.Fatal(err)
	}
	if err := h.m.DeleteSave(ctx, v.ID, "kept.sav"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.UploadSave(ctx, v.ID, "later.sav", strings.NewReader("OTTNlater"), false); err != nil {
		t.Fatal(err)
	}
	secrets, err := os.ReadFile(filepath.Join(h.dir(v.ID), "secrets.cfg"))
	if err != nil {
		t.Fatal(err)
	}

	h.running(t, v.ID)
	if _, err := h.m.RestoreBackup(ctx, v.ID, file.Name); !errors.Is(err, ErrConflict) {
		t.Fatalf("restore of a running server: %v", err)
	}
	h.stop(t, v.ID)

	result, err := h.m.RestoreBackup(ctx, v.ID, file.Name)
	if err != nil {
		t.Fatal(err)
	}
	if result.BackupName != file.Name || !slices.Contains(result.RestoredFiles, "save/kept.sav") {
		t.Errorf("result = %+v", result)
	}
	if s := result.Server; s.Name != "Trains" || s.Config.MaxClients != v.Config.MaxClients || h.stored(t, v.ID).Name != "Trains" {
		t.Errorf("restored server = %+v", s)
	}
	files, err := h.m.ListSaves(v.ID)
	if err != nil || len(files) != 1 || files[0].Path != "kept.sav" {
		t.Errorf("saves = %+v, %v", files, err)
	}
	if after, err := os.ReadFile(filepath.Join(h.dir(v.ID), "secrets.cfg")); err != nil || !bytes.Equal(after, secrets) {
		t.Errorf("secrets.cfg changed: %v", err)
	}
	h.awaitEvent(t, events.TypeServerBackupsChanged, v.ID, 2)
	if got := h.actions(t, v.ID); !slices.Contains(got, "alice "+activity.ActionBackupRestored) {
		t.Errorf("activity = %v", got)
	}
	h.running(t, v.ID) // the restored server works
	h.stop(t, v.ID)

	for name, tc := range map[string]struct {
		id, backup string
		want       error
	}{
		"unknown server": {"nope", file.Name, ErrNotFound},
		"traversal":      {v.ID, "../secrets.cfg", ErrInvalidInput},
		"missing":        {v.ID, "backup-20000101-000000.tar.gz", ErrNotFound},
	} {
		if _, err := h.m.RestoreBackup(ctx, tc.id, tc.backup); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if err := os.WriteFile(filepath.Join(h.opts.Config.BackupsDir(), v.ID, file.Name), []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.RestoreBackup(ctx, v.ID, file.Name); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("damaged archive: %v", err)
	}
}
