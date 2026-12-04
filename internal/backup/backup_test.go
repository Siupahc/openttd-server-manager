package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"openttd-server-manager/internal/db"
)

const serverID = "srv-1"

var baseTime = time.Date(2026, 12, 3, 19, 0, 0, 0, time.UTC)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newStore(t *testing.T) (*Store, *clock) {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, db.Memory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := db.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{serverID, "srv-2", "srv-3"} {
		if _, err := conn.ExecContext(ctx,
			`INSERT INTO servers (id, name, game_port, admin_port, created_at, updated_at) VALUES (?, ?, ?, ?, '', '')`,
			id, id, 3979+i, 14000+i); err != nil {
			t.Fatal(err)
		}
	}
	s, err := NewStore(conn, filepath.Join(t.TempDir(), "backups"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{now: baseTime}
	s.now = c.Now
	return s, c
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newServerDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"openttd.cfg":                    "main",
		"private.cfg":                    "private",
		"secrets.cfg":                    "TOPSECRET",
		".secrets.cfg.tmp-123":           "TOPSECRET",
		"save/game.sav":                  "game",
		"save/secrets.cfg":               "TOPSECRET",
		"save/SECRETS.CFG.bak":           "TOPSECRET",
		"save/.tmp-abc":                  "temp",
		"save/.upload-XYZ.tmp":           "temp",
		"save/autosave/auto1.sav":        "auto",
		"newgrf/pack/trains.grf":         "grf",
		"newgrf/pack/secrets.cfg":        "TOPSECRET",
		"newgrf/.private.cfg.tmp-9":      "temp",
		"logs/server.log":                "log",
		"unrelated.txt":                  "no",
		"newgrf/secrets.cfg/nested.file": "TOPSECRET",
	} {
		write(t, dir, name, content)
	}
	return dir
}

func readArchive(t *testing.T, s *Store, name string) (map[string]string, Manifest) {
	t.Helper()
	f, info, err := s.Open(serverID, name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || st.Size() != info.SizeBytes {
		t.Fatalf("size mismatch: %v %v", info, err)
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	files := map[string]string{}
	var manifest Manifest
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == manifestName {
			if err := json.Unmarshal(data, &manifest); err != nil {
				t.Fatal(err)
			}
		}
		files[h.Name] = string(data)
	}
	return files, manifest
}

func create(t *testing.T, s *Store, dir string, autosaves bool, keep int) BackupFile {
	t.Helper()
	b, err := s.Create(context.Background(), serverID, "My Server", dir, autosaves, keep)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func names(t *testing.T, s *Store) []string {
	t.Helper()
	list, err := s.List(serverID)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, b := range list {
		out = append(out, b.Name)
	}
	return out
}

func TestCreateContents(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		autosaves bool
		want      []string
	}{
		{"without autosaves", false, []string{"newgrf/pack/trains.grf", "openttd.cfg", "private.cfg", "save/game.sav"}},
		{"with autosaves", true, []string{"newgrf/pack/trains.grf", "openttd.cfg", "private.cfg", "save/autosave/auto1.sav", "save/game.sav"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newStore(t)
			b := create(t, s, newServerDir(t), tc.autosaves, 0)
			if b.Name != "backup-20261203-190000.tar.gz" || !b.CreatedAt.Equal(baseTime) || b.SizeBytes <= 0 {
				t.Fatalf("unexpected backup %+v", b)
			}
			files, m := readArchive(t, s, b.Name)
			for name, content := range files {
				if strings.Contains(content, "TOPSECRET") {
					t.Errorf("secret leaked through %s", name)
				}
			}
			got := slices.Sorted(maps.Keys(files))
			want := slices.Sorted(slices.Values(append(slices.Clone(tc.want), manifestName)))
			if !slices.Equal(got, want) {
				t.Errorf("entries = %v, want %v", got, want)
			}
			if listed := slices.Sorted(slices.Values(m.Files)); !slices.Equal(listed, tc.want) {
				t.Errorf("manifest files = %v, want %v", listed, tc.want)
			}
			if m.Version != 1 || m.ServerID != serverID || m.ServerName != "My Server" ||
				m.IncludeAutosaves != tc.autosaves || !m.CreatedAt.Equal(baseTime) {
				t.Errorf("manifest = %+v", m)
			}
			if files["save/game.sav"] != "game" {
				t.Errorf("save content = %q", files["save/game.sav"])
			}
		})
	}
}

func TestCreateSkipsLinks(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	dir := newServerDir(t)
	outside := t.TempDir()
	write(t, outside, "outside.sav", "OUTSIDE")

	links := map[string]string{
		"save/out.sav":     filepath.Join(outside, "outside.sav"),
		"save/outdir":      outside,
		"save/secret.sav":  filepath.Join("..", "secrets.cfg"),
		"newgrf/rootlink":  "..",
		"save/dangling.sv": filepath.Join(outside, "missing"),
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	files, _ := readArchive(t, s, create(t, s, dir, true, 0).Name)
	for name, content := range files {
		if _, linked := links[name]; linked || strings.Contains(content, "OUTSIDE") ||
			strings.Contains(content, "TOPSECRET") || strings.HasPrefix(name, "newgrf/rootlink") {
			t.Errorf("link followed: %s", name)
		}
	}
}

func TestCreateSkipsHardLinkedSecrets(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	dir := newServerDir(t)
	if err := os.Link(filepath.Join(dir, "secrets.cfg"), filepath.Join(dir, "save", "innocent.sav")); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	files, _ := readArchive(t, s, create(t, s, dir, false, 0).Name)
	if _, ok := files["save/innocent.sav"]; ok {
		t.Error("hard link to secrets.cfg archived")
	}
}

func TestCreateFailures(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	ctx := context.Background()
	if _, err := s.Create(ctx, serverID, "x", filepath.Join(t.TempDir(), "missing"), false, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing dir: %v", err)
	}
	for _, id := range []string{"", "..", "a/b", `a\b`, "."} {
		if _, err := s.Create(ctx, id, "x", t.TempDir(), false, 0); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("id %q: %v", id, err)
		}
		if err := s.DeleteServer(id); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("delete server %q: %v", id, err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Create(cancelled, serverID, "x", newServerDir(t), false, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(s.dir, serverID))
	if err != nil || len(entries) != 0 {
		t.Errorf("left behind: %v %v", entries, err)
	}
}

func TestListAndRetention(t *testing.T) {
	t.Parallel()
	s, c := newStore(t)
	list, err := s.List(serverID)
	if err != nil || list == nil || len(list) != 0 {
		t.Fatalf("empty list = %#v, %v", list, err)
	}
	dir := newServerDir(t)
	a := create(t, s, dir, false, 0)
	b := create(t, s, dir, false, 0) // same second
	if b.Name != "backup-20261203-190000-2.tar.gz" {
		t.Fatalf("suffix name = %s", b.Name)
	}
	c.Advance(time.Minute)
	d := create(t, s, dir, false, 0)
	if got, want := names(t, s), []string{d.Name, b.Name, a.Name}; !slices.Equal(got, want) {
		t.Fatalf("list = %v, want %v", got, want)
	}
	write(t, filepath.Join(s.dir, serverID), "backup-manual.tar.gz", "kept")
	write(t, filepath.Join(s.dir, serverID), ".tmp-stale", "stale")

	c.Advance(time.Minute)
	e := create(t, s, dir, false, 2)
	got := names(t, s)
	slices.Sort(got)
	want := []string{d.Name, e.Name, "backup-manual.tar.gz"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("after prune = %v, want %v", got, want)
	}
	if _, err := os.Stat(filepath.Join(s.dir, serverID, ".tmp-stale")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale temp not removed: %v", err)
	}
}

func TestRetentionKeepsNewest(t *testing.T) {
	t.Parallel()
	s, c := newStore(t)
	dir := newServerDir(t)
	for range 3 { // all within one second
		b := create(t, s, dir, false, 1)
		if got := names(t, s); !slices.Equal(got, []string{b.Name}) {
			t.Fatalf("list = %v, want %s", got, b.Name)
		}
	}
	c.Advance(-time.Hour) // clock stepping backwards
	b := create(t, s, dir, false, 1)
	if got := names(t, s); !slices.Equal(got, []string{b.Name}) {
		t.Fatalf("list = %v, want %s", got, b.Name)
	}
}

func TestOpenDeleteValidation(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	write(t, s.dir, "backup-outside.tar.gz", "x")
	b := create(t, s, newServerDir(t), false, 0)

	for _, name := range []string{
		"", "..", "../backup-outside.tar.gz", `..\backup-outside.tar.gz`, "backup-../x.tar.gz",
		"/etc/passwd", "secrets.cfg", "backup-.tar.gz", "backup-a.tar.gz/..", "backup-a.zip", b.Name + "\n",
	} {
		if f, _, err := s.Open(serverID, name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("open %q: %v", name, err)
			if f != nil {
				f.Close()
			}
		}
		if err := s.Delete(serverID, name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("delete %q: %v", name, err)
		}
	}
	for _, id := range []string{"..", "../backups", ""} {
		if _, _, err := s.Open(id, "backup-outside.tar.gz"); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("open in %q: %v", id, err)
		}
		if err := s.Delete(id, "backup-outside.tar.gz"); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("delete in %q: %v", id, err)
		}
	}
	for _, id := range []string{serverID, "srv-2"} {
		if _, _, err := s.Open(id, "backup-missing.tar.gz"); !errors.Is(err, ErrNotFound) {
			t.Errorf("open missing: %v", err)
		}
		if err := s.Delete(id, "backup-missing.tar.gz"); !errors.Is(err, ErrNotFound) {
			t.Errorf("delete missing: %v", err)
		}
	}
	if err := s.Delete(serverID, b.Name); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(serverID, b.Name); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}

	create(t, s, newServerDir(t), false, 0)
	for range 2 {
		if err := s.DeleteServer(serverID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(s.dir, serverID)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("directory remains: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "backup-outside.tar.gz")); err != nil {
		t.Errorf("outside file affected: %v", err)
	}
}

func TestSchedules(t *testing.T) {
	t.Parallel()
	s, c := newStore(t)
	ctx := context.Background()

	got, err := s.GetSchedule(ctx, serverID)
	want := Schedule{ServerID: serverID, IntervalMinutes: 360, KeepCount: 10}
	if err != nil || got != want {
		t.Fatalf("defaults = %+v, %v", got, err)
	}
	if list, err := s.ListEnabledSchedules(ctx); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("empty list = %#v, %v", list, err)
	}
	if err := s.RecordRun(ctx, serverID, baseTime, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("record without row: %v", err)
	}

	for _, bad := range []Schedule{
		{IntervalMinutes: 60, KeepCount: 1},
		{ServerID: serverID, IntervalMinutes: 14, KeepCount: 1},
		{ServerID: serverID, IntervalMinutes: 43201, KeepCount: 1},
		{ServerID: serverID, IntervalMinutes: 60, KeepCount: 0},
		{ServerID: serverID, IntervalMinutes: 60, KeepCount: 101},
	} {
		if _, err := s.SaveSchedule(ctx, bad); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("save %+v: %v", bad, err)
		}
	}
	if _, err := s.SaveSchedule(ctx, Schedule{ServerID: "nope", IntervalMinutes: 15, KeepCount: 1}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown server: %v", err)
	}

	in := Schedule{ServerID: serverID, Enabled: true, IntervalMinutes: 15, KeepCount: 100, LastRunAt: "ignored", LastError: "ignored"}
	saved, err := s.SaveSchedule(ctx, in)
	if err != nil || saved.LastRunAt != "" || saved.LastError != "" || saved.UpdatedAt != "2026-12-03T19:00:00Z" {
		t.Fatalf("insert = %+v, %v", saved, err)
	}
	if err := s.RecordRun(ctx, serverID, baseTime.In(time.FixedZone("x", 3600)), "boom"); err != nil {
		t.Fatal(err)
	}
	c.Advance(time.Hour)
	in.IntervalMinutes, in.KeepCount, in.IncludeAutosaves = 43200, 1, true
	saved, err = s.SaveSchedule(ctx, in)
	want = Schedule{
		ServerID: serverID, Enabled: true, IntervalMinutes: 43200, KeepCount: 1, IncludeAutosaves: true,
		LastRunAt: "2026-12-03T19:00:00Z", LastError: "boom", UpdatedAt: "2026-12-03T20:00:00Z",
	}
	if err != nil || saved != want {
		t.Fatalf("update = %+v, %v", saved, err)
	}
	if list, err := s.ListEnabledSchedules(ctx); err != nil || !slices.Equal(list, []Schedule{want}) {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

type call struct {
	serverID  string
	autosaves bool
	keep      int
}

type fakeRunner struct {
	mu    sync.Mutex
	calls []call
	run   func(ctx context.Context, serverID string) error
}

func (r *fakeRunner) RunScheduledBackup(ctx context.Context, id string, autosaves bool, keep int) error {
	r.mu.Lock()
	r.calls = append(r.calls, call{id, autosaves, keep})
	r.mu.Unlock()
	if r.run != nil {
		return r.run(ctx, id)
	}
	return nil
}

func (r *fakeRunner) take() []call {
	r.mu.Lock()
	defer r.mu.Unlock()
	calls := r.calls
	r.calls = nil
	return calls
}

func save(t *testing.T, s *Store, schedule Schedule) {
	t.Helper()
	if _, err := s.SaveSchedule(context.Background(), schedule); err != nil {
		t.Fatal(err)
	}
}

func TestRunOnce(t *testing.T) {
	t.Parallel()
	s, c := newStore(t)
	ctx := context.Background()
	save(t, s, Schedule{ServerID: serverID, Enabled: true, IntervalMinutes: 15, KeepCount: 3, IncludeAutosaves: true})
	save(t, s, Schedule{ServerID: "srv-2", Enabled: true, IntervalMinutes: 60, KeepCount: 5})
	save(t, s, Schedule{ServerID: "srv-3", IntervalMinutes: 15, KeepCount: 5})

	r := &fakeRunner{run: func(_ context.Context, id string) error {
		if id == serverID {
			return errors.New("disk full")
		}
		return nil
	}}
	sched := NewScheduler(s, r, slog.New(slog.DiscardHandler))
	sched.Now = c.Now

	sched.RunOnce(ctx)
	if got, want := r.take(), []call{{serverID, true, 3}, {"srv-2", false, 5}}; !slices.Equal(got, want) {
		t.Fatalf("first run = %v, want %v", got, want)
	}
	for id, wantErr := range map[string]string{serverID: "disk full", "srv-2": ""} {
		got, err := s.GetSchedule(ctx, id)
		if err != nil || got.LastError != wantErr || got.LastRunAt != "2026-12-03T19:00:00Z" {
			t.Errorf("%s = %+v, %v", id, got, err)
		}
	}

	c.Advance(15*time.Minute - time.Second)
	sched.RunOnce(ctx)
	if got := r.take(); len(got) != 0 {
		t.Fatalf("ran before due: %v", got)
	}
	c.Advance(time.Second)
	sched.RunOnce(ctx)
	if got, want := r.take(), []call{{serverID, true, 3}}; !slices.Equal(got, want) {
		t.Fatalf("due run = %v, want %v", got, want)
	}
}

func TestRunOncePanic(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	save(t, s, Schedule{ServerID: serverID, Enabled: true, IntervalMinutes: 15, KeepCount: 1})
	r := &fakeRunner{run: func(context.Context, string) error { panic("kaboom") }}
	NewScheduler(s, r, slog.New(slog.DiscardHandler)).RunOnce(context.Background())
	got, err := s.GetSchedule(context.Background(), serverID)
	if err != nil || !strings.Contains(got.LastError, "kaboom") || got.LastRunAt == "" {
		t.Fatalf("schedule = %+v, %v", got, err)
	}
}

func TestStartAndShutdown(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	save(t, s, Schedule{ServerID: serverID, Enabled: true, IntervalMinutes: 15, KeepCount: 1})
	started := make(chan struct{})
	r := &fakeRunner{run: func(ctx context.Context, _ string) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}}
	sched := NewScheduler(s, r, slog.New(slog.DiscardHandler))
	sched.Interval = time.Millisecond
	sched.Wait() // never started

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sched.Start(ctx)
	sched.Start(ctx)
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("no run")
	}
	cancel()
	sched.Wait()

	got, err := s.GetSchedule(context.Background(), serverID)
	if err != nil || got.LastRunAt == "" || got.LastError != context.Canceled.Error() {
		t.Fatalf("schedule = %+v, %v", got, err)
	}
	if calls := r.take(); len(calls) != 1 {
		t.Fatalf("calls = %v", calls)
	}
}
