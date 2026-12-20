package server

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/openttd/ini"
	"openttd-server-manager/internal/openttd/settings"
)

func ptr[T any](v T) *T { return &v }

func (h *harness) dir(id string) string { return filepath.Join(h.m.serversDir, id) }

func (h *harness) stored(t *testing.T, id string) record {
	t.Helper()
	records, err := h.m.store.list(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(records, func(r record) bool { return r.ID == id })
	if at < 0 {
		t.Fatalf("server %s is not stored", id)
	}
	return records[at]
}

func (h *harness) iniValue(t *testing.T, id, file, key string) string {
	t.Helper()
	f, err := ini.LoadFile(filepath.Join(h.dir(id), file))
	if err != nil {
		t.Fatal(err)
	}
	v, _ := f.Get("network", key)
	return ini.Unquote(v)
}

// running starts a server and returns its admin session.
func (h *harness) running(t *testing.T, id string) *fakeAdmin {
	t.Helper()
	h.net.mu.Lock()
	before := len(h.net.sessions)
	h.net.mu.Unlock()
	h.start(t, id)
	session := h.net.session(t, before+1)
	h.await(t, id, "running", func(r RuntimeState) bool { return r.State == StateRunning && r.AdminConnected })
	return session
}

func (h *harness) configEvents(id string) []ServerView {
	var views []ServerView
	for _, e := range h.rec.of(events.TypeServerConfigChanged, id) {
		views = append(views, e.Data.(ServerView))
	}
	return views
}

func (h *harness) awaitConfigEvent(t *testing.T, id string, cond func(ServerView) bool) {
	t.Helper()
	eventually(t, "config_changed event", func() bool { return slices.ContainsFunc(h.configEvents(id), cond) })
}

// assertNoSecret checks the history and every published event.
func (h *harness) assertNoSecret(t *testing.T, id, secret string) {
	t.Helper()
	for _, e := range h.logs(t, id) {
		if strings.Contains(e.Line, secret) {
			t.Errorf("the history contains %q: %+v", secret, e)
		}
	}
	h.rec.mu.Lock()
	defer h.rec.mu.Unlock()
	for _, e := range h.rec.events {
		data, err := json.Marshal(e.Data)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), secret) {
			t.Errorf("a %s event contains %q: %s", e.Type, secret, data)
		}
	}
}

func TestUpdateServer(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{Name: "Before", ServerPassword: "keep-me"}, "")
	if v.StartupSave != "" || !v.LoadLatestAutosave || v.Runtime.PendingRestart == nil {
		t.Errorf("new view = %+v", v)
	}

	got, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{
		Name: ptr("  After "), Description: ptr(" words "), AutoRestart: ptr(true), AutoStart: ptr(true),
		LoadLatestAutosave: ptr(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "After" || got.Description != "words" || !got.AutoRestart || !got.AutoStart || !got.LoadLatestAutosave ||
		!got.UpdatedAt.After(v.UpdatedAt) || !got.Config.HasServerPassword {
		t.Errorf("view = %+v", got)
	}
	r := h.stored(t, v.ID)
	if r.Name != "After" || r.Description != "words" || !r.AutoRestart || !r.AutoStart || !r.LoadLatestAutosave || !r.UpdatedAt.Equal(got.UpdatedAt) {
		t.Errorf("stored = %+v", r)
	}
	if name := h.iniValue(t, v.ID, "private.cfg", "server_name"); name != "After" {
		t.Errorf("private.cfg name = %q", name)
	}
	if h.iniValue(t, v.ID, "secrets.cfg", "server_password") != "keep-me" {
		t.Error("password lost")
	}
	h.awaitConfigEvent(t, v.ID, func(s ServerView) bool { return s.Name == "After" })

	for name, req := range map[string]UpdateServerRequest{
		"empty name":   {Name: ptr("  ")},
		"long name":    {Name: ptr(strings.Repeat("x", 80))},
		"newline":      {Name: ptr("a\nb")},
		"description":  {Description: ptr(strings.Repeat("x", 1001))},
		"missing save": {StartupSave: ptr("nope.sav")},
		"bad save":     {StartupSave: ptr("../secrets.cfg")},
		"partly bad":   {Description: ptr("changed"), StartupSave: ptr("nope.sav")},
	} {
		if _, err := h.m.UpdateServer(ctx, v.ID, req); !errors.Is(err, ErrInvalidInput) || errors.Is(err, ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", name, err)
		}
	}
	if h.view(t, v.ID).Description != "words" {
		t.Error("a rejected request changed the server")
	}
	if _, err := h.m.UpdateServer(ctx, "srv_000000000000", UpdateServerRequest{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown server = %v", err)
	}

	if _, err := h.m.UploadSave(ctx, v.ID, "world.sav", strings.NewReader(completeSave), false); err != nil {
		t.Fatal(err)
	}
	if got, err = h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{StartupSave: ptr("world.sav")}); err != nil || got.StartupSave != "world.sav" {
		t.Fatalf("startup save = %+v, %v", got, err)
	}
	if h.stored(t, v.ID).StartupSave != "world.sav" {
		t.Error("startup save not stored")
	}

	// Everything survives a restart of the manager.
	if err := h.m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{}); !errors.Is(err, ErrConflict) {
		t.Errorf("update after shutdown = %v", err)
	}
	h.m = h.newManager(t)
	h.net.manager = h.m
	if err := h.m.LoadExisting(ctx); err != nil {
		t.Fatal(err)
	}
	if loaded := h.view(t, v.ID); loaded.StartupSave != "world.sav" || !loaded.LoadLatestAutosave || loaded.Name != "After" {
		t.Errorf("loaded = %+v", loaded)
	}
	if got, err = h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{StartupSave: ptr(""), LoadLatestAutosave: ptr(false)}); err != nil ||
		got.StartupSave != "" || got.LoadLatestAutosave {
		t.Fatalf("cleared = %+v, %v", got, err)
	}
}

func TestUpdateServerNameWhileRunning(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{Name: "Old"}, "")
	console := h.useConsole(t, v.ID)
	h.running(t, v.ID)

	got, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{Name: ptr(`Say "hi"`)})
	if err != nil {
		t.Fatal(err)
	}
	if want := `setting network.server_name "Say \"hi\""`; !slices.Contains(console.history(), want) {
		t.Errorf("commands = %q", console.history())
	}
	if len(got.Runtime.PendingRestart) != 0 {
		t.Errorf("pending = %v", got.Runtime.PendingRestart)
	}

	console.answer("setting", "This command/variable is not available during network games.")
	if got, err = h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{Name: ptr("Refused")}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Runtime.PendingRestart, []string{settingServerName}) || got.Name != "Refused" {
		t.Errorf("view = %+v", got)
	}
	console.answer("setting", "")
	if got, err = h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{Name: ptr("Accepted")}); err != nil || len(got.Runtime.PendingRestart) != 0 {
		t.Errorf("view = %+v, %v", got, err)
	}
}

func TestPatchSettingsStopped(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{Name: "S", RconPassword: "initial-rcon"}, "")

	s, err := h.m.GetSettings(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Catalog) == 0 || len(s.Categories) == 0 || s.Values[settingServerName] != "S" || s.PendingRestart == nil ||
		!s.SecretsSet["network.rcon_password"] || s.SecretsSet["network.server_password"] {
		t.Errorf("settings = %+v", s)
	}
	encoded, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "initial-rcon") || !strings.Contains(string(encoded), `"pendingRestart":[]`) {
		t.Errorf("encoded settings: %s", encoded)
	}

	result, err := h.m.PatchSettings(ctx, v.ID, map[string]any{
		settingServerName: "Renamed", "network.max_clients": float64(40), "network.server_password": "offline-pw",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.AppliedLive == nil || len(result.AppliedLive) != 0 || result.PendingRestart == nil || len(result.PendingRestart) != 0 ||
		result.Server.Name != "Renamed" || result.Server.Config.MaxClients != 40 || !result.Server.Config.HasServerPassword ||
		result.Settings.Values["network.max_clients"] != 40 || !result.Settings.SecretsSet["network.server_password"] {
		t.Errorf("result = %+v", result)
	}
	if h.stored(t, v.ID).Name != "Renamed" || h.iniValue(t, v.ID, "private.cfg", "server_name") != "Renamed" ||
		h.iniValue(t, v.ID, "secrets.cfg", "server_password") != "offline-pw" {
		t.Error("changes not saved")
	}
	h.awaitConfigEvent(t, v.ID, func(s ServerView) bool { return s.Name == "Renamed" })

	before := len(h.configEvents(v.ID))
	unchanged, err := h.m.PatchSettings(ctx, v.ID, map[string]any{"network.max_clients": 40})
	if err != nil || unchanged.AppliedLive == nil || unchanged.PendingRestart == nil || unchanged.Server.ID != v.ID {
		t.Errorf("no-op = %+v, %v", unchanged, err)
	}
	for name, patch := range map[string]map[string]any{
		"unknown": {"network.server_port": 1},
		"range":   {"network.max_clients": 1000},
		"partly":  {"network.max_companies": 3, "network.max_clients": "x"},
	} {
		if _, err := h.m.PatchSettings(ctx, v.ID, patch); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if got := h.view(t, v.ID).Config.MaxCompanies; got != 15 || len(h.configEvents(v.ID)) != before {
		t.Errorf("rejected patch had effects: %d", got)
	}
	if _, err := h.m.GetSettings("srv_000000000000"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown server = %v", err)
	}
	h.assertNoSecret(t, v.ID, "offline-pw")
}

func TestPatchSettingsLive(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{}, "")
	console := h.useConsole(t, v.ID)
	session := h.running(t, v.ID)

	const secret = "s3cret pw"
	result, err := h.m.PatchSettings(ctx, v.ID, map[string]any{
		"network.server_password": secret, "network.max_clients": 12,
		"gui.autosave_interval": 30, "game_creation.landscape": "tropic",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantApplied := []string{"network.server_password", "network.max_clients"}
	wantPending := []string{"game_creation.landscape", "gui.autosave_interval"}
	if !slices.Equal(result.AppliedLive, wantApplied) || !slices.Equal(result.PendingRestart, wantPending) || result.LiveErrors != nil ||
		!slices.Equal(result.Server.Runtime.PendingRestart, wantPending) || !slices.Equal(result.Settings.PendingRestart, wantPending) {
		t.Errorf("result = %+v", result)
	}
	wantCommands := []string{`setting network.server_password "s3cret pw"`, "setting network.max_clients 12"}
	if !slices.Equal(console.history(), wantCommands) {
		t.Errorf("commands = %q", console.history())
	}
	h.awaitLog(t, v.ID, SourceSystem, "Applied live setting: network.server_password = [redacted]")

	// OpenTTD echoes rcon commands in its debug output on the admin console.
	session.send(admin.ConsoleEvent{Origin: "net", Message: "[2000-01-01 00:00:00] dbg: [net:3] [admin] Rcon command from 'm' (1): " + wantCommands[0]})
	h.awaitLog(t, v.ID, SourceConsole, "setting network.server_password [redacted]")
	// A command typed by the user is recorded without the password, too.
	if _, err := h.m.RunCommand(ctx, v.ID, "setting rcon_password "+secret); err != nil {
		t.Fatal(err)
	}
	h.assertNoSecret(t, v.ID, "s3cret")

	// Refusals leave the setting pending, without repeating passwords.
	console.answer("setting network.max_companies", "'3' is not a valid value for this setting.")
	console.answer("setting network.rcon_password", "error: other-secret")
	result, err = h.m.PatchSettings(ctx, v.ID, map[string]any{"network.max_companies": 3, "network.rcon_password": "other-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.AppliedLive) != 0 || len(result.LiveErrors) != 2 || !strings.Contains(result.LiveErrors["network.max_companies"], "not a valid") ||
		!slices.Contains(result.PendingRestart, "network.max_companies") || !slices.Contains(result.PendingRestart, "network.rcon_password") {
		t.Errorf("result = %+v", result)
	}
	if strings.Contains(result.LiveErrors["network.rcon_password"], "other-secret") {
		t.Errorf("live error leaks: %q", result.LiveErrors["network.rcon_password"])
	}
	h.assertNoSecret(t, v.ID, "other-secret")

	// Succeeding later takes it off the list.
	console.answer("setting network.max_companies", "")
	result, err = h.m.PatchSettings(ctx, v.ID, map[string]any{"network.max_companies": 4})
	if err != nil || !slices.Equal(result.AppliedLive, []string{"network.max_companies"}) ||
		slices.Contains(result.PendingRestart, "network.max_companies") {
		t.Errorf("result = %+v, %v", result, err)
	}

	h.stop(t, v.ID)
	if pending := h.view(t, v.ID).Runtime.PendingRestart; pending == nil || len(pending) != 0 {
		t.Errorf("pending after stop = %#v", pending)
	}
}

// TestPatchSettingsOfNextRelease changes settings of a server that still runs
// the release it had before its version was changed.
func TestPatchSettingsOfNextRelease(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{}, "")
	console := h.useConsole(t, v.ID)
	h.running(t, v.ID) // reports 15.3
	h.pinRecord(t, v.ID, "16.0")

	result, err := h.m.PatchSettings(ctx, v.ID, map[string]any{
		"vehicle.max_trains": 8000, "vehicle.max_ships": 4000, "economy.town_min_distance": 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	// 15.3 allows 5000 vehicles of a type, and has no town_min_distance.
	if !slices.Equal(result.AppliedLive, []string{"vehicle.max_ships"}) || result.LiveErrors != nil ||
		!slices.Equal(result.PendingRestart, []string{"economy.town_min_distance", "vehicle.max_trains"}) {
		t.Errorf("result = applied %v, errors %v, pending %v", result.AppliedLive, result.LiveErrors, result.PendingRestart)
	}
	if want := []string{"setting vehicle.max_ships 4000"}; !slices.Equal(console.history(), want) {
		t.Errorf("commands = %q, want %q", console.history(), want)
	}
	if result.Settings.Version != "16.0" || result.Settings.Values["vehicle.max_trains"] != 8000 {
		t.Errorf("settings of %q with %v trains", result.Settings.Version, result.Settings.Values["vehicle.max_trains"])
	}

	// Back on 15.3, its limits count, also for what was stored for 16.0.
	h.pinRecord(t, v.ID, "15.3")
	if _, err := h.m.PatchSettings(ctx, v.ID, map[string]any{"vehicle.max_trains": 8000}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("8000 trains on 15.3 = %v", err)
	}
	got, err := h.m.GetSettings(v.ID)
	if err != nil || got.Version != "15.3" || got.Values["vehicle.max_trains"] != 5000 {
		t.Errorf("settings of %q with %v trains, %v", got.Version, got.Values["vehicle.max_trains"], err)
	}
}

func TestPatchSettingsWhileStarting(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.net.refuse = -1
	ctx := context.Background()
	v := h.create(t, CreateRequest{}, "")
	h.start(t, v.ID)
	result, err := h.m.PatchSettings(ctx, v.ID, map[string]any{"network.max_clients": 9})
	if err != nil || len(result.AppliedLive) != 0 || !slices.Equal(result.PendingRestart, []string{"network.max_clients"}) {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if err := h.m.Restart(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if pending := h.view(t, v.ID).Runtime.PendingRestart; len(pending) != 0 {
		t.Errorf("pending after restart = %v", pending)
	}
	// A crash clears the list too.
	if _, err := h.m.PatchSettings(ctx, v.ID, map[string]any{"network.max_clients": 10}); err != nil {
		t.Fatal(err)
	}
	h.typeLine(t, v.ID, "die")
	if r := h.awaitState(t, v.ID, StateCrashed); len(r.PendingRestart) != 0 {
		t.Errorf("pending after crash = %v", r.PendingRestart)
	}
}

func TestRedactSecrets(t *testing.T) {
	t.Parallel()
	for line, want := range map[string]string{
		`setting network.server_password "a b"`:                             `setting network.server_password [redacted]`,
		`dbg: [net:3] [rcon] Client-id 5 executed: SETTING rcon_password x`: `dbg: [net:3] [rcon] Client-id 5 executed: SETTING rcon_password [redacted]`,
		`setting_newgame "network.admin_password" x`:                        `setting_newgame "network.admin_password" [redacted]`,
		`server_pw hunter2`: `server_pw [redacted]`,
		`Current value for 'network.rcon_password' is 'hunter2'.`:           `Current value for 'network.rcon_password' is '[redacted]'.`,
		`network.server_password = hunter2`:                                 `network.server_password = [redacted]`,
		`setting network.server_password`:                                   `setting network.server_password`,
		`setting network.max_clients 5`:                                     `setting network.max_clients 5`,
		`Applied live setting: network.server_password = [redacted] (live)`: `Applied live setting: network.server_password = [redacted] (live)`,
	} {
		if got := redactSecrets(line); got != want {
			t.Errorf("redactSecrets(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestRawConfig(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{Name: "Raw", ServerPassword: "raw-secret"}, "")

	main, err := h.m.GetRawConfig(v.ID, settings.FileMain)
	if err != nil || main.File != settings.FileMain || !strings.Contains(main.Content, "ini_version") {
		t.Fatalf("main = %+v, %v", main, err)
	}
	private, err := h.m.GetRawConfig(v.ID, settings.FilePrivate)
	if err != nil || !strings.Contains(private.Content, "Raw") || strings.Contains(private.Content, "raw-secret") {
		t.Fatalf("private = %+v, %v", private, err)
	}
	for _, file := range []settings.ConfigFile{settings.FileSecrets, "../manager.db", ""} {
		if got, err := h.m.GetRawConfig(v.ID, file); !errors.Is(err, ErrForbidden) || got.Content != "" {
			t.Errorf("get %q = %v", file, err)
		}
		if _, err := h.m.PutRawConfig(ctx, v.ID, file, "[network]\n"); !errors.Is(err, ErrForbidden) {
			t.Errorf("put %q = %v", file, err)
		}
	}
	for name, c := range map[string]struct {
		file    settings.ConfigFile
		content string
		want    error
	}{
		"protected key": {settings.FileMain, strings.Replace(main.Content, "server_admin_port = 14000", "server_admin_port = 1", 1), ErrForbidden},
		"secret":        {settings.FilePrivate, private.Content + "[network]\nrcon_password = x\n", ErrForbidden},
		"no version":    {settings.FileMain, strings.Replace(main.Content, "ini_version", "other", 1), ErrInvalidInput},
		"broken header": {settings.FilePrivate, private.Content + "[network\n", ErrInvalidInput},
	} {
		if c.content == main.Content {
			t.Fatalf("%s: the test content did not change", name)
		}
		if _, err := h.m.PutRawConfig(ctx, v.ID, c.file, c.content); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", name, err, c.want)
		}
	}
	if again, err := h.m.GetRawConfig(v.ID, settings.FileMain); err != nil || again.Content != main.Content {
		t.Errorf("a rejected edit changed openttd.cfg: %v", err)
	}

	edited := strings.Replace(main.Content, "max_clients = 25", "max_clients = 33", 1)
	got, err := h.m.PutRawConfig(ctx, v.ID, settings.FileMain, edited)
	if err != nil || got.Config.MaxClients != 33 || len(got.Runtime.PendingRestart) != 0 {
		t.Fatalf("put = %+v, %v", got, err)
	}
	h.awaitConfigEvent(t, v.ID, func(s ServerView) bool { return s.Config.MaxClients == 33 })

	h.running(t, v.ID)
	renamed := strings.Replace(private.Content, "Raw", "Hand edited", 1)
	got, err = h.m.PutRawConfig(ctx, v.ID, settings.FilePrivate, renamed)
	if err != nil || got.Name != "Hand edited" || h.stored(t, v.ID).Name != "Hand edited" ||
		!slices.Equal(got.Runtime.PendingRestart, []string{"raw:private.cfg"}) {
		t.Fatalf("put = %+v, %v", got, err)
	}
	got, err = h.m.PutRawConfig(ctx, v.ID, settings.FileMain, main.Content)
	if err != nil || !slices.Equal(got.Runtime.PendingRestart, []string{"raw:openttd.cfg", "raw:private.cfg"}) {
		t.Fatalf("put = %+v, %v", got, err)
	}
	if h.iniValue(t, v.ID, "secrets.cfg", "server_password") != "raw-secret" {
		t.Error("secrets changed")
	}
}

func TestDatabaseFailureRestoresConfiguration(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{Name: "Stable"}, "")
	if _, err := h.opts.DB.Exec(`CREATE TRIGGER nope BEFORE UPDATE ON servers BEGIN SELECT RAISE(ABORT, 'nope'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{Name: ptr("Lost")}); err == nil {
		t.Error("update succeeded")
	}
	if _, err := h.m.PatchSettings(ctx, v.ID, map[string]any{settingServerName: "Lost", "network.max_clients": 7}); err == nil {
		t.Error("patch succeeded")
	}
	if got := h.view(t, v.ID); got.Name != "Stable" || got.Config.MaxClients != 25 || h.iniValue(t, v.ID, "private.cfg", "server_name") != "Stable" {
		t.Errorf("view = %+v", got)
	}
}

func TestCreateWithInitialSettings(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()

	v, err := h.m.Create(ctx, CreateRequest{
		Name: "Custom Rules",
		Settings: map[string]any{
			"difficulty.max_loan":           500000,
			"economy.inflation":             true,
			"economy.timekeeping_units":     "1",
			"vehicle.road_side":             "left",
			"construction.map_height_limit": 40,
			"linkgraph.distribution_pax":    "2",
		},
	})
	if err != nil {
		t.Fatalf("Create with settings: %v", err)
	}
	got, err := h.m.GetSettings(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]any{
		"difficulty.max_loan":           500000,
		"economy.inflation":             true,
		"economy.timekeeping_units":     "1",
		"vehicle.road_side":             "left",
		"construction.map_height_limit": 40,
		"linkgraph.distribution_pax":    "2",
		"construction.freeform_edges":   true,
	} {
		if got.Values[id] != want {
			t.Errorf("%s = %#v, want %#v", id, got.Values[id], want)
		}
	}

	// Rejects unknown, manager-owned, dedicated-field or invalid settings before creating the server.
	for _, bad := range []map[string]any{
		{"network.server_port": 4000},
		{"unknown.setting": 1},
		{"construction.map_height_limit": 5},
		{"network.server_name": "Override"},
		{"network.server_password": "secret"},
		{"network.max_clients": 50},
		{"game_creation.map_x": "10"},
		{"economy.minutes_per_calendar_year": 0},
	} {
		if _, err := h.m.Create(ctx, CreateRequest{Name: "Bad", Settings: bad}); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("Create(%v): err = %v, want ErrInvalidInput", bad, err)
		}
	}

	// Wallclock timekeeping allows custom minutes_per_calendar_year, and AllowZero accepts json.Number("0").
	v2, err := h.m.Create(ctx, CreateRequest{
		Name: "Wallclock Rules",
		Settings: map[string]any{
			"economy.timekeeping_units":         "1",
			"economy.minutes_per_calendar_year": json.Number("24"),
			"construction.map_height_limit":     json.Number("0"),
		},
	})
	if err != nil {
		t.Fatalf("Create wallclock server: %v", err)
	}
	got2, err := h.m.GetSettings(v2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Values["economy.minutes_per_calendar_year"] != 24 || got2.Values["construction.map_height_limit"] != 0 {
		t.Errorf("wallclock values = %v / %v", got2.Values["economy.minutes_per_calendar_year"], got2.Values["construction.map_height_limit"])
	}
}
