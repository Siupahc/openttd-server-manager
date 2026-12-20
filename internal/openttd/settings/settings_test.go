package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"

	"openttd-server-manager/internal/openttd/ini"
)

var managerOwned = []string{
	"network.server_port",
	"network.server_admin_port",
	"network.admin_password",
	"network.allow_insecure_admin_login",
	"network.server_admin_chat",
}

const adminPassword = "admin-secret-value"

func newConfigs(t *testing.T) *ini.ServerConfigs {
	t.Helper()
	configs, err := ini.GenerateServerConfigs(ini.ServerConfigParams{
		ServerName: "Test Server", GamePort: 3979, AdminPort: 14000, AdminPassword: adminPassword,
		MapX: 7, MapY: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	return configs
}

func contents(c *ini.ServerConfigs) string {
	return c.Main.String() + "\x00" + c.Private.String() + "\x00" + c.Secrets.String()
}

// The functions below work on the newest vanilla release.

func vanillaCategories() []CategoryInfo { return CategoriesFor(Newest(FlavorVanilla)) }

func vanillaCatalog() []SettingDef { return CatalogFor(Newest(FlavorVanilla)) }

func vanillaLookup(id string) (SettingDef, bool) { return LookupFor(Newest(FlavorVanilla), id) }

func vanillaSnapshot(configs *ini.ServerConfigs) Snapshot {
	return ReadSnapshotFor(Newest(FlavorVanilla), configs)
}

func vanillaPatch(configs *ini.ServerConfigs, patch map[string]any) ([]Change, error) {
	return ApplyPatchFor(Newest(FlavorVanilla), configs, patch)
}

func mustApply(t *testing.T, configs *ini.ServerConfigs, patch map[string]any) []Change {
	t.Helper()
	changes, err := vanillaPatch(configs, patch)
	if err != nil {
		t.Fatal(err)
	}
	return changes
}

func changeIDs(changes []Change) []string {
	var ids []string
	for _, c := range changes {
		ids = append(ids, c.Def.ID)
	}
	return ids
}

// otherValue returns a valid value of d that differs from its default.
func otherValue(d SettingDef) any {
	switch d.Type {
	case TypeBool:
		return !d.Default.(bool)
	case TypeInt:
		if d.AllowZero && d.Default.(int) == 0 {
			return *d.Min
		}
		step := 1
		if d.Step != nil {
			step = *d.Step
		}
		if v := d.Default.(int) + step; v <= *d.Max {
			return v
		}
		return d.Default.(int) - step
	case TypeEnum:
		for _, o := range d.Options {
			if o.Value != d.Default {
				return o.Value
			}
		}
	case TypeString:
		return `Other "quoted" name`
	}
	return "other password"
}

func TestCatalogIntegrity(t *testing.T) {
	var categoryIDs []string
	for _, c := range vanillaCategories() {
		categoryIDs = append(categoryIDs, c.ID)
		if c.Label == "" || c.Description == "" {
			t.Errorf("category %s lacks a label or description", c.ID)
		}
	}
	wantCategories := []string{
		"network", "autosave", "world", "difficulty", "economy",
		"vehicles", "construction", "linkgraph", "pathfinding", "scripts",
	}
	if !slices.Equal(categoryIDs, wantCategories) {
		t.Fatalf("categories = %v, want %v", categoryIDs, wantCategories)
	}

	seen := map[string]bool{}
	previousCategory := 0
	for _, d := range vanillaCatalog() {
		if seen[d.ID] {
			t.Errorf("%s is listed twice", d.ID)
		}
		seen[d.ID] = true
		if d.ID != d.Section+"."+d.Key || d.Section == "" || d.Key == "" {
			t.Errorf("%s: section %q and key %q do not match the ID", d.ID, d.Section, d.Key)
		}
		if d.Label == "" || d.Description == "" {
			t.Errorf("%s lacks a label or description", d.ID)
		}
		if slices.Contains(managerOwned, d.ID) {
			t.Errorf("%s is owned by the manager and must not be editable", d.ID)
		}

		category := slices.Index(categoryIDs, d.Category)
		if category < previousCategory {
			t.Errorf("%s: unknown or out of order category %q", d.ID, d.Category)
		}
		previousCategory = category

		wantFile := FileMain
		switch d.ID {
		case "network.server_name":
			wantFile = FilePrivate
		case "network.server_password", "network.rcon_password":
			wantFile = FileSecrets
		}
		if d.File != wantFile {
			t.Errorf("%s: file = %s, want %s", d.ID, d.File, wantFile)
		}
		if d.Sensitive != (d.Type == TypePassword) || d.Sensitive != (d.File == FileSecrets) {
			t.Errorf("%s: inconsistent sensitivity", d.ID)
		}
		if !slices.Contains([]ApplyMode{ApplyLive, ApplyRestart, ApplyNewGame}, d.ApplyMode) {
			t.Errorf("%s: apply mode %q", d.ID, d.ApplyMode)
		}

		switch d.Type {
		case TypeInt:
			if d.Min == nil || d.Max == nil || *d.Min > *d.Max {
				t.Errorf("%s: bad range", d.ID)
				continue
			}
		case TypeEnum:
			values := map[string]bool{}
			for _, o := range d.Options {
				if o.Label == "" || o.Value == "" || strings.Contains(o.Value, `"`) || strings.TrimSpace(o.Value) != o.Value || values[o.Value] {
					t.Errorf("%s: bad option %+v", d.ID, o)
				}
				values[o.Value] = true
			}
			if len(values) < 2 {
				t.Errorf("%s: too few options", d.ID)
			}
		case TypeString, TypePassword:
			if d.MaxBytes <= 0 {
				t.Errorf("%s: no size limit", d.ID)
			}
		case TypeBool:
		default:
			t.Errorf("%s: type %q", d.ID, d.Type)
		}

		// The default must pass the setting's own validation, unchanged.
		if v, err := normalize(d, d.Default); err != nil || v != d.Default {
			t.Errorf("%s: default %#v: got %#v, %v", d.ID, d.Default, v, err)
		}

		got, ok := vanillaLookup(d.ID)
		if !ok || got.ID != d.ID {
			t.Errorf("Lookup(%s) failed", d.ID)
		}
	}
	for _, id := range managerOwned {
		if _, ok := vanillaLookup(id); ok {
			t.Errorf("Lookup(%s) found a manager-owned setting", id)
		}
	}
}

func TestApplyModes(t *testing.T) {
	want := map[string]ApplyMode{
		"network.server_name":           ApplyLive,
		"network.server_password":       ApplyLive,
		"network.rcon_password":         ApplyLive,
		"network.server_game_type":      ApplyLive,
		"gui.autosave_interval":         ApplyRestart,
		"gui.max_num_autosaves":         ApplyLive,
		"game_creation.map_x":           ApplyNewGame,
		"game_creation.map_y":           ApplyNewGame,
		"game_creation.starting_year":   ApplyNewGame,
		"economy.inflation":             ApplyNewGame,
		"economy.timekeeping_units":     ApplyNewGame,
		"vehicle.road_side":             ApplyNewGame,
		"vehicle.max_trains":            ApplyLive,
		"difficulty.max_loan":           ApplyNewGame,
		"station.never_expire_airports": ApplyNewGame,
	}
	for id, mode := range want {
		if d, ok := vanillaLookup(id); !ok || d.ApplyMode != mode {
			t.Errorf("%s: apply mode %q (found %v), want %q", id, d.ApplyMode, ok, mode)
		}
	}
}

func TestResultsAreCopies(t *testing.T) {
	before, err := json.Marshal([]any{vanillaCategories(), vanillaCatalog()})
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(d SettingDef) {
		for _, p := range []*int{d.Min, d.Max, d.Step} {
			if p != nil {
				*p = -12345
			}
		}
		if len(d.Options) > 0 {
			d.Options[0] = EnumOption{"x", "x"}
		}
	}
	vanillaCategories()[0].ID = "x"
	defs := vanillaCatalog()
	for _, d := range defs {
		mutate(d)
	}
	defs[0].ID = "x"
	for _, id := range []string{"difficulty.max_loan", "game_creation.landscape"} {
		d, _ := vanillaLookup(id)
		mutate(d)
	}
	for _, c := range mustApply(t, newConfigs(t), map[string]any{"difficulty.max_loan": 10000, "game_creation.landscape": "arctic"}) {
		mutate(c.Def)
	}
	after, err := json.Marshal([]any{vanillaCategories(), vanillaCatalog()})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("modifying returned values changed the catalog")
	}
}

func TestJSONShape(t *testing.T) {
	d, _ := vanillaLookup("difficulty.max_loan")
	data, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"id":"difficulty.max_loan"`, `"applyMode":"new_game_only"`, `"default":300000`, `"min":0`, `"step":10000`, `"file":"openttd.cfg"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("JSON lacks %s: %s", want, data)
		}
	}
}

func TestReadSnapshot(t *testing.T) {
	configs := newConfigs(t)
	s := vanillaSnapshot(configs)
	want := map[string]any{
		"network.server_name":      "Test Server",
		"network.server_game_type": "local",
		"network.max_clients":      25,
		"network.pause_on_join":    true, // absent: default
		"game_creation.map_x":      "7",
		"game_creation.map_y":      "8",
		"gui.autosave_interval":    10,
		"vehicle.road_side":        "right",
	}
	for id, v := range want {
		if s.Values[id] != v {
			t.Errorf("%s = %#v, want %#v", id, s.Values[id], v)
		}
	}
	if got := s.SecretsSet; !maps.Equal(got, map[string]bool{"network.server_password": false, "network.rcon_password": false}) {
		t.Errorf("SecretsSet = %v", got)
	}
	if len(s.Values)+len(s.SecretsSet) != len(vanillaCatalog()) {
		t.Errorf("snapshot covers %d settings, catalog has %d", len(s.Values)+len(s.SecretsSet), len(vanillaCatalog()))
	}

	mustApply(t, configs, map[string]any{"network.server_password": "hunter2-very-secret"})
	s = vanillaSnapshot(configs)
	if !s.SecretsSet["network.server_password"] || s.SecretsSet["network.rcon_password"] {
		t.Errorf("SecretsSet = %v", s.SecretsSet)
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"hunter2", adminPassword} {
		if strings.Contains(string(data), secret) {
			t.Errorf("snapshot discloses a password: %s", data)
		}
	}
}

func TestReadSnapshotParsing(t *testing.T) {
	tests := []struct {
		id, raw string
		want    any
	}{
		{"network.pause_on_join", "off", false},
		{"network.pause_on_join", "0", false},
		{"difficulty.disasters", "on", true},
		{"difficulty.disasters", "1", true},
		{"difficulty.disasters", "yes", false},
		{"network.max_clients", `"40"`, 40},
		{"network.max_clients", "many", 25},
		{"network.max_clients", "1000", 255}, // numbers are clamped
		{"network.max_clients", "0", 2},
		{"network.max_clients", "-1", 2},
		{"construction.map_height_limit", "5", 15},
		{"construction.map_height_limit", "0", 0},
		{"vehicle.max_trains", "10001", 10000},
		{"network.max_clients", "", 25},
		{"difficulty.max_loan", "0", 0},
		{"difficulty.max_loan", "5000", 300000},
		{"game_creation.landscape", "tropic", "tropic"},
		{"game_creation.landscape", "1", "arctic"},
		{"game_creation.landscape", "9", "temperate"},
		{"vehicle.road_side", "0", "left"},
		{"game_creation.map_x", "10", "10"},
		{"game_creation.map_x", "1", "6"},
		{"game_creation.map_x", "14", "12"}, // made for JGRPP
		{"game_creation.map_x", "big", "8"},
		{"game_creation.tree_placer", "3", "2"}, // an option of JGRPP
		{"network.server_name", `"  spaced  "`, "  spaced  "},
		{"network.server_name", `""`, "Unnamed Server"},
	}
	for _, tt := range tests {
		d, ok := vanillaLookup(tt.id)
		if !ok {
			t.Fatalf("unknown %s", tt.id)
		}
		configs := &ini.ServerConfigs{Main: ini.New(), Private: ini.New(), Secrets: ini.New()}
		if err := fileOf(configs, d.File).Set(d.Section, d.Key, tt.raw); err != nil {
			t.Fatal(err)
		}
		if got := vanillaSnapshot(configs).Values[tt.id]; got != tt.want {
			t.Errorf("%s = %q: got %#v, want %#v", tt.id, tt.raw, got, tt.want)
		}
	}

	for _, configs := range []*ini.ServerConfigs{nil, {}} {
		if got := vanillaSnapshot(configs).Values["network.max_clients"]; got != 25 {
			t.Errorf("empty configs: max_clients = %#v", got)
		}
	}
}

func TestApplyPatchRoundTrip(t *testing.T) {
	configs := newConfigs(t)
	// Start from OpenTTD's defaults, so that every other value is a change.
	configs.Main, configs.Private, configs.Secrets = ini.New(), ini.New(), ini.New()
	patch := map[string]any{}
	for _, d := range vanillaCatalog() {
		patch[d.ID] = otherValue(d)
	}
	changes := mustApply(t, configs, patch)

	var allIDs []string
	for _, d := range vanillaCatalog() {
		allIDs = append(allIDs, d.ID)
	}
	if got := changeIDs(changes); !slices.Equal(got, allIDs) {
		t.Fatalf("changes are not complete and in catalog order: %v", got)
	}
	for _, c := range changes {
		if (c.RconCommand != "") != (c.Def.ApplyMode == ApplyLive) {
			t.Errorf("%s: mode %s with command %q", c.Def.ID, c.Def.ApplyMode, c.RconCommand)
		}
		if got, ok := fileOf(configs, c.Def.File).Get(c.Def.Section, c.Def.Key); !ok || got != c.INIValue {
			t.Errorf("%s: file holds %q, change says %q", c.Def.ID, got, c.INIValue)
		}
	}

	// A reload of the serialised files yields the same values.
	reload := func(f *ini.File) *ini.File {
		parsed, err := ini.Parse(bytes.NewReader(f.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	reloaded := &ini.ServerConfigs{Main: reload(configs.Main), Private: reload(configs.Private), Secrets: reload(configs.Secrets)}
	snapshot := vanillaSnapshot(reloaded)
	for _, d := range vanillaCatalog() {
		if d.Sensitive {
			if !snapshot.SecretsSet[d.ID] {
				t.Errorf("%s is not set", d.ID)
			}
		} else if snapshot.Values[d.ID] != patch[d.ID] {
			t.Errorf("%s = %#v, want %#v", d.ID, snapshot.Values[d.ID], patch[d.ID])
		}
	}
	if again := mustApply(t, reloaded, patch); len(again) != 0 {
		t.Errorf("applying the same patch again changed %v", changeIDs(again))
	}
}

func TestApplyPatchSkipsNoOps(t *testing.T) {
	configs := newConfigs(t)
	before := contents(configs)
	changes := mustApply(t, configs, map[string]any{
		"network.max_clients":     float64(25),     // present
		"network.pause_on_join":   true,            // absent, equals default
		"network.server_name":     " Test Server ", // trimmed
		"network.server_password": "",              // already empty
		"network.rcon_password":   "",
		"vehicle.road_side":       "right",
		"game_creation.map_x":     "7",
	})
	if len(changes) != 0 || contents(configs) != before {
		t.Errorf("no-op patch changed %v", changeIDs(changes))
	}
	if changes := mustApply(t, configs, nil); len(changes) != 0 {
		t.Errorf("empty patch changed %v", changeIDs(changes))
	}

	// A value OpenTTD cannot read is replaced, even by the default.
	if err := configs.Main.Set("network", "max_clients", "lots"); err != nil {
		t.Fatal(err)
	}
	if changes := mustApply(t, configs, map[string]any{"network.max_clients": 25}); len(changes) != 1 {
		t.Errorf("unreadable value was not replaced: %v", changeIDs(changes))
	}
}

func TestApplyPatchNumbers(t *testing.T) {
	var decoded map[string]any
	if err := json.Unmarshal([]byte(`{"network.max_clients": 40, "difficulty.max_loan": 5e5}`), &decoded); err != nil {
		t.Fatal(err)
	}
	configs := newConfigs(t)
	changes := mustApply(t, configs, decoded)
	if len(changes) != 2 || changes[0].INIValue != "40" || changes[1].INIValue != "500000" {
		t.Fatalf("changes = %v", changes)
	}
	for _, v := range []any{41, int32(42), int64(43), json.Number("44"), json.Number("4.5e1")} {
		if changes := mustApply(t, configs, map[string]any{"network.max_clients": v}); len(changes) != 1 {
			t.Errorf("%T %v: changes = %v", v, v, changes)
		}
	}
	if got := vanillaSnapshot(configs).Values["network.max_clients"]; got != 45 {
		t.Errorf("max_clients = %v", got)
	}

	// AllowZero accepts 0 (including as json.Number) in addition to [Min, Max],
	// and rejects values in (0, Min).
	if changes := mustApply(t, configs, map[string]any{"construction.map_height_limit": 20}); len(changes) != 1 || changes[0].INIValue != "20" {
		t.Errorf("map_height_limit = 20: changes = %v", changes)
	}
	if changes := mustApply(t, configs, map[string]any{"construction.map_height_limit": json.Number("0")}); len(changes) != 1 || changes[0].INIValue != "0" {
		t.Errorf("map_height_limit = 0: changes = %v", changes)
	}
	for _, bad := range []int{-1, 1, 14, 256} {
		if _, err := vanillaPatch(configs, map[string]any{"construction.map_height_limit": bad}); !errors.Is(err, ErrInvalidSetting) {
			t.Errorf("map_height_limit = %d: err = %v, want ErrInvalidSetting", bad, err)
		}
	}

	// economy.minutes_per_calendar_year can only differ from 12 in Wallclock mode.
	if _, err := vanillaPatch(configs, map[string]any{"economy.minutes_per_calendar_year": 0}); !errors.Is(err, ErrInvalidSetting) {
		t.Errorf("minutes_per_calendar_year=0 in calendar mode: err = %v, want ErrInvalidSetting", err)
	}
	if changes := mustApply(t, configs, map[string]any{
		"economy.timekeeping_units":         "1",
		"economy.minutes_per_calendar_year": 0,
	}); len(changes) != 2 {
		t.Errorf("wallclock + minutes_per_calendar_year=0: changes = %v", changes)
	}
	if _, err := vanillaPatch(configs, map[string]any{
		"economy.timekeeping_units":         "0",
		"economy.minutes_per_calendar_year": 30,
	}); !errors.Is(err, ErrInvalidSetting) {
		t.Errorf("calendar + minutes_per_calendar_year=30: err = %v, want ErrInvalidSetting", err)
	}

	// construction.freeform_edges (not game_creation.freeform_edges).
	if _, ok := vanillaLookup("game_creation.freeform_edges"); ok {
		t.Error("game_creation.freeform_edges must not exist; OpenTTD uses construction.freeform_edges")
	}
	if _, ok := vanillaLookup("construction.freeform_edges"); !ok {
		t.Error("construction.freeform_edges missing from catalog")
	}
	// Client-only settings must not appear in the server catalog.
	for _, clientOnly := range []string{"network.use_relay_service", "game_creation.water_border_presets"} {
		if _, ok := vanillaLookup(clientOnly); ok {
			t.Errorf("%s is client-only and must not be in the server catalog", clientOnly)
		}
	}
}

func TestApplyPatchRejects(t *testing.T) {
	tests := []struct {
		id    string
		value any
	}{
		{"network.server_port", 4000},
		{"network.server_admin_port", 4000},
		{"network.admin_password", "x"},
		{"network.allow_insecure_admin_login", true},
		{"network.server_admin_chat", false},
		{"no.such_setting", 1},
		{"network.max_clients", nil},
		{"network.max_clients", "10"},
		{"network.max_clients", true},
		{"network.max_clients", 10.5},
		{"network.max_clients", math.NaN()},
		{"network.max_clients", math.Inf(1)},
		{"network.max_clients", 1e300},
		{"network.max_clients", json.Number("x")},
		{"network.max_clients", 1},
		{"network.max_clients", 256},
		{"difficulty.max_loan", 15000},
		{"difficulty.max_loan", -10000},
		{"difficulty.max_loan", 2000010000},
		{"network.pause_on_join", "true"},
		{"network.pause_on_join", 1},
		{"game_creation.landscape", "desert"},
		{"game_creation.landscape", "1"},
		{"game_creation.map_x", 9},
		{"game_creation.map_x", "13"},
		{"economy.timekeeping_units", "2"},
		{"network.server_name", ""},
		{"network.server_name", "   "},
		{"network.server_name", "a\nb"},
		{"network.server_name", "a\tb"},
		{"network.server_name", "trailing tab\t"},
		{"network.server_name", "a\x00b"},
		{"network.server_name", "a\x7fb"},
		{"network.server_name", "a\xffb"},
		{"network.server_name", "private use " + string(rune(0xE000))},
		{"network.server_name", `ends with \`},
		{"network.server_name", strings.Repeat("a", 80)},
		{"network.server_name", strings.Repeat("é", 40)},
		{"network.server_name", 5},
		{"network.server_password", "*"},
		{"network.rcon_password", "*"},
		{"network.server_password", strings.Repeat("s", 33)},
		{"network.server_password", "s\ncret"},
		{"network.rcon_password", `s3cret\`},
		{"network.rcon_password", 123456},
	}
	for _, tt := range tests {
		configs := newConfigs(t)
		before := contents(configs)
		changes, err := vanillaPatch(configs, map[string]any{tt.id: tt.value})
		if !errors.Is(err, ErrInvalidSetting) {
			t.Errorf("%s = %#v: error = %v", tt.id, tt.value, err)
			continue
		}
		if !strings.Contains(err.Error(), tt.id) {
			t.Errorf("%s: error does not name the setting: %v", tt.id, err)
		}
		if changes != nil || contents(configs) != before {
			t.Errorf("%s = %#v: configs were modified", tt.id, tt.value)
		}
	}
}

func TestApplyPatchAllOrNothing(t *testing.T) {
	configs := newConfigs(t)
	before := contents(configs)
	secret := "TOPSECRET-" + strings.Repeat("z", 40)
	changes, err := vanillaPatch(configs, map[string]any{
		"network.server_name":     "Renamed",
		"network.max_clients":     40,
		"network.max_companies":   99,
		"vehicle.road_side":       "middle",
		"network.server_password": secret,
		"network.rcon_password":   `OTHERSECRET\`,
	})
	if !errors.Is(err, ErrInvalidSetting) || changes != nil {
		t.Fatalf("changes = %v, error = %v", changes, err)
	}
	if contents(configs) != before {
		t.Error("an invalid patch was partially applied")
	}
	for _, id := range []string{"network.max_companies", "vehicle.road_side", "network.server_password", "network.rcon_password"} {
		if !strings.Contains(err.Error(), id) {
			t.Errorf("error lacks %s: %v", id, err)
		}
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Errorf("error discloses a password: %v", err)
	}

	for _, incomplete := range []*ini.ServerConfigs{nil, {Main: ini.New()}} {
		if _, err := vanillaPatch(incomplete, map[string]any{"network.max_clients": 40}); err == nil {
			t.Error("incomplete configs were accepted")
		}
	}
}

func TestPasswordSetAndClear(t *testing.T) {
	configs := newConfigs(t)
	const secret = ` pa"ss word `
	changes := mustApply(t, configs, map[string]any{"network.server_password": secret})
	if len(changes) != 1 {
		t.Fatalf("changes = %v", changes)
	}
	c := changes[0]
	if c.Cleared || c.INIValue != `"`+secret+`"` || c.RconCommand != `setting network.server_password " pa\"ss word "` {
		t.Errorf("cleared=%v value=%q command=%q", c.Cleared, c.INIValue, c.RconCommand)
	}
	if got, _ := configs.Secrets.Get("network", "server_password"); ini.Unquote(got) != secret {
		t.Errorf("secrets.cfg holds %q", got)
	}
	if strings.Contains(configs.Main.String()+configs.Private.String(), "pa") && strings.Contains(configs.Main.String()+configs.Private.String(), "ss word") {
		t.Error("password leaked into a non-secret file")
	}
	if got, _ := configs.Secrets.Get("network", "admin_password"); ini.Unquote(got) != adminPassword {
		t.Error("admin password was altered")
	}

	var log bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&log, nil))
	logger.Info("changed", "change", c)
	logger.Info("changed", "changes", fmt.Sprint(changes))
	for _, text := range []string{log.String(), fmt.Sprintf("%v %+v %s", c, &c, changes)} {
		if strings.Contains(text, "ss word") || !strings.Contains(text, "[redacted]") {
			t.Errorf("password not redacted: %s", text)
		}
	}

	if again := mustApply(t, configs, map[string]any{"network.server_password": secret}); len(again) != 0 {
		t.Errorf("unchanged password reported as a change")
	}

	changes = mustApply(t, configs, map[string]any{"network.server_password": ""})
	if len(changes) != 1 || !changes[0].Cleared || changes[0].INIValue != "" || changes[0].RconCommand != "setting network.server_password *" {
		t.Fatalf("clearing: %v", changes)
	}
	if vanillaSnapshot(configs).SecretsSet["network.server_password"] {
		t.Error("password still set")
	}
}

func TestRconCommands(t *testing.T) {
	changes := mustApply(t, newConfigs(t), map[string]any{
		"network.server_name":      `  My "Best" Server \o/  `,
		"network.rcon_password":    "r",
		"network.server_game_type": "invite-only",
		"network.max_clients":      20,
		"network.pause_on_join":    false,
		"gui.autosave_interval":    30,
		"game_creation.map_x":      "10",
	})
	var commands []string
	for _, c := range changes {
		commands = append(commands, c.RconCommand)
	}
	want := []string{
		`setting network.server_name "My \"Best\" Server \o/"`,
		`setting network.rcon_password "r"`,
		"setting network.server_game_type invite-only",
		"setting network.max_clients 20",
		"setting network.pause_on_join false",
		"", // restart required
		"", // new game only
	}
	if !slices.Equal(commands, want) {
		t.Errorf("commands = %q, want %q", commands, want)
	}
}

func TestValidateRawINIAccepts(t *testing.T) {
	current := newConfigs(t)
	before := contents(current)
	edited := "# my comment\r\n" + strings.Replace(current.Main.String(), "max_clients = 25", "; players\nmax_clients = 64", 1) +
		"\n[custom]\n\tfoo = bar\nrcon_password =\nserver_password = \"\"\n"
	f, err := ValidateRawINI(FileMain, "\ufeff"+edited, current)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# my comment\n", "; players\nmax_clients = 64\n", "[custom]\n\tfoo = bar\n"} {
		if !strings.Contains(f.String(), want) {
			t.Errorf("result lacks %q:\n%s", want, f)
		}
	}
	if contents(current) != before {
		t.Error("current configs were modified")
	}

	private := current.Private.String() + "# more\n"
	if f, err := ValidateRawINI(FilePrivate, private, current); err != nil || f.String() != private {
		t.Errorf("private.cfg: %v", err)
	}
	longest := current.Main.String() + "k = " + strings.Repeat("v", 1018) + "\r\n"
	if _, err := ValidateRawINI(FileMain, longest, current); err != nil {
		t.Errorf("line of 1022 bytes: %v", err)
	}
}

func TestValidateRawINIRejects(t *testing.T) {
	current := newConfigs(t)
	main := current.Main.String()
	replace := func(old, new string) string {
		if !strings.Contains(main, old) {
			t.Fatalf("main config lacks %q", old)
		}
		return strings.Replace(main, old, new, 1)
	}
	type test struct {
		name    string
		file    ConfigFile
		content string
		want    error
	}
	tests := []test{
		{"secrets.cfg", FileSecrets, current.Secrets.String(), ErrForbiddenConfig},
		{"empty secrets.cfg", FileSecrets, "", ErrForbiddenConfig},
		{"other file", "../openttd.cfg", main, ErrForbiddenConfig},
		{"no file", "", main, ErrForbiddenConfig},
		{"too large", FileMain, main + strings.Repeat("#\n", 256<<10), ErrInvalidSetting},
		{"invalid UTF-8", FileMain, main + "# \xff\n", ErrInvalidSetting},
		{"NUL", FileMain, main + "# \x00\n", ErrInvalidSetting},
		{"long line", FileMain, main + "# " + strings.Repeat("x", 1021) + "\n", ErrInvalidSetting},
		{"bare protected key", FileMain, replace("server_port = 3979", "server_port\nserver_port = 3979"), ErrForbiddenConfig},
		{"unterminated quoted protected key", FileMain, replace("server_admin_port = 14000", "\t\"server_admin_port \nserver_admin_port = 14000"), ErrForbiddenConfig},
		{"bare version key", FileMain, replace("ini_version = 7", "ini_version\nini_version = 7"), ErrForbiddenConfig},
		{"unclosed header", FileMain, "[network\nserver_port = 80\n" + main, ErrInvalidSetting},
		{"no version", FileMain, replace("ini_version = 7", ""), ErrInvalidSetting},
		{"version zero", FileMain, replace("ini_version = 7", "ini_version = 0"), ErrInvalidSetting},
		{"version garbage", FileMain, replace("ini_version = 7", "ini_version = seven"), ErrInvalidSetting},
		{"empty", FileMain, "", ErrInvalidSetting},
		{"game port changed", FileMain, replace("server_port = 3979", "server_port = 80"), ErrForbiddenConfig},
		{"game port removed", FileMain, replace("server_port = 3979", ""), ErrForbiddenConfig},
		{"game port shadowed", FileMain, "[network]\nserver_port = 80\n" + main, ErrForbiddenConfig},
		{"admin port changed", FileMain, replace("server_admin_port = 14000", "server_admin_port = 3980"), ErrForbiddenConfig},
		{"admin port removed", FileMain, replace("server_admin_port = 14000", "# server_admin_port = 14000"), ErrForbiddenConfig},
		{"admin chat disabled", FileMain, replace("server_admin_chat = true", "server_admin_chat = false"), ErrForbiddenConfig},
		{"admin chat removed", FileMain, replace("server_admin_chat = true", ""), ErrForbiddenConfig},
		{"bind addresses changed", FilePrivate, strings.Replace(current.Private.String(), "0.0.0.0", "192.0.2.1", 1), ErrForbiddenConfig},
		{"bind addresses removed", FilePrivate, "[network]\nserver_name = x\n", ErrForbiddenConfig},
		{"loopback ban in private.cfg", FilePrivate, current.Private.String() + "\n[bans]\n127.0.0.1\n", ErrForbiddenConfig},
		{"loopback ban kv in private.cfg", FilePrivate, current.Private.String() + "\n[bans]\n127.0.0.1 = \n", ErrForbiddenConfig},
		{"loopback ban quoted in private.cfg", FilePrivate, current.Private.String() + "\n[bans]\n\"127.0.0.1\" = \n", ErrForbiddenConfig},
		{"loopback cidr ban in private.cfg", FilePrivate, current.Private.String() + "\n[bans]\n127.0.0.0/8\n", ErrForbiddenConfig},
		{"insecure login enabled", FileMain, replace("allow_insecure_admin_login = false", "allow_insecure_admin_login = true"), ErrForbiddenConfig},
		{"insecure login removed", FileMain, replace("allow_insecure_admin_login = false", ""), ErrForbiddenConfig},
		{"secret in repeated section", FileMain, main + "[network]\nrcon_password = LEAKED\n", ErrForbiddenConfig},
		{"secret before sections", FileMain, "rcon_password = LEAKED\n" + main, ErrForbiddenConfig},
		{"quoted secret key", FilePrivate, "[network]\n\"admin_password\" LEAKED\n", ErrForbiddenConfig},
		{"secret in list section", FilePrivate, "[bans]\n  server_password=LEAKED\n", ErrForbiddenConfig},
	}
	for _, key := range []string{"server_password", "rcon_password", "admin_password", "client_secret_key", "server_invite_code_secret"} {
		tests = append(tests,
			test{key + " in openttd.cfg", FileMain, replace("[network]\n", "[network]\n"+key+" = LEAKED\n"), ErrForbiddenConfig},
			test{key + " in private.cfg", FilePrivate, "[network]\n" + key + " = LEAKED\n", ErrForbiddenConfig})
	}
	for _, tt := range tests {
		f, err := ValidateRawINI(tt.file, tt.content, current)
		if !errors.Is(err, tt.want) || f != nil {
			t.Errorf("%s: error = %v, want %v", tt.name, err, tt.want)
			continue
		}
		if strings.Contains(err.Error(), "LEAKED") {
			t.Errorf("%s: error discloses a value: %v", tt.name, err)
		}
	}

	_, err := ValidateRawINI(FileMain, replace("server_admin_port = 14000", "server_admin_port = 1"), current)
	if err == nil || !strings.Contains(err.Error(), "network.server_admin_port") {
		t.Errorf("error does not name the protected key: %v", err)
	}
	if _, err := ValidateRawINI(FileMain, main, nil); !errors.Is(err, ErrForbiddenConfig) {
		t.Errorf("missing current configs for main: %v", err)
	}
	if _, err := ValidateRawINI(FilePrivate, current.Private.String(), nil); !errors.Is(err, ErrForbiddenConfig) {
		t.Errorf("missing current configs for private: %v", err)
	}
}
