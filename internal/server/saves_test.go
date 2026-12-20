package server

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/openttd/ini"
	"openttd-server-manager/internal/process"
	"openttd-server-manager/internal/saves"
)

// writeSave creates a savegame of the given age below the server directory.
func (h *harness) writeSave(t *testing.T, id, rel string, age time.Duration) string {
	t.Helper()
	path := filepath.Join(h.dir(id), filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(completeSave), 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return path
}

func (h *harness) awaitSavesEvent(t *testing.T, id string, cond func([]saves.SaveFile) bool) {
	t.Helper()
	eventually(t, "saves_changed event", func() bool {
		all := h.rec.of(events.TypeServerSavesChanged, id)
		return len(all) > 0 && cond(all[len(all)-1].Data.(SavesChangedData).Saves)
	})
}

func savePaths(files []saves.SaveFile) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.Path
	}
	slices.Sort(out)
	return out
}

func TestSaveFiles(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{}, "")

	list, err := h.m.ListSaves(v.ID)
	if err != nil || list == nil || len(list) != 0 {
		t.Fatalf("list = %#v, %v", list, err)
	}
	file, err := h.m.UploadSave(ctx, v.ID, "World.SAV", strings.NewReader(completeSave), false)
	if err != nil || file.Path != "World.sav" || file.Kind != saves.KindManual {
		t.Fatalf("upload = %+v, %v", file, err)
	}
	h.awaitSavesEvent(t, v.ID, func(f []saves.SaveFile) bool { return slices.Equal(savePaths(f), []string{"World.sav"}) })
	for name, c := range map[string]struct {
		file, content string
		want          error
	}{
		"exists":    {"World.sav", completeSave, ErrConflict},
		"content":   {"x.sav", "not a savegame", ErrInvalidInput},
		"name":      {"../x.sav", completeSave, ErrInvalidInput},
		"extension": {"x.cfg", completeSave, ErrInvalidInput},
	} {
		if _, err := h.m.UploadSave(ctx, v.ID, c.file, strings.NewReader(c.content), false); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", name, err, c.want)
		}
	}
	if err := mapSavesErr(saves.ErrTooLarge); !errors.Is(err, ErrTooLarge) || !errors.Is(err, saves.ErrTooLarge) {
		t.Errorf("too large = %v", err)
	}

	f, info, err := h.m.OpenSave(v.ID, "World.sav")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	if err := errors.Join(err, f.Close()); err != nil || string(data) != completeSave || info.Name != "World.sav" {
		t.Errorf("open = %q, %+v, %v", data, info, err)
	}
	if _, _, err := h.m.OpenSave(v.ID, "nope.sav"); !errors.Is(err, ErrNotFound) {
		t.Errorf("open missing = %v", err)
	}
	if _, _, err := h.m.OpenSave(v.ID, "../secrets.cfg"); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("open traversal = %v", err)
	}

	if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{StartupSave: ptr("World.sav")}); err != nil {
		t.Fatal(err)
	}
	renamed, err := h.m.RenameSave(ctx, v.ID, "World.sav", "Better")
	if err != nil || renamed.Path != "Better.sav" {
		t.Fatalf("rename = %+v, %v", renamed, err)
	}
	if h.view(t, v.ID).StartupSave != "Better.sav" || h.stored(t, v.ID).StartupSave != "Better.sav" {
		t.Error("the startup save was not renamed along")
	}
	h.awaitConfigEvent(t, v.ID, func(s ServerView) bool { return s.StartupSave == "Better.sav" })
	h.awaitSavesEvent(t, v.ID, func(f []saves.SaveFile) bool { return slices.Equal(savePaths(f), []string{"Better.sav"}) })

	if _, err := h.m.UploadSave(ctx, v.ID, "other.sav", strings.NewReader(completeSave), false); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.RenameSave(ctx, v.ID, "other.sav", "Better.sav"); !errors.Is(err, ErrConflict) {
		t.Errorf("rename over = %v", err)
	}
	before := len(h.configEvents(v.ID))
	if err := h.m.DeleteSave(ctx, v.ID, "other.sav"); err != nil {
		t.Fatal(err)
	}
	if h.view(t, v.ID).StartupSave != "Better.sav" || len(h.configEvents(v.ID)) != before {
		t.Error("deleting another save touched the server")
	}
	if err := h.m.DeleteSave(ctx, v.ID, "Better.sav"); err != nil {
		t.Fatal(err)
	}
	if h.view(t, v.ID).StartupSave != "" || h.stored(t, v.ID).StartupSave != "" {
		t.Error("the startup save was not cleared")
	}
	h.awaitConfigEvent(t, v.ID, func(s ServerView) bool { return s.StartupSave == "" })
	h.awaitSavesEvent(t, v.ID, func(f []saves.SaveFile) bool { return len(f) == 0 })
	if err := h.m.DeleteSave(ctx, v.ID, "Better.sav"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete missing = %v", err)
	}

	const unknown = "srv_000000000000"
	for name, err := range map[string]error{
		"list":   errOf(h.m.ListSaves(unknown)),
		"upload": errOf(h.m.UploadSave(ctx, unknown, "a.sav", strings.NewReader(completeSave), false)),
		"rename": errOf(h.m.RenameSave(ctx, unknown, "a.sav", "b")),
		"delete": h.m.DeleteSave(ctx, unknown, "a.sav"),
		"load":   h.m.LoadSave(ctx, unknown, "a.sav"),
		"save":   errOf(h.m.SaveNow(ctx, unknown, "a")),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s of unknown server = %v", name, err)
		}
	}
}

// hookReader calls hook before the first read.
type hookReader struct {
	io.Reader
	once sync.Once
	hook func()
}

func (r *hookReader) Read(p []byte) (int, error) {
	r.once.Do(r.hook)
	return r.Reader.Read(p)
}

func TestUploadToDeletedServerLeavesNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{}, "")
	r := &hookReader{Reader: strings.NewReader(completeSave), hook: func() {
		// Windows cannot remove the directory while the upload holds it open.
		if err := h.m.Delete(ctx, v.ID, false); err != nil {
			t.Log(err)
		}
	}}
	if _, err := h.m.UploadSave(ctx, v.ID, "late.sav", r, false); !errors.Is(err, ErrNotFound) {
		t.Errorf("upload = %v", err)
	}
	if _, err := os.Stat(h.dir(v.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("directory left behind: %v", err)
	}
}

func TestSaveNow(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) {
		o.Timing.SaveTimeout = 400 * time.Millisecond
		o.Timing.SaveSettle = 40 * time.Millisecond
	})
	ctx := context.Background()
	v := h.create(t, CreateRequest{}, "")
	console := h.useConsole(t, v.ID)
	if _, err := h.m.SaveNow(ctx, v.ID, "x"); !errors.Is(err, ErrNotRunning) {
		t.Errorf("save while stopped = %v", err)
	}
	session := h.running(t, v.ID)
	for _, bad := range []string{"", " .sav", `a"b`, "../x", "a$b"} {
		if _, err := h.m.SaveNow(ctx, v.ID, bad); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("save %q = %v", bad, err)
		}
	}

	// A name that reads like an error message.
	file, err := h.m.SaveNow(ctx, v.ID, " cannot error.sav ")
	if err != nil || file.Path != "cannot error.sav" {
		t.Fatalf("save = %+v, %v", file, err)
	}
	if !slices.Contains(console.history(), `save "cannot error"`) || !h.hasLog(t, v.ID, SourceCommand, `save "cannot error"`) ||
		!h.hasLog(t, v.ID, SourceRcon, "Map successfully saved") {
		t.Errorf("commands = %q", console.history())
	}
	h.awaitSavesEvent(t, v.ID, func(f []saves.SaveFile) bool { return slices.Equal(savePaths(f), []string{"cannot error.sav"}) })

	// Overwriting, with the file finished in the background.
	h.writeSave(t, v.ID, "save/slow.sav", time.Hour)
	console.set(func(c *fakeConsole) { c.slowSaves = 150 * time.Millisecond })
	start := time.Now()
	file, err = h.m.SaveNow(ctx, v.ID, "slow")
	if err != nil || file.SizeBytes != int64(len(completeSave)) || time.Since(start) < 150*time.Millisecond {
		t.Fatalf("slow save = %+v after %s, %v", file, time.Since(start), err)
	}
	console.set(func(c *fakeConsole) { c.slowSaves = 0 })

	console.answer("save", "Saving map failed.")
	if _, err := h.m.SaveNow(ctx, v.ID, "failing"); err == nil || !strings.Contains(err.Error(), "Saving map failed") {
		t.Errorf("failing save = %v", err)
	}
	// OpenTTD claims success without writing while another save is under way.
	h.writeSave(t, v.ID, "save/stale.sav", time.Hour)
	console.answer("save", "Map successfully saved to 'stale.sav'.")
	if _, err := h.m.SaveNow(ctx, v.ID, "stale"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ignored save = %v", err)
	}
	cancelled, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := h.m.SaveNow(cancelled, v.ID, "stale"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("cancelled save = %v", err)
	}
	console.answer("save", "")

	// Saves announced on the console, and by a command of the user.
	announced := len(h.rec.of(events.TypeServerSavesChanged, v.ID))
	h.writeSave(t, v.ID, "save/console.sav", 0)
	session.send(admin.ConsoleEvent{Origin: "console", Message: "‎Map successfully saved to 'console.sav'."})
	h.awaitSavesEvent(t, v.ID, func(f []saves.SaveFile) bool { return slices.Contains(savePaths(f), "console.sav") })
	if _, err := h.m.RunCommand(ctx, v.ID, `save "typed"`); err != nil {
		t.Fatal(err)
	}
	h.awaitSavesEvent(t, v.ID, func(f []saves.SaveFile) bool { return slices.Contains(savePaths(f), "typed.sav") })
	if got := len(h.rec.of(events.TypeServerSavesChanged, v.ID)); got != announced+2 {
		t.Errorf("saves events = %d, want %d", got, announced+2)
	}

	// JGRPP announces a save before its file exists.
	session.send(admin.ConsoleEvent{Origin: "console", Message: "Map successfully saved to 'late.sav'."})
	time.Sleep(2 * saveCheckInterval)
	h.writeSave(t, v.ID, "save/late.sav", 0)
	h.awaitSavesEvent(t, v.ID, func(f []saves.SaveFile) bool { return slices.Contains(savePaths(f), "late.sav") })
}

func TestLoadSave(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{}, "")
	console := h.useConsole(t, v.ID)
	manual := h.writeSave(t, v.ID, "save/my game.sav", 0)
	auto := h.writeSave(t, v.ID, "save/autosave/autosave3.sav", 0)
	scenario := h.writeSave(t, v.ID, "scenario/europe.scn", 0)
	home := filepath.Dir(manual)

	if err := h.m.LoadSave(ctx, v.ID, "my game.sav"); !errors.Is(err, ErrNotRunning) {
		t.Errorf("load while stopped = %v", err)
	}
	h.running(t, v.ID)
	if err := h.m.LoadSave(ctx, v.ID, "nope.sav"); !errors.Is(err, ErrNotFound) {
		t.Errorf("load missing = %v", err)
	}

	// load returns the commands it took.
	load := func(path, want string) []string {
		t.Helper()
		before := len(console.history())
		if err := h.m.LoadSave(ctx, v.ID, path); err != nil {
			t.Fatalf("load %s: %v", path, err)
		}
		cwd, loaded := console.state()
		if len(loaded) == 0 || !sameDirectory(loaded[len(loaded)-1], want) || !sameDirectory(cwd, home) {
			t.Fatalf("load %s: loaded %v, console in %s", path, loaded, cwd)
		}
		h.awaitLog(t, v.ID, SourceSystem, "Loading savegame: "+path)
		return console.history()[before:]
	}
	if got := load("my game.sav", manual); !slices.Equal(got, []string{"pwd", `load "my game.sav"`, "pwd"}) {
		t.Errorf("manual: %q", got)
	}
	want := []string{"pwd", `cd "autosave"`, "pwd", `load "autosave3.sav"`, "pwd", "cd ..", "pwd"}
	if got := load("autosave/autosave3.sav", auto); !slices.Equal(got, want) {
		t.Errorf("autosave: %q", got)
	}
	// A user moved the console elsewhere.
	console.set(func(c *fakeConsole) { c.cwd = filepath.Join(c.root, "logs") })
	want = []string{"pwd", "cd ..", `cd "save"`, `cd "autosave"`, "pwd", `load "autosave3.sav"`, "pwd", "cd ..", "pwd"}
	if got := load("autosave/autosave3.sav", auto); !slices.Equal(got, want) {
		t.Errorf("drifted: %q", got)
	}
	got := load("scenario/europe.scn", scenario)
	if !slices.Equal(got, []string{"list_scenarios", "load_scenario " + consoleQuote(scenario)}) {
		t.Errorf("scenario: %q", got)
	}
	// By name if the full path is not recognised.
	console.answer("load_scenario "+consoleQuote(scenario), "'x' cannot be found.")
	if got := load("scenario/europe.scn", scenario); got[len(got)-1] != `load_scenario "europe.scn"` {
		t.Errorf("scenario fallback: %q", got)
	}

	console.answer(`load "my game.sav"`, "'my game.sav' cannot be found.")
	err := h.m.LoadSave(ctx, v.ID, "my game.sav")
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "cannot be found") {
		t.Errorf("refused load = %v", err)
	}
	console.answer(`load "my game.sav"`, "")

	// OpenTTD drops the connection while loading: the same process takes us back.
	console.set(func(c *fakeConsole) { c.hangUp = true })
	load("autosave/autosave3.sav", auto)
	h.net.session(t, 2)
	h.await(t, v.ID, "reconnected", func(r RuntimeState) bool { return r.State == StateRunning && r.AdminConnected })
}

func TestStartupSave(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.net.refuse = -1 // the arguments are only recorded without admin console
	ctx := context.Background()
	v := h.create(t, CreateRequest{}, "")
	cfg := filepath.Join(h.dir(v.ID), "openttd.cfg")
	update := func(startup string, latest bool) {
		t.Helper()
		if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{StartupSave: &startup, LoadLatestAutosave: &latest}); err != nil {
			t.Fatal(err)
		}
	}
	// launch starts the server and returns the arguments of the process.
	launch := func() string {
		t.Helper()
		seen := len(h.logs(t, v.ID))
		h.start(t, v.ID)
		var args string
		eventually(t, "arguments", func() bool {
			for _, e := range h.logs(t, v.ID)[seen:] {
				if e.Source == process.StreamStdout && strings.HasPrefix(e.Line, "args: ") {
					args = e.Line
					return true
				}
			}
			return false
		})
		h.stop(t, v.ID)
		return args
	}
	plain := "args: -D -c " + cfg + " -x"
	startup := h.writeSave(t, v.ID, "save/start.sav", 3*time.Hour)

	update("start.sav", false)
	if got := launch(); got != plain+" -g "+startup {
		t.Errorf("startup save: %q", got)
	}
	h.awaitLog(t, v.ID, SourceSystem, "Loading startup save: start.sav")

	// No autosave yet: the startup save, or a new map.
	update("start.sav", true)
	if got := launch(); got != plain+" -g "+startup {
		t.Errorf("fallback: %q", got)
	}
	update("", true)
	if got := launch(); got != plain {
		t.Errorf("new map: %q", got)
	}
	h.awaitLog(t, v.ID, SourceSystem, "No autosave found yet; generating a new map")

	h.writeSave(t, v.ID, "save/autosave/autosave0.sav", 2*time.Hour)
	newest := h.writeSave(t, v.ID, "save/autosave/autosave1.sav", time.Hour)
	update("start.sav", true)
	if got := launch(); got != plain+" -g "+newest {
		t.Errorf("latest autosave: %q", got)
	}
	h.awaitLog(t, v.ID, SourceSystem, "Loading latest autosave: autosave/autosave1.sav")

	// A vanished startup save must not turn into a new world.
	update("start.sav", false)
	if err := os.Remove(startup); err != nil {
		t.Fatal(err)
	}
	err := h.m.Start(ctx, v.ID)
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), `startup save "start.sav" not found`) {
		t.Fatalf("start = %v", err)
	}
	if r := h.view(t, v.ID).Runtime; r.State != StateCrashed || !strings.Contains(r.LastError, "start.sav") || r.PID != 0 {
		t.Errorf("runtime = %+v", r)
	}
}

func TestConcurrentConfigurationAndLifecycle(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{}, "")
	h.useConsole(t, v.ID)
	allowed := func(err error) {
		if err == nil {
			return
		}
		for _, ok := range []error{ErrConflict, ErrNotRunning, ErrAdminUnavailable, ErrNotFound} {
			if errors.Is(err, ok) {
				return
			}
		}
		t.Error(err)
	}
	var wg sync.WaitGroup
	for n := range 3 {
		wg.Go(func() {
			name := string(rune('a' + n))
			allowed(h.m.Start(ctx, v.ID))
			allowed(errOf(h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{Name: &name})))
			allowed(errOf(h.m.PatchSettings(ctx, v.ID, map[string]any{"network.max_clients": 10 + n})))
			allowed(errOf(h.m.UploadSave(ctx, v.ID, name+".sav", strings.NewReader(completeSave), true)))
			allowed(errOf(h.m.SaveNow(ctx, v.ID, "now")))
			allowed(h.m.LoadSave(ctx, v.ID, name+".sav"))
			allowed(errOf(h.m.GetSettings(v.ID)))
			allowed(h.m.Restart(ctx, v.ID))
			allowed(errOf(h.m.RenameSave(ctx, v.ID, name+".sav", name+"2")))
			allowed(h.m.DeleteSave(ctx, v.ID, name+"2.sav"))
			allowed(h.m.Stop(ctx, v.ID))
		})
	}
	wg.Wait()
	if err := h.m.Delete(ctx, v.ID, true); err != nil {
		t.Fatal(err)
	}
}

func TestCreateDefaultsAndTownName(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()

	readTownName := func(id string) string {
		t.Helper()
		f, err := ini.LoadFile(filepath.Join(h.dir(id), ini.MainConfigName))
		if err != nil {
			t.Fatal(err)
		}
		v, _ := f.Get("game_creation", "town_name")
		return ini.Unquote(v)
	}

	def := h.create(t, CreateRequest{Name: "Defaults"}, "")
	if !def.LoadLatestAutosave {
		t.Errorf("default LoadLatestAutosave = false, want true")
	}
	if def.Config.TownName != "english" {
		t.Errorf("default TownName = %q, want %q", def.Config.TownName, "english")
	}
	if got := readTownName(def.ID); got != "english" {
		t.Errorf("openttd.cfg town_name = %q, want %q", got, "english")
	}

	custom := h.create(t, CreateRequest{
		Name:               "French",
		TownName:           "french",
		TerrainType:        ptr(0),
		Variety:            ptr(1),
		Smoothness:         ptr(0),
		AmountOfRivers:     ptr(1),
		NumberTowns:        ptr(3),
		IndustryDensity:    ptr(5),
		SeaLevel:           ptr(0),
		WaterBorders:       ptr(16),
		LoadLatestAutosave: ptr(false),
	}, "")
	if custom.LoadLatestAutosave {
		t.Errorf("explicit LoadLatestAutosave = true, want false")
	}
	if custom.Config.TownName != "french" {
		t.Errorf("custom TownName = %q, want %q", custom.Config.TownName, "french")
	}
	if got := readTownName(custom.ID); got != "french" {
		t.Errorf("openttd.cfg town_name = %q, want %q", got, "french")
	}
	mainCfg, err := ini.LoadFile(filepath.Join(h.dir(custom.ID), ini.MainConfigName))
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct{ section, key, want string }{
		{"difficulty", "terrain_type", "0"},
		{"difficulty", "number_towns", "3"},
		{"difficulty", "industry_density", "5"},
		{"difficulty", "quantity_sea_lakes", "0"},
		{"game_creation", "variety", "1"},
		{"game_creation", "tgen_smoothness", "0"},
		{"game_creation", "amount_of_rivers", "1"},
		{"construction", "freeform_edges", "true"},
		{"game_creation", "water_borders", "16"},
	} {
		if got, _ := mainCfg.Get(check.section, check.key); ini.Unquote(got) != check.want {
			t.Errorf("%s.%s = %q, want %q", check.section, check.key, got, check.want)
		}
	}

	if _, err := h.m.Create(ctx, CreateRequest{Name: "BadTown", TownName: "atlantis"}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("invalid town name err = %v, want ErrInvalidInput", err)
	}
}

func TestSaveBeforeQuit(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{Name: "AutoSaveOnStop"}, "")
	console := h.useConsole(t, v.ID)

	// Stopping a running server saves into save/autosave/exit.sav before quit,
	// wherever a user has moved the console.
	h.running(t, v.ID)
	console.set(func(c *fakeConsole) { c.cwd = c.root })
	h.stop(t, v.ID)
	files, err := h.m.ListSaves(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(savePaths(files), "autosave/exit.sav") {
		t.Fatalf("saves after Stop = %v, want autosave/exit.sav", savePaths(files))
	}
	h.awaitLog(t, v.ID, SourceSystem, "Saved game to autosave/exit.sav before stopping")

	// A save that OpenTTD does not confirm is not waited for.
	console.answer("save", "Saving map...")
	h.running(t, v.ID)
	start := time.Now()
	h.stop(t, v.ID)
	if elapsed := time.Since(start); elapsed >= h.m.timing.SaveOnStopTimeout/2 {
		t.Errorf("stopping without a save took %s", elapsed)
	}
	h.awaitLog(t, v.ID, SourceSystem, "OpenTTD did not confirm it")
	console.answer("save", "")

	// Shutdown (container stop) also saves into save/autosave/exit.sav before quit.
	if err := h.m.DeleteSave(ctx, v.ID, "autosave/exit.sav"); err != nil {
		t.Fatal(err)
	}
	h.running(t, v.ID)
	if err := h.m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(h.dir(v.ID), "save", "autosave", "exit.sav")); err != nil {
		t.Fatalf("autosave/exit.sav missing after Shutdown: %v", err)
	}
}
