//go:build integration

package server

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"openttd-server-manager/internal/openttd/settings"
	"openttd-server-manager/internal/saves"
)

// lockedBuffer collects the log output of the manager.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func adminPassword(t *testing.T, dir string) string {
	t.Helper()
	password, err := readAdminPassword(dir)
	if err != nil {
		t.Fatal(err)
	}
	return password
}

// liveChanges changes every live setting of a release to another value.
func liveChanges(version string) map[string]any {
	patch := map[string]any{}
	for _, d := range settings.CatalogFor(settings.BuildOf(version)) {
		if d.ApplyMode != settings.ApplyLive {
			continue
		}
		switch d.Type {
		case settings.TypeBool:
			patch[d.ID] = !d.Default.(bool)
		case settings.TypeInt:
			if v := d.Default.(int); v < *d.Max {
				patch[d.ID] = v + 1
			} else {
				patch[d.ID] = v - 1
			}
		case settings.TypeEnum:
			for _, o := range d.Options {
				if o.Value != d.Default && o.Value != "public" {
					patch[d.ID] = o.Value
					break
				}
			}
		}
	}
	patch["network.server_game_type"] = "invite-only"
	patch["network.restart_game_year"] = 3000
	patch["network.server_name"] = `IT "cannot" error \ not found`
	patch["network.server_password"] = `Zq9 "join" pw`
	patch["network.rcon_password"] = "Xv7-rcon;#pw"
	return patch
}

func TestIntegrationSettingsAndSaves(t *testing.T) {
	binary, native := itBinary(t)
	if !native {
		return
	}
	managerLog := &lockedBuffer{}
	h := newHarness(t, func(o *Options) {
		o.Config.OpenTTDBin = binary
		o.DefaultVersion = itVersion(t, binary)
		o.AdminDialer = nil
		o.Timing = Timing{}
		o.LogCapacity = 5000 // every live setting leaves several lines
		o.Logger = slog.New(slog.NewTextHandler(managerLog, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	ctx := context.Background()
	connected := func(r RuntimeState) bool { return r.State == StateRunning && r.AdminConnected }
	sized := func(w, height uint32) func(RuntimeState) bool {
		return func(r RuntimeState) bool { return connected(r) && r.MapWidth == w && r.MapHeight == height }
	}
	command := func(id, text string) string {
		t.Helper()
		lines, err := h.m.RunCommand(ctx, id, text)
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		var out []string
		for _, l := range lines {
			out = append(out, l.Output)
		}
		return strings.Join(out, "\n")
	}

	// A donor world of another size, large enough that saving takes a while.
	donor := h.create(t, CreateRequest{Name: "Donor", MapX: 10, MapY: 9}, "")
	dumpLogsOnFailure(t, h, donor.ID)
	h.start(t, donor.ID)
	h.await(t, donor.ID, "donor", sized(1024, 512))
	start := time.Now()
	big, err := h.m.SaveNow(ctx, donor.ID, "big world")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	t.Logf("saved %+v in %s", big, time.Since(start))
	read := func(id, path string) []byte {
		t.Helper()
		f, _, err := h.m.OpenSave(id, path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		data, err := io.ReadAll(f)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	world := read(donor.ID, big.Path)
	time.Sleep(time.Second)
	if later := read(donor.ID, big.Path); !bytes.Equal(world, later) {
		t.Fatalf("SaveNow returned before the savegame was written: %d bytes, then %d", len(world), len(later))
	}
	if !bytes.HasPrefix(world, []byte("OTTX")) || !bytes.HasSuffix(world, []byte(xzFooter)) {
		t.Errorf("unexpected savegame format: %q ... %q", world[:8], world[len(world)-4:])
	}
	h.stop(t, donor.ID)

	v := h.create(t, CreateRequest{Name: "Saves", MapX: 6, MapY: 6}, "")
	dumpLogsOnFailure(t, h, v.ID)
	h.start(t, v.ID)
	h.await(t, v.ID, "running", sized(64, 64))

	// Every live setting is accepted by the running server.
	patch := liveChanges(h.opts.DefaultVersion)
	result, err := h.m.PatchSettings(ctx, v.ID, patch)
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	t.Logf("applied %d live settings, errors %v, pending %v", len(result.AppliedLive), result.LiveErrors, result.PendingRestart)
	if len(result.AppliedLive) != len(patch) || len(result.LiveErrors) != 0 || len(result.PendingRestart) != 0 {
		t.Errorf("result = %+v %+v", result.AppliedLive, result.LiveErrors)
	}
	for id, want := range map[string]string{"network.max_clients": "'26'", "network.server_name": `'IT "cannot" error \ not found'`} {
		if got := command(v.ID, "setting "+id); !strings.Contains(got, want) {
			t.Errorf("%s: %s, want %s", id, got, want)
		}
	}
	// The caller sees the password, the history does not.
	if got := command(v.ID, "setting network.server_password"); !strings.Contains(got, `Zq9 "join" pw`) {
		t.Errorf("password was not applied: %q", got)
	}
	// OpenTTD refusals are recognised.
	i, err := h.m.lookup(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, client := i.activeRun()
	for _, refused := range []string{"setting network.max_clients abc", "setting game_creation.landscape arctic", "setting network.nope 1", "cd nowhere", "load nothing.sav", "load_scenario nothing.scn"} {
		lines, err := client.Rcon(ctx, refused)
		if _, ok := refusalLine(lines); err != nil || !ok {
			t.Errorf("%s: not recognised as refused: %+v, %v", refused, lines, err)
		}
	}
	h.awaitLog(t, v.ID, SourceConsole, "setting network.rcon_password [redacted]")
	// JGRPP takes the autosave interval live, vanilla only at the next start.
	live, pending := []string{"network.server_password"}, []string{"gui.autosave_interval"}
	if d, ok := settings.LookupFor(settings.BuildOf(h.opts.DefaultVersion), "gui.autosave_interval"); !ok {
		t.Fatal("no gui.autosave_interval")
	} else if d.ApplyMode == settings.ApplyLive {
		live, pending = append(live, pending...), []string{}
	}
	result, err = h.m.PatchSettings(ctx, v.ID, map[string]any{"gui.autosave_interval": 60, "network.server_password": ""})
	if err != nil || !slices.Equal(result.AppliedLive, live) || !slices.Equal(result.PendingRestart, pending) {
		t.Errorf("result = %+v, %v", result, err)
	}
	renamed, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{Name: ptr("Saves renamed")})
	if err != nil || !slices.Equal(renamed.Runtime.PendingRestart, pending) {
		t.Errorf("rename = %+v, %v", renamed.Runtime, err)
	}
	if got := command(v.ID, "setting network.server_name"); !strings.Contains(got, "'Saves renamed'") {
		t.Errorf("server name: %s", got)
	}

	// Savegames of all kinds, written after the console cached its file list.
	command(v.ID, "ls")
	command(v.ID, "list_scenarios")
	own, err := h.m.SaveNow(ctx, v.ID, "own world")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if again, err := h.m.SaveNow(ctx, v.ID, "own world"); err != nil || !again.ModifiedAt.After(own.ModifiedAt) {
		t.Errorf("overwrite = %+v, %v", again, err)
	}
	if list, err := h.m.ListSaves(v.ID); err != nil || !slices.ContainsFunc(list, func(f saves.SaveFile) bool { return f.Path == "own world.sav" }) {
		t.Fatalf("list = %+v, %v", list, err)
	}
	command(v.ID, `save "typed save"`)
	h.awaitSavesEvent(t, v.ID, func(f []saves.SaveFile) bool { return slices.Contains(savePaths(f), "typed save.sav") })
	for _, name := range []string{"Donor's 100% $1.sav", "Euro Scene.scn"} {
		if _, err := h.m.UploadSave(ctx, v.ID, name, bytes.NewReader(world), false); err != nil {
			t.Fatal(err)
		}
	}
	autosave := h.writeSave(t, v.ID, "save/autosave/autosave0.sav", time.Hour)
	if err := os.WriteFile(autosave, world, 0o640); err != nil {
		t.Fatal(err)
	}

	home := i.dir + "/save/"
	load := func(path string, w, height uint32) {
		t.Helper()
		before := h.view(t, v.ID).Runtime.PID
		start := time.Now()
		if err := h.m.LoadSave(ctx, v.ID, path); err != nil {
			t.Fatalf("load %s: %v", path, err)
		}
		r := h.await(t, v.ID, "map of "+path, sized(w, height))
		t.Logf("loaded %s in %s: %dx%d %s", path, time.Since(start), r.MapWidth, r.MapHeight, r.GameDate)
		if r.PID != before {
			t.Errorf("load %s restarted the process", path)
		}
		if got := command(v.ID, "pwd"); got != home {
			t.Errorf("console directory after %s: %q, want %q", path, got, home)
		}
	}
	load("Donor's 100% $1.sav", 1024, 512)
	load("own world.sav", 64, 64)
	load("autosave/autosave0.sav", 1024, 512)
	load("typed save.sav", 64, 64)
	load("scenario/Euro Scene.scn", 1024, 512)
	command(v.ID, "cd ..") // a user wandering off
	load("own world.sav", 64, 64)
	command(v.ID, "cd ..")
	command(v.ID, "cd ..")
	load("autosave/autosave0.sav", 1024, 512)
	lost := 0
	for _, e := range h.logs(t, v.ID) {
		if e.Source == SourceSystem && strings.Contains(e.Line, "Admin connection lost") {
			lost++
		}
	}
	t.Logf("admin connections lost over the loads: %d", lost)

	// -g on start: explicit save, scenario, latest autosave.
	restart := func(req UpdateServerRequest, note string, w, height uint32) {
		t.Helper()
		if _, err := h.m.UpdateServer(ctx, v.ID, req); err != nil {
			t.Fatal(err)
		}
		if err := h.m.Restart(ctx, v.ID); err != nil {
			t.Fatalf("restart: %v", err)
		}
		r := h.await(t, v.ID, note, sized(w, height))
		h.awaitLog(t, v.ID, SourceSystem, note)
		if len(r.PendingRestart) != 0 {
			t.Errorf("pending after restart: %v", r.PendingRestart)
		}
	}
	restart(UpdateServerRequest{StartupSave: ptr("Donor's 100% $1.sav"), LoadLatestAutosave: ptr(false)}, "Loading startup save: Donor's", 1024, 512)
	restart(UpdateServerRequest{StartupSave: ptr("own world.sav")}, "Loading startup save: own world.sav", 64, 64)
	restart(UpdateServerRequest{StartupSave: ptr("scenario/Euro Scene.scn")}, "Loading startup save: scenario/", 1024, 512)
	// The game saved by the stop is the latest autosave, not the startup save.
	restart(UpdateServerRequest{StartupSave: ptr("own world.sav"), LoadLatestAutosave: ptr(true)}, "Loading latest autosave: "+exitSavePath, 1024, 512)

	// A damaged file passes the upload check; OpenTTD only notices when loading.
	if _, err := h.m.UploadSave(ctx, v.ID, "damaged.sav", strings.NewReader("OTTXgarbage garbage garbage"), false); err != nil {
		t.Fatal(err)
	}
	if err := h.m.LoadSave(ctx, v.ID, "damaged.sav"); err != nil {
		t.Logf("loading a damaged save: %v", err)
	}
	h.awaitLog(t, v.ID, SourceConsole, "Loading game failed")
	h.await(t, v.ID, "a new map instead", sized(64, 64))
	h.stop(t, v.ID)
	if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{StartupSave: ptr("damaged.sav"), LoadLatestAutosave: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	h.start(t, v.ID)
	r := h.awaitState(t, v.ID, StateCrashed)
	t.Logf("starting with a damaged save: %s", r.LastError)

	// No password anywhere: history, events, manager log.
	for _, secret := range []string{"Zq9", "Xv7-rcon", adminPassword(t, i.dir)} {
		h.assertNoSecret(t, v.ID, secret)
		if strings.Contains(managerLog.String(), secret) {
			t.Errorf("the manager log contains %q", secret)
		}
	}
	echoed := 0
	for _, e := range h.logs(t, v.ID) {
		if strings.Contains(e.Line, "Rcon command from") && strings.Contains(e.Line, "_password [redacted]") {
			if echoed == 0 {
				t.Logf("redacted echo of OpenTTD: %s %s", e.Source, e.Line)
			}
			echoed++
		}
	}
	if echoed == 0 {
		t.Error("OpenTTD echoed no password command, the redaction is untested")
	}
}
