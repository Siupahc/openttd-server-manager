package server

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/backup"
	"openttd-server-manager/internal/events"
)

func TestServerBackups(t *testing.T) {
	t.Parallel()
	h := newStoreHarness(t)
	ctx := WithActor(context.Background(), "alice")
	v := h.create(t, CreateRequest{Name: "Trains"}, "")
	if got := h.m.ServerName(v.ID); got != "Trains" {
		t.Errorf("ServerName = %q", got)
	}
	if got := h.m.ServerName("nope"); got != "" {
		t.Errorf("ServerName of a missing server = %q", got)
	}

	schedule, files, err := h.m.ListBackups(ctx, v.ID)
	if err != nil || schedule.Enabled || files == nil || len(files) != 0 {
		t.Fatalf("initial = %+v %v %v", schedule, files, err)
	}
	if _, err := h.m.SaveBackupSchedule(ctx, v.ID, backup.Schedule{IntervalMinutes: 1, KeepCount: 1}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("short interval: %v", err)
	}
	if _, err := h.m.CreateBackup(ctx, "nope", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown server: %v", err)
	}

	manual, err := h.m.CreateBackup(ctx, v.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	f, meta, err := h.m.OpenBackup(v.ID, manual.Name)
	if err != nil || meta.SizeBytes == 0 {
		t.Fatalf("open = %+v, %v", meta, err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.m.OpenBackup(v.ID, "../secrets.cfg"); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("traversal: %v", err)
	}

	saved, err := h.m.SaveBackupSchedule(ctx, v.ID, backup.Schedule{ServerID: "other", Enabled: true, IntervalMinutes: 60, KeepCount: 1})
	if err != nil || saved.ServerID != v.ID {
		t.Fatalf("save = %+v, %v", saved, err)
	}
	backup.NewScheduler(h.opts.Backups, h.m, h.opts.Logger).RunOnce(context.Background())
	schedule, files, err = h.m.ListBackups(ctx, v.ID)
	if err != nil || schedule.LastRunAt == "" || schedule.LastError != "" {
		t.Fatalf("after the run = %+v, %v", schedule, err)
	}
	// keepCount 1 pruned the manual backup.
	if len(files) != 1 || files[0].Name == manual.Name {
		t.Fatalf("backups = %+v", files)
	}
	// Two changes, the scheduled backup and the record of its run.
	published := h.awaitEvent(t, events.TypeServerBackupsChanged, v.ID, 4)
	if data := published[len(published)-1].Data.(BackupsChangedData); data.Schedule.LastRunAt == "" || len(data.Backups) != 1 {
		t.Errorf("last event = %+v", data)
	}

	if err := h.m.DeleteBackup(ctx, v.ID, files[0].Name); err != nil {
		t.Fatal(err)
	}
	if err := h.m.DeleteBackup(ctx, v.ID, files[0].Name); !errors.Is(err, ErrNotFound) || !errors.Is(err, backup.ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
	got := h.actions(t, v.ID)
	for _, want := range []string{
		"alice " + activity.ActionBackupCreated, "system " + activity.ActionBackupCreated, "alice " + activity.ActionBackupDeleted,
	} {
		if !slices.Contains(got, want) {
			t.Errorf("activity %v lacks %q", got, want)
		}
	}

	if _, err := h.m.CreateBackup(ctx, v.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := h.m.Delete(ctx, v.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(h.opts.Config.BackupsDir(), v.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("backups of the deleted server remain: %v", err)
	}
}

func TestRestoreBackup(t *testing.T) {
	t.Parallel()
	h := newStoreHarness(t)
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
