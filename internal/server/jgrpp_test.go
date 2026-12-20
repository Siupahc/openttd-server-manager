package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/openttd/ini"
	"openttd-server-manager/internal/openttd/settings"
	"openttd-server-manager/internal/openttd/versions"
	"openttd-server-manager/internal/saves"
)

const jgrppVersion = "jgrpp-0.74.0"

// jgrppWelcome is the welcome of a JGRPP server of a map of 2^16 x 2^10 tiles,
// whose width wrapped to zero in its 16 bits.
func jgrppWelcome(width, height uint16) admin.WelcomeInfo {
	w := fakeWelcome
	w.Version, w.MapWidth, w.MapHeight = jgrppVersion, width, height
	return w
}

func withDefaultVersion(version string) func(*Options) {
	return func(o *Options) { o.DefaultVersion = version }
}

// jgrppSave is a complete savegame as JGRPP writes it: with the extension flag
// in the savegame version.
const jgrppSave = "OTTX\x80\x01\x00\x00data\x00\x00YZ"

func TestEffectiveVersion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		def, pin, want string
		flavor         settings.Flavor
	}{
		{"", "", "", settings.FlavorVanilla},
		{"16.0", "", "16.0", settings.FlavorVanilla},
		{jgrppVersion, "", jgrppVersion, settings.FlavorJGRPP},
		{jgrppVersion, "15.3", "15.3", settings.FlavorVanilla},
		{"16.0", "15.3", "15.3", settings.FlavorVanilla},
		{"16.0", jgrppVersion, jgrppVersion, settings.FlavorJGRPP},
		{"", jgrppVersion, jgrppVersion, settings.FlavorJGRPP},
	} {
		h := newHarness(t, withDefaultVersion(tc.def))
		if got := h.m.effectiveVersion(tc.pin); got != tc.want {
			t.Errorf("default %q, pin %q: version = %q, want %q", tc.def, tc.pin, got, tc.want)
		}
		v := h.create(t, CreateRequest{}, "")
		h.pinRecord(t, v.ID, tc.pin)
		if got := h.view(t, v.ID); got.EffectiveVersion != tc.want || got.Flavor != string(tc.flavor) {
			t.Errorf("default %q, pin %q: view has %q (%s), want %q (%s)", tc.def, tc.pin, got.EffectiveVersion, got.Flavor, tc.want, tc.flavor)
		}
		got, err := h.m.GetSettings(v.ID)
		if err != nil {
			t.Fatal(err)
		}
		want := settings.CatalogFor(settings.BuildOf(tc.want))
		if got.Version != tc.want || got.Flavor != tc.flavor || len(got.Catalog) != len(want) {
			t.Errorf("default %q, pin %q: %d settings of %q (%s), want %d of %q (%s)",
				tc.def, tc.pin, len(got.Catalog), got.Version, got.Flavor, len(want), tc.want, tc.flavor)
		}
	}
}

// pinRecord pins a server to a version without checking that it is installed.
func (h *harness) pinRecord(t *testing.T, id, version string) {
	t.Helper()
	i, err := h.m.lookup(id)
	if err != nil {
		t.Fatal(err)
	}
	i.mu.Lock()
	i.rec.OpenTTDVersion = version
	i.mu.Unlock()
}

func TestServerFlavorInViews(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ def, want string }{{"", "vanilla"}, {"15.3", "vanilla"}, {jgrppVersion, "jgrpp"}} {
		h := newHarness(t, withDefaultVersion(tc.def))
		v := h.create(t, CreateRequest{}, "")
		if v.Flavor != tc.want {
			t.Errorf("default %q: created view flavor = %q, want %q", tc.def, v.Flavor, tc.want)
		}
		if got := h.view(t, v.ID).Flavor; got != tc.want {
			t.Errorf("default %q: view flavor = %q, want %q", tc.def, got, tc.want)
		}
		if got := h.m.List()[0].Flavor; got != tc.want {
			t.Errorf("default %q: listed flavor = %q, want %q", tc.def, got, tc.want)
		}
		if _, err := h.m.UpdateServer(context.Background(), v.ID, UpdateServerRequest{PublicStatus: ptr(true)}); err != nil {
			t.Fatal(err)
		}
		if s, err := h.m.GetPublicStatus(v.ID); err != nil || s.Flavor != tc.want {
			t.Errorf("default %q: public flavor = %q, %v", tc.def, s.Flavor, err)
		}

		// A pin overrides the default binary.
		other := map[string]string{"vanilla": jgrppVersion, "jgrpp": "15.3"}[tc.want]
		h.pinRecord(t, v.ID, other)
		wantPinned := map[string]string{jgrppVersion: "jgrpp", "15.3": "vanilla"}[other]
		if got := h.view(t, v.ID).Flavor; got != wantPinned {
			t.Errorf("default %q pinned to %s: flavor = %q, want %q", tc.def, other, got, wantPinned)
		}
		if s, err := h.m.GetPublicStatus(v.ID); err != nil || s.Flavor != wantPinned {
			t.Errorf("default %q pinned to %s: public flavor = %q, %v", tc.def, other, s.Flavor, err)
		}
	}
}

// jgrppOnlySetting returns an integer setting that only JGRPP has, with a value
// in its range other than its default.
func jgrppOnlySetting(t *testing.T) (settings.SettingDef, int) {
	t.Helper()
	for _, d := range settings.CatalogFor(settings.BuildOf(jgrppVersion)) {
		if d.JGRPPOnly && d.Type == settings.TypeInt && d.Min != nil && d.Max != nil && d.Section != "" && d.Key != "" {
			if v := int(*d.Min); v != toInt(d.Default) {
				return d, v
			}
			return d, int(*d.Max)
		}
	}
	t.Fatal("no integer setting only JGRPP has")
	return settings.SettingDef{}, 0
}

func toInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return -1
}

// iniValueAt reads any key of a configuration file of a server.
func (h *harness) iniValueAt(t *testing.T, id, file, section, key string) string {
	t.Helper()
	f, err := ini.LoadFile(filepath.Join(h.dir(id), file))
	if err != nil {
		t.Fatal(err)
	}
	v, _ := f.Get(section, key)
	return ini.Unquote(v)
}

func TestJGRPPServerSettings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	only, onlyValue := jgrppOnlySetting(t)
	jgrppOnly := map[string]any{"economy.timekeeping_units": "1", only.ID: onlyValue}

	t.Run("vanilla refuses what only JGRPP has", func(t *testing.T) {
		h := newHarness(t, nil)
		_, err := h.m.Create(ctx, CreateRequest{Name: "x", Settings: map[string]any{only.ID: onlyValue}})
		if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("create = %v, want ErrInvalidInput", err)
		}
		v := h.create(t, CreateRequest{}, "")
		if _, err := h.m.PatchSettings(ctx, v.ID, jgrppOnly); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("patch = %v, want ErrInvalidInput", err)
		}
		got, err := h.m.GetSettings(v.ID)
		if err != nil || got.Flavor != settings.FlavorVanilla {
			t.Fatalf("settings = %q, %v", got.Flavor, err)
		}
		for _, d := range got.Catalog {
			if d.JGRPPOnly {
				t.Fatalf("vanilla catalog holds %s", d.ID)
			}
		}
	})

	t.Run("JGRPP", func(t *testing.T) {
		h := newHarness(t, withDefaultVersion(jgrppVersion))
		v, err := h.m.Create(ctx, CreateRequest{Name: "Big", MapX: 16, MapY: 10, Settings: jgrppOnly})
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		if v.Flavor != "jgrpp" || !v.Config.Wallclock || v.Config.MapX != 16 || v.Config.MapY != 10 {
			t.Errorf("view = flavor %q, config %+v", v.Flavor, v.Config)
		}
		if got := h.iniValueAt(t, v.ID, "openttd.cfg", "version", "ini_version"); got != "8" {
			t.Errorf("ini_version = %q, want 8", got)
		}
		got, err := h.m.GetSettings(v.ID)
		if err != nil || got.Flavor != settings.FlavorJGRPP {
			t.Fatalf("settings = %q, %v", got.Flavor, err)
		}
		found := false
		for _, d := range got.Catalog {
			found = found || (d.ID == only.ID && d.JGRPPOnly)
		}
		if !found || toInt(got.Values[only.ID]) != onlyValue {
			t.Errorf("JGRPP settings missing: found %v, value %v", found, got.Values[only.ID])
		}
		if len(got.Categories) != len(settings.CategoriesFor(settings.BuildOf(jgrppVersion))) {
			t.Errorf("categories = %d", len(got.Categories))
		}

		result, err := h.m.PatchSettings(ctx, v.ID, map[string]any{"economy.minutes_per_calendar_year": 120})
		if err != nil || result.Settings.Flavor != settings.FlavorJGRPP || result.Server.Flavor != "jgrpp" {
			t.Fatalf("patch = %+v, %v", result, err)
		}
		if got := h.iniValueAt(t, v.ID, "openttd.cfg", "economy", "minutes_per_calendar_year"); got != "120" {
			t.Errorf("minutes_per_calendar_year = %q", got)
		}
		// The name is renamed through the catalog of the flavor.
		renamed, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{Name: ptr("Bigger")})
		if err != nil || renamed.Name != "Bigger" {
			t.Fatalf("rename = %+v, %v", renamed, err)
		}
		if _, err := h.m.PatchSettings(ctx, v.ID, map[string]any{"network.server_name": "Biggest"}); err != nil {
			t.Fatal(err)
		}
		if h.view(t, v.ID).Name != "Biggest" {
			t.Errorf("name = %q", h.view(t, v.ID).Name)
		}
	})

	t.Run("Wallclock follows the configuration", func(t *testing.T) {
		h := newHarness(t, withDefaultVersion(jgrppVersion))
		v := h.create(t, CreateRequest{}, "")
		if v.Config.Wallclock {
			t.Error("calendar server reports wallclock")
		}
		after, err := h.m.PatchSettings(ctx, v.ID, map[string]any{"economy.timekeeping_units": "1"})
		if err != nil || !after.Server.Config.Wallclock {
			t.Fatalf("patch = %+v, %v", after.Server.Config, err)
		}
	})
}

func TestSettingsFlavorFollowsPin(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	v := h.create(t, CreateRequest{}, "")
	h.pinRecord(t, v.ID, jgrppVersion)
	got, err := h.m.GetSettings(v.ID)
	if err != nil || got.Flavor != settings.FlavorJGRPP {
		t.Errorf("settings of a JGRPP server = %q, %v", got.Flavor, err)
	}
}

func TestSaveFlavorGuards(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, nil)
	v := h.create(t, CreateRequest{}, "")
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(h.dir(v.ID), filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("save/jgr.sav", jgrppSave)
	write("save/vanilla.sav", completeSave)
	if files, err := h.m.ListSaves(v.ID); err != nil {
		t.Fatal(err)
	} else {
		for _, f := range files {
			if want := map[string]string{"jgr.sav": saves.FlavorJGRPP, "vanilla.sav": saves.FlavorVanilla}[f.Path]; f.Flavor != want {
				t.Errorf("%s: flavor %q, want %q", f.Path, f.Flavor, want)
			}
		}
	}

	// As a startup save.
	_, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{StartupSave: ptr("jgr.sav")})
	if !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "created by JGRPP") {
		t.Errorf("JGRPP startup save on a vanilla server = %v", err)
	}
	if got := h.stored(t, v.ID).StartupSave; got != "" {
		t.Errorf("startup save = %q after the refusal", got)
	}
	if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{StartupSave: ptr("vanilla.sav")}); err != nil {
		t.Errorf("vanilla startup save: %v", err)
	}
	// The version of the same request counts: the save suits a server that is
	// moved to JGRPP at the same time.
	h.pinRecord(t, v.ID, "")
	i, _ := h.m.lookup(v.ID)
	i.mu.Lock()
	i.defaultVersion = jgrppVersion
	i.mu.Unlock()
	h.m.defaultVersion = jgrppVersion
	if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{StartupSave: ptr("jgr.sav")}); err != nil {
		t.Errorf("JGRPP startup save on a JGRPP server: %v", err)
	}
	h.m.defaultVersion = ""
	i.mu.Lock()
	i.defaultVersion = ""
	i.mu.Unlock()
	if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{StartupSave: ptr("jgr.sav"), OpenTTDVersion: ptr("")}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("JGRPP startup save with the default version = %v", err)
	}

	// While running.
	console := h.useConsole(t, v.ID)
	h.running(t, v.ID)
	err = h.m.LoadSave(ctx, v.ID, "jgr.sav")
	if !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "cannot be loaded by vanilla OpenTTD") {
		t.Errorf("load of a JGRPP save on vanilla = %v", err)
	}
	if _, loaded := console.state(); len(loaded) != 0 {
		t.Errorf("console loaded %v", loaded)
	}
	if err := h.m.LoadSave(ctx, v.ID, "vanilla.sav"); err != nil {
		t.Errorf("load of a vanilla save: %v", err)
	}
}

func TestJGRPPServerLoadsJGRPPSaves(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, withDefaultVersion(jgrppVersion))
	v := h.create(t, CreateRequest{}, "")
	path := filepath.Join(h.dir(v.ID), "save", "jgr.sav")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(jgrppSave), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{StartupSave: ptr("jgr.sav")}); err != nil {
		t.Errorf("startup save: %v", err)
	}
	h.useConsole(t, v.ID)
	session := h.running(t, v.ID)
	// The welcome of the process tells what it is.
	session.send(admin.WelcomeEvent{WelcomeInfo: jgrppWelcome(512, 512)})
	h.await(t, v.ID, "JGRPP welcome", func(r RuntimeState) bool { return r.OpenTTDVersion == jgrppVersion })
	if err := h.m.LoadSave(ctx, v.ID, "jgr.sav"); err != nil {
		t.Errorf("load: %v", err)
	}
}

func TestMapSize(t *testing.T) {
	t.Parallel()
	welcome := func(w, h uint16) admin.WelcomeInfo { return admin.WelcomeInfo{MapWidth: w, MapHeight: h} }
	for name, tc := range map[string]struct {
		w             admin.WelcomeInfo
		x, y          int
		width, height uint32
	}{
		"as announced":                    {welcome(128, 256), 9, 9, 128, 256},
		"widest uint16":                   {welcome(65535, 1024), 16, 10, 65535, 1024},
		"width wrapped":                   {welcome(0, 1024), 16, 10, 65536, 1024},
		"both wrapped":                    {welcome(0, 0), 16, 16, 65536, 65536},
		"height wrapped":                  {welcome(512, 0), 9, 16, 512, 65536},
		"largest exponent":                {welcome(0, 256), 20, 8, 1 << 20, 256},
		"exponent too small to be a map":  {welcome(0, 256), 5, 8, 0, 256},
		"exponent too large to be a map":  {welcome(0, 0), 21, 21, 0, 0},
		"no settings known":               {welcome(0, 0), 0, 0, 0, 0},
		"announced size beats the config": {welcome(512, 512), 16, 16, 512, 512},
	} {
		if width, height := mapSize(tc.w, ConfigSummary{MapX: tc.x, MapY: tc.y}); width != tc.width || height != tc.height {
			t.Errorf("%s: %dx%d, want %dx%d", name, width, height, tc.width, tc.height)
		}
	}
}

func TestLargeMapWelcome(t *testing.T) {
	t.Parallel()
	h := newHarness(t, withDefaultVersion(jgrppVersion))
	v := h.create(t, CreateRequest{MapX: 16, MapY: 10}, "")
	h.start(t, v.ID)
	session := h.net.session(t, 1)
	h.awaitState(t, v.ID, StateRunning)

	// The width of 2^16 does not fit the welcome.
	session.send(admin.WelcomeEvent{WelcomeInfo: jgrppWelcome(0, 1024)})
	r := h.await(t, v.ID, "wrapped width", func(r RuntimeState) bool { return r.MapWidth == 65536 })
	if r.MapHeight != 1024 || r.OpenTTDVersion != jgrppVersion {
		t.Errorf("runtime = %dx%d, version %q", r.MapWidth, r.MapHeight, r.OpenTTDVersion)
	}
	if _, err := h.m.UpdateServer(context.Background(), v.ID, UpdateServerRequest{PublicStatus: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if s, err := h.m.GetPublicStatus(v.ID); err != nil || s.MapWidth != 65536 || s.MapHeight != 1024 || s.Flavor != "jgrpp" {
		t.Errorf("public status = %+v, %v", s, err)
	}
	// The same game after a reconnect keeps its history; another size does not.
	i, _ := h.m.lookup(v.ID)
	i.mu.Lock()
	identity := i.live.game
	i.mu.Unlock()
	if identity.width != 65536 || identity.height != 1024 {
		t.Errorf("identity = %+v", identity)
	}
}

func TestJoinDateInWallclock(t *testing.T) {
	t.Parallel()
	joined := uint32(1950*360 + 30*5 + 14)
	for _, tc := range []struct {
		name     string
		settings map[string]any
		date     uint32
		want     string
	}{
		{"calendar", nil, 730000, admin.FormatDate(730000)},
		{"wallclock", map[string]any{"economy.timekeeping_units": "1"}, joined, "1950-06-15"},
	} {
		h := newHarness(t, withDefaultVersion(jgrppVersion))
		v := h.create(t, CreateRequest{Settings: tc.settings}, "")
		h.start(t, v.ID)
		session := h.net.session(t, 1)
		h.awaitState(t, v.ID, StateRunning)
		session.send(admin.ClientInfoEvent{ClientID: 5, Name: "amy", CompanyID: admin.CompanySpectator, JoinDate: tc.date})
		r := h.await(t, v.ID, tc.name+" player", func(r RuntimeState) bool { return r.PlayerCount == 1 })
		if got := r.Players[0].JoinDate; got != tc.want {
			t.Errorf("%s: join date = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCompanyProtected(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, version string
		reported      bool
		want          bool
	}{
		{"vanilla always reports it", "15.3", true, false},
		{"vanilla without it", "15.3", false, false},
		{"unknown version", "", true, false},
		{"JGRPP protected", jgrppVersion, true, true},
		{"JGRPP open", jgrppVersion, false, false},
	} {
		h := newHarness(t, nil)
		v := h.create(t, CreateRequest{}, "")
		h.start(t, v.ID)
		session := h.net.session(t, 1)
		h.awaitState(t, v.ID, StateRunning)
		if tc.version != "15.3" {
			w := fakeWelcome
			w.Version = tc.version
			session.send(admin.WelcomeEvent{WelcomeInfo: w})
			h.await(t, v.ID, tc.name+" welcome", func(r RuntimeState) bool { return r.OpenTTDVersion == tc.version })
		}
		session.send(
			admin.CompanyInfoEvent{CompanyID: 0, Name: "Info", Protected: tc.reported},
			admin.CompanyInfoEvent{CompanyID: 1, Name: "Update", Protected: !tc.reported},
			admin.CompanyUpdateEvent{CompanyID: 1, Name: "Update", Protected: tc.reported},
		)
		r := h.await(t, v.ID, tc.name+" companies", func(r RuntimeState) bool { return len(r.Companies) == 2 })
		for _, c := range r.Companies {
			if c.Protected != tc.want {
				t.Errorf("%s: company %d protected = %v, want %v", tc.name, c.ID, c.Protected, tc.want)
			}
		}
		if _, err := h.m.UpdateServer(context.Background(), v.ID, UpdateServerRequest{PublicStatus: ptr(true)}); err != nil {
			t.Fatal(err)
		}
		s, err := h.m.GetPublicStatus(v.ID)
		if err != nil || len(s.Companies) != 2 || s.Companies[0].Protected != tc.want || s.Companies[1].Protected != tc.want {
			t.Errorf("%s: public companies = %+v, %v", tc.name, s.Companies, err)
		}
	}
}

// snapshotInstance is an instance for the economy snapshots, in wallclock mode
// or not.
func snapshotInstance(wallclock bool, date string) *instance {
	i := &instance{config: ConfigSummary{Wallclock: wallclock}}
	i.live.gameDate = date
	return i
}

func TestEconomySnapshotsWithStandingCalendar(t *testing.T) {
	t.Parallel()
	age := func(i *instance, d time.Duration) {
		latest := &i.live.economy[len(i.live.economy)-1]
		latest.RecordedAt = latest.RecordedAt.Add(-d)
	}
	company := func(id uint8, money int64) Company { return Company{ID: id, Name: "C", Money: money} }

	t.Run("a standing calendar appends", func(t *testing.T) {
		i := snapshotInstance(true, "1950-01-01")
		i.snapshotEconomyLocked(company(0, 1))
		i.snapshotEconomyLocked(company(1, 2)) // the same burst
		if n := len(i.live.economy); n != 1 || len(i.live.economy[0].Companies) != 2 {
			t.Fatalf("burst: %+v", i.live.economy)
		}
		i.snapshotEconomyLocked(company(0, 3)) // a reconnect poll right away
		if n := len(i.live.economy); n != 1 || i.live.economy[0].Companies[0].Money != 3 {
			t.Fatalf("quick repeat: %+v", i.live.economy)
		}
		age(i, 6*time.Second)
		i.snapshotEconomyLocked(company(0, 4)) // the next month
		if n := len(i.live.economy); n != 2 {
			t.Fatalf("next month: %+v", i.live.economy)
		}
		latest := i.live.economy[1]
		if latest.GameDate != "1950-01-01" || len(latest.Companies) != 1 || latest.Companies[0].Money != 4 {
			t.Errorf("latest = %+v", latest)
		}
		if i.live.economy[0].Companies[0].Money != 3 {
			t.Errorf("history was rewritten: %+v", i.live.economy[0])
		}
		// The rest of the companies of the month join the new snapshot, not the old one.
		i.snapshotEconomyLocked(company(1, 5))
		if n := len(i.live.economy); n != 2 || len(i.live.economy[1].Companies) != 2 || len(i.live.economy[0].Companies) != 2 {
			t.Errorf("second company: %+v", i.live.economy)
		}
	})

	t.Run("refreshing never appends", func(t *testing.T) {
		i := snapshotInstance(true, "1950-01-01")
		i.snapshotEconomyLocked(company(0, 1))
		age(i, time.Hour)
		c := company(0, 1)
		c.Vehicles.Trains = 4
		i.refreshSnapshotLocked(c)
		if n := len(i.live.economy); n != 1 || i.live.economy[0].Companies[0].Vehicles != 4 {
			t.Errorf("refresh: %+v", i.live.economy)
		}
		i.refreshSnapshotLocked(company(7, 1)) // not part of it
		if len(i.live.economy[0].Companies) != 1 {
			t.Errorf("refresh of a stranger: %+v", i.live.economy)
		}
	})

	t.Run("a calendar that moves keeps one snapshot per date", func(t *testing.T) {
		i := snapshotInstance(false, "1950-01-01")
		i.snapshotEconomyLocked(company(0, 1))
		age(i, time.Hour)
		i.snapshotEconomyLocked(company(0, 2))
		if n := len(i.live.economy); n != 1 || i.live.economy[0].Companies[0].Money != 2 {
			t.Fatalf("same date: %+v", i.live.economy)
		}
		i.live.gameDate = "1950-02-01"
		i.snapshotEconomyLocked(company(0, 3))
		if n := len(i.live.economy); n != 2 {
			t.Errorf("new date: %+v", i.live.economy)
		}
	})

	t.Run("the history is bounded", func(t *testing.T) {
		i := snapshotInstance(true, "1950-01-01")
		for n := range economyCapacity + 10 {
			i.snapshotEconomyLocked(company(0, int64(n)))
			age(i, time.Minute)
		}
		if n := len(i.live.economy); n != economyCapacity {
			t.Fatalf("%d snapshots, want %d", n, economyCapacity)
		}
		if first := i.live.economy[0].Companies[0].Money; first != 10 {
			t.Errorf("oldest kept = %d, want 10", first)
		}
	})
}

func TestEconomyHistoryWithStandingCalendar(t *testing.T) {
	t.Parallel()
	h := newHarness(t, withDefaultVersion(jgrppVersion))
	v := h.create(t, CreateRequest{Settings: map[string]any{"economy.timekeeping_units": "1"}}, "")
	h.start(t, v.ID)
	session := h.net.session(t, 1)
	h.awaitState(t, v.ID, StateRunning)
	eventually(t, "initial polls", func() bool { _, polls, _ := session.history(); return len(polls) >= 5 })

	// The calendar stands still from here on.
	h.sync(t, v.ID, session, 730000)
	session.send(admin.CompanyEconomyEvent{CompanyID: 0, Money: 1})
	eventually(t, "first snapshot", func() bool { return len(h.economy(t, v.ID).History) == 1 })
	i, err := h.m.lookup(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	i.mu.Lock()
	i.live.economy[len(i.live.economy)-1].RecordedAt = time.Now().Add(-time.Minute)
	i.mu.Unlock()
	session.send(admin.CompanyEconomyEvent{CompanyID: 0, Money: 2})
	eventually(t, "second snapshot", func() bool { return len(h.economy(t, v.ID).History) == 2 })

	history := h.economy(t, v.ID).History
	if len(history) != 2 || history[0].Companies[0].Money != 1 || history[1].Companies[0].Money != 2 {
		t.Errorf("history = %+v", history)
	}
}

func TestMapVersionErrRateLimited(t *testing.T) {
	t.Parallel()
	err := mapVersionErr(errors.Join(errors.New("fetch"), versions.ErrRateLimited))
	if !errors.Is(err, ErrUpstream) || !errors.Is(err, versions.ErrRateLimited) {
		t.Errorf("error = %v, want ErrUpstream and ErrRateLimited", err)
	}
}

func TestDefaultTimings(t *testing.T) {
	t.Parallel()
	timing := Timing{}.withDefaults()
	if timing.SaveTimeout != 60*time.Second || timing.SaveOnStopTimeout != 30*time.Second {
		t.Errorf("save timeouts = %s, %s", timing.SaveTimeout, timing.SaveOnStopTimeout)
	}
}
