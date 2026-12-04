package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/backup"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/newgrf"
)

// testGRF builds a minimal NewGRF in container version 1: the sprite count and
// an Action 8 describing the file.
func testGRF(grfid, name string) []byte {
	action8 := append([]byte{0x08, 8}, grfid...)
	action8 = append(append(action8, name...), 0, 0)
	var b bytes.Buffer
	for _, sprite := range [][]byte{binary.LittleEndian.AppendUint32(nil, 1), action8} {
		b.Write(binary.LittleEndian.AppendUint16(nil, uint16(len(sprite))))
		b.WriteByte(0xFF)
		b.Write(sprite)
	}
	b.Write(make([]byte, 6)) // end of sprites and checksum
	return b.Bytes()
}

func newM4Harness(t *testing.T) *harness {
	t.Helper()
	return newHarness(t, func(o *Options) {
		library, err := newgrf.NewStore(o.Config.NewGRFsDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := library.Close(); err != nil {
				t.Error(err)
			}
		})
		backups, err := backup.NewStore(o.DB, o.Config.BackupsDir(), o.Logger)
		if err != nil {
			t.Fatal(err)
		}
		log, err := activity.NewStore(o.DB, activity.Options{Logger: o.Logger})
		if err != nil {
			t.Fatal(err)
		}
		o.NewGRFs, o.Backups, o.Activity = library, backups, log
	})
}

func (h *harness) awaitEvent(t *testing.T, typ events.EventType, id string, count int) []events.Event {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got := h.rec.of(typ, id)
		if len(got) >= count {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d %s events, want %d", len(got), typ, count)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (h *harness) actions(t *testing.T, id string) []string {
	t.Helper()
	entries, err := h.m.ListActivity(context.Background(), activity.ListFilter{ServerID: id})
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, e := range entries {
		actions = append(actions, e.Actor+" "+e.Action)
	}
	return actions
}

func TestNewGRFLibraryAndServers(t *testing.T) {
	t.Parallel()
	h := newM4Harness(t)
	ctx := WithActor(context.Background(), "alice")
	v := h.create(t, CreateRequest{Name: "Trains"}, "")

	if library, err := h.m.ListLibraryNewGRFs(); err != nil || library == nil || len(library) != 0 {
		t.Fatalf("empty library = %v, %v", library, err)
	}
	items, err := h.m.UploadNewGRF(ctx, "My Set.GRF", bytes.NewReader(testGRF("AB\x01\x02", "My Set")), false)
	if err != nil || len(items) != 1 {
		t.Fatalf("upload = %v, %v", items, err)
	}
	item := items[0]
	for name, tc := range map[string]struct {
		filename string
		content  []byte
		want     error
	}{
		"duplicate": {"My Set.grf", testGRF("AB\x01\x02", "My Set"), ErrConflict},
		"bad name":  {"../x.grf", nil, ErrInvalidInput},
		"bad file":  {"x.grf", []byte("nonsense"), ErrInvalidInput},
	} {
		if _, err := h.m.UploadNewGRF(ctx, tc.filename, bytes.NewReader(tc.content), false); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	h.awaitEvent(t, events.TypeNewGRFsChanged, "", 1)

	if entries, err := h.m.GetServerNewGRFs(v.ID); err != nil || entries == nil || len(entries) != 0 {
		t.Fatalf("initial entries = %v, %v", entries, err)
	}
	if _, _, err := h.m.SetServerNewGRFs(ctx, v.ID, []ServerNewGRFInput{{GRFID: "00000000", MD5: item.MD5}}); !errors.Is(err, ErrNotFound) || !errors.Is(err, newgrf.ErrNotFound) {
		t.Errorf("unknown newgrf: %v", err)
	}
	if _, _, err := h.m.SetServerNewGRFs(ctx, "nope", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown server: %v", err)
	}

	input := []ServerNewGRFInput{{GRFID: item.GRFID, MD5: item.MD5, Params: []uint32{1, 2}}}
	entries, view, err := h.m.SetServerNewGRFs(ctx, v.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Runtime.PendingRestart) != 0 {
		t.Errorf("a stopped server waits for %v", view.Runtime.PendingRestart)
	}
	read, err := h.m.GetServerNewGRFs(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range [][]ServerNewGRFEntry{entries, read} {
		if len(got) != 1 || got[0].Name != "My Set" || !got[0].InLibrary || !slices.Equal(got[0].Params, []uint32{1, 2}) {
			t.Fatalf("entries = %+v", got)
		}
	}
	encoded, err := json.Marshal(read[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"grfid":"41420102"`, `"filename":"My Set.grf"`, `"params":[1,2]`, `"name":"My Set"`, `"inLibrary":true`} {
		if !strings.Contains(string(encoded), field) {
			t.Errorf("JSON %s lacks %s", encoded, field)
		}
	}
	if _, err := os.Stat(filepath.Join(h.dir(v.ID), "newgrf", "My Set.grf")); err != nil {
		t.Errorf("synced file: %v", err)
	}

	library, err := h.m.ListLibraryNewGRFs()
	if err != nil || len(library) != 1 || !slices.Equal(library[0].UsedBy, []ServerRef{{ID: v.ID, Name: "Trains"}}) {
		t.Fatalf("library = %+v, %v", library, err)
	}
	if err := h.m.DeleteNewGRF(ctx, "My Set.grf", false); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete of a used file: %v", err)
	}
	if err := h.m.DeleteNewGRF(ctx, "My Set.grf", true); err != nil {
		t.Fatal(err)
	}
	if err := h.m.DeleteNewGRF(ctx, "other.grf", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete of a missing file: %v", err)
	}
	read, err = h.m.GetServerNewGRFs(v.ID)
	if err != nil || len(read) != 1 || read[0].InLibrary || read[0].Name != "My Set.grf" {
		t.Errorf("entries without library file = %+v, %v", read, err)
	}

	// A running server needs a restart.
	h.running(t, v.ID)
	_, view, err = h.m.SetServerNewGRFs(ctx, v.ID, []ServerNewGRFInput{})
	if err != nil || !slices.Equal(view.Runtime.PendingRestart, []string{"newgrf"}) {
		t.Fatalf("pending = %v, %v", view.Runtime.PendingRestart, err)
	}
	h.awaitConfigEvent(t, v.ID, func(s ServerView) bool { return slices.Contains(s.Runtime.PendingRestart, "newgrf") })
	if got := h.actions(t, v.ID); !slices.Contains(got, "alice "+activity.ActionConfigUpdated) {
		t.Errorf("activity = %v", got)
	}
	all := h.actions(t, "")
	for _, want := range []string{"alice " + activity.ActionNewGRFUploaded, "alice " + activity.ActionNewGRFDeleted} {
		if !slices.Contains(all, want) {
			t.Errorf("activity %v lacks %q", all, want)
		}
	}
}

func TestServerBackups(t *testing.T) {
	t.Parallel()
	h := newM4Harness(t)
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

func TestWithoutOptionalStores(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	v := h.create(t, CreateRequest{}, "")
	if _, err := h.m.ListLibraryNewGRFs(); err == nil {
		t.Error("library without a store")
	}
	if _, err := h.m.GetServerNewGRFs(v.ID); err == nil {
		t.Error("newgrfs without a store")
	}
	if _, err := h.m.CreateBackup(context.Background(), v.ID, false); err == nil {
		t.Error("backup without a store")
	}
	if err := h.m.Delete(context.Background(), v.ID, false); err != nil {
		t.Error(err)
	}
}
