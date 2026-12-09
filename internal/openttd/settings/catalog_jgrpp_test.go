package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"openttd-server-manager/internal/openttd/ini"
)

func newJGRPPConfigs(t *testing.T) *ini.ServerConfigs {
	t.Helper()
	configs, err := ini.GenerateServerConfigs(ini.ServerConfigParams{
		Flavor: ini.FlavorJGRPP, ServerName: "JGRPP Server", GamePort: 3979, AdminPort: 14000,
		AdminPassword: adminPassword, MapX: 7, MapY: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	return configs
}

func mustApplyFor(t *testing.T, flavor Flavor, configs *ini.ServerConfigs, patch map[string]any) []Change {
	t.Helper()
	changes, err := ApplyPatchFor(flavor, configs, patch)
	if err != nil {
		t.Fatal(err)
	}
	return changes
}

func ids(defs []SettingDef) []string {
	out := make([]string, len(defs))
	for i, d := range defs {
		out[i] = d.ID
	}
	return out
}

func reloadConfigs(t *testing.T, c *ini.ServerConfigs) *ini.ServerConfigs {
	t.Helper()
	reload := func(f *ini.File) *ini.File {
		parsed, err := ini.Parse(bytes.NewReader(f.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	return &ini.ServerConfigs{Main: reload(c.Main), Private: reload(c.Private), Secrets: reload(c.Secrets)}
}

// setRaw stores a raw value the way a hand-edited file would hold it.
func setRaw(t *testing.T, configs *ini.ServerConfigs, section, key, raw string) {
	t.Helper()
	if err := configs.Main.Set(section, key, raw); err != nil {
		t.Fatal(err)
	}
}

func TestFlavorAPI(t *testing.T) {
	if got := CatalogFor(FlavorVanilla); len(got) != 212 {
		t.Errorf("vanilla catalog has %d settings, want 212", len(got))
	}
	if got := CatalogFor(FlavorJGRPP); len(got) != 338 {
		t.Errorf("JGRPP catalog has %d settings, want 338", len(got))
	}

	// The functions without a flavor, and the empty flavor, are vanilla.
	if !reflect.DeepEqual(Catalog(), CatalogFor(FlavorVanilla)) || !reflect.DeepEqual(Catalog(), CatalogFor("")) {
		t.Error("Catalog differs from CatalogFor(FlavorVanilla)")
	}
	if !reflect.DeepEqual(Categories(), CategoriesFor(FlavorVanilla)) || !reflect.DeepEqual(Categories(), CategoriesFor("")) {
		t.Error("Categories differs from CategoriesFor(FlavorVanilla)")
	}
	for _, d := range Catalog() {
		got, ok := Lookup(d.ID)
		forFlavor, okFor := LookupFor("", d.ID)
		if !ok || !okFor || !reflect.DeepEqual(got, d) || !reflect.DeepEqual(forFlavor, d) {
			t.Fatalf("Lookup(%s) differs from the catalog", d.ID)
		}
	}
	configs := newConfigs(t)
	if !reflect.DeepEqual(ReadSnapshot(configs), ReadSnapshotFor("", configs)) || !reflect.DeepEqual(ReadSnapshot(configs), ReadSnapshotFor(FlavorVanilla, configs)) {
		t.Error("ReadSnapshot differs from ReadSnapshotFor(FlavorVanilla)")
	}

	// Vanilla categories are the 10 of OpenTTD 15.3; JGRPP adds one after World.
	var vanilla, jgrpp []string
	for _, c := range CategoriesFor(FlavorVanilla) {
		vanilla = append(vanilla, c.ID)
	}
	for _, c := range CategoriesFor(FlavorJGRPP) {
		jgrpp = append(jgrpp, c.ID)
		if c.Label == "" || c.Description == "" {
			t.Errorf("category %s lacks a label or description", c.ID)
		}
	}
	wantVanilla := []string{"network", "autosave", "world", "difficulty", "economy", "vehicles", "construction", "linkgraph", "pathfinding", "scripts"}
	wantJGRPP := []string{"network", "autosave", "world", "time", "difficulty", "economy", "vehicles", "construction", "linkgraph", "pathfinding", "scripts"}
	if !slices.Equal(vanilla, wantVanilla) || !slices.Equal(jgrpp, wantJGRPP) {
		t.Errorf("categories: vanilla %v, JGRPP %v", vanilla, jgrpp)
	}
	if c := CategoriesFor(FlavorJGRPP)[3]; c.ID != CategoryTime || c.Label != "Time & Clocks" || c.Description != "Day length, wallclock timekeeping and timetable clock settings." {
		t.Errorf("time category = %+v", c)
	}

	// An unknown flavor has nothing, and cannot be patched.
	if CategoriesFor("modded") != nil || CatalogFor("modded") != nil || len(ReadSnapshotFor("modded", configs).Values) != 0 {
		t.Error("unknown flavor has settings")
	}
	if _, ok := LookupFor("modded", "network.max_clients"); ok {
		t.Error("unknown flavor found a setting")
	}
	if _, err := ApplyPatchFor("modded", configs, map[string]any{"network.max_clients": 30}); !errors.Is(err, ErrInvalidSetting) {
		t.Errorf("unknown flavor: err = %v, want ErrInvalidSetting", err)
	}
}

func TestVanillaCatalogHasNoJGRPPSettings(t *testing.T) {
	for _, d := range Catalog() {
		if d.JGRPPOnly || d.iniSections != nil || d.literal {
			t.Errorf("%s: vanilla setting carries JGRPP data", d.ID)
		}
		if d.Category == CategoryTime {
			t.Errorf("%s: vanilla has no time category", d.ID)
		}
		data, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "jgrpp") {
			t.Errorf("%s: JSON mentions JGRPP: %s", d.ID, data)
		}
	}
	// The settings that JGRPP replaced are still vanilla's.
	for _, id := range jgrppRemoved {
		if _, ok := Lookup(id); !ok {
			t.Errorf("vanilla lost %s", id)
		}
	}
	for _, g := range goldenJGRPPNew {
		if _, ok := Lookup(g.id); ok {
			t.Errorf("vanilla has the JGRPP setting %s", g.id)
		}
		if _, err := ApplyPatch(newConfigs(t), map[string]any{g.id: g.def}); !errors.Is(err, ErrInvalidSetting) {
			t.Errorf("vanilla ApplyPatch accepted %s: %v", g.id, err)
		}
	}
}

// TestCatalogInvariants checks both catalogs: unique IDs, categories in order,
// valid defaults, ranges and options.
func TestCatalogInvariants(t *testing.T) {
	vanillaIDs := map[string]bool{}
	for _, d := range Catalog() {
		vanillaIDs[d.ID] = true
	}
	spacedOptions := map[string]bool{"difficulty.train_flip_reverse_allowed": true}
	emptyOptions := map[string]bool{"misc.savegame_format": true}
	secrets := map[string]bool{"network.server_password": true, "network.rcon_password": true, "network.settings_password": true}

	for _, flavor := range []Flavor{FlavorVanilla, FlavorJGRPP} {
		t.Run(string(flavor), func(t *testing.T) {
			var categoryIDs []string
			for _, c := range CategoriesFor(flavor) {
				categoryIDs = append(categoryIDs, c.ID)
			}
			seen := map[string]bool{}
			previousCategory := 0
			for _, d := range CatalogFor(flavor) {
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
				switch {
				case d.ID == "network.server_name":
					wantFile = FilePrivate
				case secrets[d.ID]:
					wantFile = FileSecrets
				}
				if d.File != wantFile {
					t.Errorf("%s: file = %s, want %s", d.ID, d.File, wantFile)
				}
				if secrets[d.ID] && flavor == FlavorVanilla && d.ID == "network.settings_password" {
					t.Errorf("%s exists in vanilla", d.ID)
				}
				if d.Sensitive != (d.Type == TypePassword) || d.Sensitive != (d.File == FileSecrets) {
					t.Errorf("%s: inconsistent sensitivity", d.ID)
				}
				if !slices.Contains([]ApplyMode{ApplyLive, ApplyRestart, ApplyNewGame}, d.ApplyMode) {
					t.Errorf("%s: apply mode %q", d.ID, d.ApplyMode)
				}
				if want := flavor == FlavorJGRPP && !vanillaIDs[d.ID]; d.JGRPPOnly != want {
					t.Errorf("%s: JGRPPOnly = %v, want %v", d.ID, d.JGRPPOnly, want)
				}
				if flavor == FlavorVanilla && d.Category == CategoryTime {
					t.Errorf("%s: the time category is JGRPP's", d.ID)
				}

				switch d.Type {
				case TypeInt:
					if d.Min == nil || d.Max == nil || *d.Min > *d.Max {
						t.Errorf("%s: bad range", d.ID)
					}
					if d.Step != nil && *d.Step <= 0 {
						t.Errorf("%s: bad step", d.ID)
					}
				case TypeEnum:
					values := map[string]bool{}
					numeric := 0
					for _, o := range d.Options {
						if o.Label == "" || strings.Contains(o.Value, `"`) || values[o.Value] {
							t.Errorf("%s: bad option %+v", d.ID, o)
						}
						if o.Value == "" && !emptyOptions[d.ID] {
							t.Errorf("%s: empty option %+v", d.ID, o)
						}
						if strings.ContainsAny(o.Value, " \t") && !spacedOptions[d.ID] {
							t.Errorf("%s: option %+v contains a blank", d.ID, o)
						}
						if _, err := strconv.Atoi(o.Value); err == nil {
							numeric++
						}
						values[o.Value] = true
					}
					// parseStored tells values from positions by the first option.
					if !d.literal && numeric != 0 && numeric != len(d.Options) {
						t.Errorf("%s: mixes numeric and named options", d.ID)
					}
					if len(values) < 2 {
						t.Errorf("%s: too few options", d.ID)
					}
					if d.literal != emptyOptions[d.ID] {
						t.Errorf("%s: literal = %v", d.ID, d.literal)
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
				if got, ok := LookupFor(flavor, d.ID); !ok || got.ID != d.ID {
					t.Errorf("LookupFor(%s) failed", d.ID)
				}

				if len(d.iniSections) > 0 && (d.Section != "game_time" || !slices.Equal(d.iniSections, []string{"gui", "game_time"})) {
					t.Errorf("%s: unexpected sections %v", d.ID, d.iniSections)
				}
			}
			for _, id := range managerOwned {
				if _, ok := LookupFor(flavor, id); ok {
					t.Errorf("LookupFor(%s) found a manager-owned setting", id)
				}
			}
		})
	}
}

func TestJGRPPCounts(t *testing.T) {
	defs := CatalogFor(FlavorJGRPP)
	if len(defs) != 338 {
		t.Fatalf("%d settings, want 338", len(defs))
	}
	if len(jgrppRemoved) != 3 || len(jgrppModified) != 33 || len(goldenJGRPPNew) != 129 || len(goldenJGRPPModified) != 33 {
		t.Fatalf("removed %d, modified %d, golden new %d, golden modified %d", len(jgrppRemoved), len(jgrppModified), len(goldenJGRPPNew), len(goldenJGRPPModified))
	}

	// New settings by section: 128 from the JGRPP tables plus misc.savegame_format.
	bySection := map[string]int{}
	for _, d := range defs {
		if d.JGRPPOnly {
			bySection[d.Section]++
		}
	}
	want := map[string]int{
		"economy": 43, "vehicle": 25, "construction": 20, "game_creation": 15, "difficulty": 8, "station": 5,
		"game_time": 3, "gui": 2, "network": 3, "pf": 2, "order": 1, "linkgraph": 1, "misc": 1,
	}
	if !maps.Equal(bySection, want) {
		t.Errorf("new settings by section = %v, want %v", bySection, want)
	}

	// 212 vanilla settings - 3 removed + 129 new.
	inJGRPP := map[string]bool{}
	for _, d := range defs {
		inJGRPP[d.ID] = true
	}
	for _, id := range jgrppRemoved {
		if inJGRPP[id] {
			t.Errorf("%s must not be in the JGRPP catalog", id)
		}
	}
	vanilla := 0
	for _, d := range Catalog() {
		if inJGRPP[d.ID] {
			vanilla++
		} else if !slices.Contains(jgrppRemoved, d.ID) {
			t.Errorf("%s was dropped from the JGRPP catalog", d.ID)
		}
	}
	if vanilla != 209 {
		t.Errorf("%d vanilla settings kept, want 209", vanilla)
	}
	for _, id := range []string{"difficulty.train_flip_reverse_allowed", "construction.map_edge_mode", "construction.flood_from_edges"} {
		if !inJGRPP[id] {
			t.Errorf("%s is missing", id)
		}
	}
}

// matchGolden checks one setting against its expectation.
func matchGolden(t *testing.T, g goldenSetting, d SettingDef) {
	t.Helper()
	if d.Category != g.category || d.Type != g.typ || d.ApplyMode != g.mode || d.Default != g.def {
		t.Errorf("%s: category %s, type %s, mode %s, default %#v; want %s, %s, %s, %#v",
			g.id, d.Category, d.Type, d.ApplyMode, d.Default, g.category, g.typ, g.mode, g.def)
	}
	switch g.typ {
	case TypeInt:
		if d.Min == nil || d.Max == nil || *d.Min != g.min || *d.Max != g.max {
			t.Errorf("%s: range %v..%v, want %d..%d", g.id, d.Min, d.Max, g.min, g.max)
		}
	case TypeEnum:
		var values []string
		for _, o := range d.Options {
			values = append(values, o.Value)
		}
		if got := strings.Join(values, ","); got != g.values {
			t.Errorf("%s: options %s, want %s", g.id, got, g.values)
		}
	}
}

func TestJGRPPNewSettingsMatchResearch(t *testing.T) {
	seen := map[string]bool{}
	for _, g := range goldenJGRPPNew {
		if seen[g.id] {
			t.Errorf("%s is listed twice in the expectations", g.id)
		}
		seen[g.id] = true
		d, ok := LookupFor(FlavorJGRPP, g.id)
		if !ok {
			t.Errorf("%s is missing", g.id)
			continue
		}
		if !d.JGRPPOnly {
			t.Errorf("%s: not marked JGRPPOnly", g.id)
		}
		matchGolden(t, g, d)
	}
	// Nothing else is JGRPP's.
	for _, d := range CatalogFor(FlavorJGRPP) {
		if d.JGRPPOnly && !seen[d.ID] {
			t.Errorf("%s is JGRPPOnly but not in the expectations", d.ID)
		}
	}
}

func TestJGRPPModifiedSettingsMatchResearch(t *testing.T) {
	seen := map[string]bool{}
	for _, g := range goldenJGRPPModified {
		seen[g.id] = true
		d, ok := LookupFor(FlavorJGRPP, g.id)
		if !ok {
			t.Errorf("%s is missing", g.id)
			continue
		}
		if _, ok := Lookup(g.id); !ok || d.JGRPPOnly {
			t.Errorf("%s is not a vanilla setting", g.id)
		}
		matchGolden(t, g, d)
	}
	for id := range jgrppModified {
		if !seen[id] {
			t.Errorf("%s is modified but not in the expectations", id)
		}
	}

	// Everything else is exactly vanilla's, down to the description.
	for _, v := range Catalog() {
		if slices.Contains(jgrppRemoved, v.ID) || seen[v.ID] {
			continue
		}
		if got, _ := LookupFor(FlavorJGRPP, v.ID); !reflect.DeepEqual(got, v) {
			t.Errorf("%s differs from vanilla: %+v, want %+v", v.ID, got, v)
		}
	}
}

func TestJGRPPSpecificModifications(t *testing.T) {
	get := func(id string) SettingDef {
		t.Helper()
		d, ok := LookupFor(FlavorJGRPP, id)
		if !ok {
			t.Fatalf("%s is missing", id)
		}
		return d
	}
	// Maps: 64 to 1,048,576 tiles per side.
	for _, id := range []string{"game_creation.map_x", "game_creation.map_y"} {
		d := get(id)
		if len(d.Options) != 15 || d.Options[0].Label != "64" || d.Options[14].Label != "1,048,576" || d.Default != "8" || d.ApplyMode != ApplyNewGame {
			t.Errorf("%s = %+v", id, d)
		}
	}
	for _, id := range []string{"vehicle.max_trains", "vehicle.max_roadveh", "vehicle.max_aircraft", "vehicle.max_ships"} {
		if d := get(id); *d.Max != 10000 || *d.Min != 0 || d.ApplyMode != ApplyLive {
			t.Errorf("%s: %v..%v %s", id, *d.Min, *d.Max, d.ApplyMode)
		}
	}
	if d := get("economy.town_cargo_scale"); *d.Min != 1 || *d.Max != 5000 || d.ApplyMode != ApplyLive {
		t.Errorf("town_cargo_scale: %v..%v %s", *d.Min, *d.Max, d.ApplyMode)
	}
	if d := get("economy.industry_cargo_scale"); *d.Min != 5 || *d.Max != 3000 || d.ApplyMode != ApplyLive {
		t.Errorf("industry_cargo_scale: %v..%v %s", *d.Min, *d.Max, d.ApplyMode)
	}
	if d := get("game_creation.tree_placer"); d.Default != "3" || d.ApplyMode != ApplyNewGame || len(d.Options) != 4 || d.Options[3].Label != "Perfect" {
		t.Errorf("tree_placer = %+v", d)
	}
	if d := get("game_creation.amount_of_rivers"); len(d.Options) != 6 || d.Options[5].Value != "5" || d.Options[4].Label != "Very many" {
		t.Errorf("amount_of_rivers = %+v", d)
	}
	if d := get("gui.autosave_interval"); d.ApplyMode != ApplyLive {
		t.Errorf("autosave_interval is %s", d.ApplyMode)
	}
	if d := get("difficulty.train_flip_reverse_allowed"); d.Default != "all" || d.Options[1].Value != "end of line only" {
		t.Errorf("train_flip_reverse_allowed = %+v", d)
	}

	// Time, in its own category.
	for _, id := range []string{"economy.timekeeping_units", "economy.minutes_per_calendar_year", "economy.day_length_factor", "game_time.time_in_minutes", "game_time.ticks_per_minute", "game_time.clock_offset"} {
		if d := get(id); d.Category != CategoryTime || d.ApplyMode != ApplyLive {
			t.Errorf("%s: category %s, mode %s", id, d.Category, d.ApplyMode)
		}
	}
	if d := get("economy.minutes_per_calendar_year"); !d.AllowZero || *d.Min != 12 || *d.Max != 10080 || d.Default != 12 {
		t.Errorf("minutes_per_calendar_year = %+v", d)
	}

	// Settings that became live in JGRPP.
	for _, id := range []string{
		"economy.allow_town_level_crossings", "vehicle.never_expire_vehicles", "construction.max_bridge_height", "construction.max_tunnel_length",
		"construction.command_pause_level", "script.script_max_opcode_till_suspend", "script.script_max_memory_megabytes", "economy.inflation",
		"economy.allow_town_roads", "vehicle.freight_trains", "vehicle.wagon_speed_limits", "construction.max_bridge_length",
		"construction.train_signal_side", "station.never_expire_airports", "economy.timekeeping_units", "economy.minutes_per_calendar_year",
		"economy.town_cargo_scale", "economy.industry_cargo_scale", "gui.autosave_interval",
	} {
		if d := get(id); d.ApplyMode != ApplyLive {
			t.Errorf("%s is %s, want live", id, d.ApplyMode)
		}
		if v, _ := Lookup(id); v.ApplyMode == ApplyLive && id != "gui.autosave_interval" && !strings.HasPrefix(id, "economy.t") {
			t.Logf("%s was already live in vanilla", id)
		}
	}
	// Still new-game only.
	for _, id := range []string{"game_creation.starting_year", "difficulty.max_loan", "vehicle.road_side", "vehicle.plane_speed", "economy.station_noise_level"} {
		if d := get(id); d.ApplyMode != ApplyNewGame {
			t.Errorf("%s is %s, want new_game_only", id, d.ApplyMode)
		}
	}
	for _, id := range []string{"construction.freeform_edges", "difficulty.line_reverse_mode", "economy.town_noise_population[3]"} {
		if _, ok := LookupFor(FlavorJGRPP, id); ok {
			t.Errorf("%s must not exist in JGRPP", id)
		}
	}
	// JGRPP only has three noise thresholds.
	for i := range 3 {
		if _, ok := LookupFor(FlavorJGRPP, fmt.Sprintf("economy.town_noise_population[%d]", i)); !ok {
			t.Errorf("town_noise_population[%d] is missing", i)
		}
	}
}

func TestJGRPPCategoryOrderOfTimeSettings(t *testing.T) {
	defs := CatalogFor(FlavorJGRPP)
	index := func(id string) int { return slices.Index(ids(defs), id) }
	// Live commands go out in catalog order: Wallclock must be set before the
	// minutes per year, which OpenTTD only accepts in Wallclock mode.
	if index("economy.timekeeping_units") > index("economy.minutes_per_calendar_year") {
		t.Error("economy.minutes_per_calendar_year comes before economy.timekeeping_units")
	}
	first := slices.IndexFunc(defs, func(d SettingDef) bool { return d.Category == CategoryTime })
	last := slices.IndexFunc(defs, func(d SettingDef) bool { return d.Category == CategoryDifficulty })
	world := slices.IndexFunc(defs, func(d SettingDef) bool { return d.Category == CategoryWorld })
	if !(world < first && first < last) {
		t.Errorf("category positions: world %d, time %d, difficulty %d", world, first, last)
	}
	var timeIDs []string
	for _, d := range defs {
		if d.Category == CategoryTime {
			timeIDs = append(timeIDs, d.ID)
		}
	}
	want := []string{"economy.timekeeping_units", "economy.minutes_per_calendar_year", "economy.day_length_factor", "game_time.time_in_minutes", "game_time.ticks_per_minute", "game_time.clock_offset"}
	if !slices.Equal(timeIDs, want) {
		t.Errorf("time settings = %v, want %v", timeIDs, want)
	}
}

func TestJGRPPSnapshotAndRoundTrip(t *testing.T) {
	configs := newJGRPPConfigs(t)
	s := ReadSnapshotFor(FlavorJGRPP, configs)
	if len(s.Values)+len(s.SecretsSet) != 338 {
		t.Errorf("snapshot covers %d settings", len(s.Values)+len(s.SecretsSet))
	}
	for id, want := range map[string]any{
		"network.server_name":                   "JGRPP Server",
		"game_creation.map_x":                   "7",
		"game_creation.map_y":                   "8",
		"game_creation.tree_placer":             "3", // absent: JGRPP's default
		"economy.day_length_factor":             1,
		"difficulty.vehicle_breakdowns":         "1",
		"difficulty.train_flip_reverse_allowed": "all",
		"misc.savegame_format":                  "",
	} {
		if s.Values[id] != want {
			t.Errorf("%s = %#v, want %#v", id, s.Values[id], want)
		}
	}
	if got := s.SecretsSet; !maps.Equal(got, map[string]bool{"network.server_password": false, "network.rcon_password": false, "network.settings_password": false}) {
		t.Errorf("SecretsSet = %v", got)
	}

	// Start from OpenTTD's defaults, so that every other value is a change.
	configs.Main, configs.Private, configs.Secrets = ini.New(), ini.New(), ini.New()
	patch := map[string]any{}
	for _, d := range CatalogFor(FlavorJGRPP) {
		patch[d.ID] = otherValue(d)
	}
	changes := mustApplyFor(t, FlavorJGRPP, configs, patch)
	if got := changeIDs(changes); !slices.Equal(got, ids(CatalogFor(FlavorJGRPP))) {
		t.Fatalf("changes are not complete and in catalog order: %v", got)
	}
	for _, c := range changes {
		if (c.RconCommand != "") != (c.Def.ApplyMode == ApplyLive) {
			t.Errorf("%s: mode %s with command %q", c.Def.ID, c.Def.ApplyMode, c.RconCommand)
		}
		for _, section := range c.Def.sections() {
			if got, ok := fileOf(configs, c.Def.File).Get(section, c.Def.Key); !ok || got != c.INIValue {
				t.Errorf("%s: [%s] holds %q, change says %q", c.Def.ID, section, got, c.INIValue)
			}
		}
	}

	reloaded := reloadConfigs(t, configs)
	snapshot := ReadSnapshotFor(FlavorJGRPP, reloaded)
	for _, d := range CatalogFor(FlavorJGRPP) {
		if d.Sensitive {
			if !snapshot.SecretsSet[d.ID] {
				t.Errorf("%s is not set", d.ID)
			}
		} else if snapshot.Values[d.ID] != patch[d.ID] {
			t.Errorf("%s = %#v, want %#v", d.ID, snapshot.Values[d.ID], patch[d.ID])
		}
	}
	if again := mustApplyFor(t, FlavorJGRPP, reloaded, patch); len(again) != 0 {
		t.Errorf("applying the same patch again changed %v", changeIDs(again))
	}
	// No password went to a file that is not secrets.cfg.
	for _, text := range []string{configs.Main.String(), configs.Private.String()} {
		if strings.Contains(text, "settings_password") {
			t.Errorf("settings password leaked:\n%s", text)
		}
	}
}

func TestJGRPPApplyModes(t *testing.T) {
	want := map[string]ApplyMode{
		"network.settings_password":         ApplyLive,
		"network.autoclean_unprotected":     ApplyLive,
		"network.max_auth_failures":         ApplyLive,
		"gui.autosave_realtime":             ApplyLive,
		"gui.max_num_lt_autosaves":          ApplyLive,
		"misc.savegame_format":              ApplyRestart,
		"game_creation.map_x":               ApplyNewGame,
		"game_creation.snow_line_height":    ApplyNewGame,
		"game_creation.build_public_roads":  ApplyNewGame,
		"economy.cargo_aging_rate":          ApplyNewGame,
		"vehicle.aircraft_range":            ApplyNewGame,
		"difficulty.max_reliability_floor":  ApplyLive,
		"station.catchment_increase":        ApplyLive,
		"pf.reroute_rv_on_layout_change":    ApplyLive,
		"order.nonstop_only":                ApplyLive,
		"linkgraph.aircraft_link_scale":     ApplyLive,
		"construction.map_edge_mode":        ApplyLive,
		"economy.infrastructure_sharing[0]": ApplyLive,
	}
	for id, mode := range want {
		if d, ok := LookupFor(FlavorJGRPP, id); !ok || d.ApplyMode != mode {
			t.Errorf("%s: apply mode %q (found %v), want %q", id, d.ApplyMode, ok, mode)
		}
	}
}

func TestGameTimeIsWrittenToGuiAndGameTime(t *testing.T) {
	ids := []string{"game_time.time_in_minutes", "game_time.ticks_per_minute", "game_time.clock_offset"}
	for _, id := range ids {
		d, ok := LookupFor(FlavorJGRPP, id)
		if !ok || d.Section != "game_time" || !slices.Equal(d.sections(), []string{"gui", "game_time"}) || d.File != FileMain || d.ApplyMode != ApplyLive {
			t.Errorf("%s = %+v", id, d)
		}
	}

	configs := newJGRPPConfigs(t)
	changes := mustApplyFor(t, FlavorJGRPP, configs, map[string]any{
		"game_time.time_in_minutes":  true,
		"game_time.ticks_per_minute": 100,
		"game_time.clock_offset":     90,
	})
	if len(changes) != 3 {
		t.Fatalf("changes = %v", changes)
	}
	// The live command names the [game_time] copy, the one of the running game.
	var commands []string
	for _, c := range changes {
		commands = append(commands, c.RconCommand)
	}
	if want := []string{"setting game_time.time_in_minutes true", "setting game_time.ticks_per_minute 100", "setting game_time.clock_offset 90"}; !slices.Equal(commands, want) {
		t.Errorf("commands = %q, want %q", commands, want)
	}
	// The files hold both copies, which a new game takes from [gui].
	for _, section := range []string{"gui", "game_time"} {
		for key, want := range map[string]string{"time_in_minutes": "true", "ticks_per_minute": "100", "clock_offset": "90"} {
			if got, ok := configs.Main.Get(section, key); !ok || got != want {
				t.Errorf("[%s] %s = %q, %v; want %q", section, key, got, ok, want)
			}
		}
	}
	snapshot := ReadSnapshotFor(FlavorJGRPP, reloadConfigs(t, configs))
	if snapshot.Values["game_time.time_in_minutes"] != true || snapshot.Values["game_time.ticks_per_minute"] != 100 || snapshot.Values["game_time.clock_offset"] != 90 {
		t.Errorf("snapshot = %v", snapshot.Values)
	}
	if again := mustApplyFor(t, FlavorJGRPP, configs, map[string]any{"game_time.ticks_per_minute": 100, "game_time.clock_offset": 90}); len(again) != 0 {
		t.Errorf("same values changed %v", changeIDs(again))
	}

	// An unrelated setting does not touch them.
	mustApplyFor(t, FlavorJGRPP, configs, map[string]any{"gui.max_num_autosaves": 3})
	wantValue := func(section, key, want string) {
		t.Helper()
		if got, _ := configs.Main.Get(section, key); got != want {
			t.Errorf("[%s] %s = %q, want %q", section, key, got, want)
		}
	}
	wantValue("gui", "ticks_per_minute", "100")
	wantValue("game_time", "ticks_per_minute", "100")

	// Vanilla has no such settings.
	if _, ok := Lookup("game_time.ticks_per_minute"); ok {
		t.Error("vanilla has game_time.ticks_per_minute")
	}
	for _, bad := range []map[string]any{
		{"game_time.ticks_per_minute": 0}, {"game_time.ticks_per_minute": 8193}, {"game_time.clock_offset": 1440},
		{"game_time.clock_offset": -1}, {"game_time.time_in_minutes": "true"},
	} {
		before := contents(configs)
		if _, err := ApplyPatchFor(FlavorJGRPP, configs, bad); !errors.Is(err, ErrInvalidSetting) || contents(configs) != before {
			t.Errorf("%v: err = %v", bad, err)
		}
	}
}

func TestGameTimeReadPriority(t *testing.T) {
	const id = "game_time.ticks_per_minute"
	read := func(configs *ini.ServerConfigs) any { return ReadSnapshotFor(FlavorJGRPP, configs).Values[id] }

	configs := newJGRPPConfigs(t)
	if got := read(configs); got != 74 {
		t.Errorf("absent: %v, want the default 74", got)
	}
	setRaw(t, configs, "game_time", "ticks_per_minute", "200")
	if got := read(configs); got != 200 {
		t.Errorf("only [game_time]: %v, want 200", got)
	}
	setRaw(t, configs, "gui", "ticks_per_minute", "100")
	if got := read(configs); got != 100 {
		t.Errorf("[gui] and [game_time]: %v, want 100 from [gui]", got)
	}
}

func TestGameTimeChangeDetection(t *testing.T) {
	const id = "game_time.ticks_per_minute"
	apply := func(configs *ini.ServerConfigs, v int) int {
		return len(mustApplyFor(t, FlavorJGRPP, configs, map[string]any{id: v}))
	}
	get := func(configs *ini.ServerConfigs, section string) string {
		v, _ := configs.Main.Get(section, "ticks_per_minute")
		return v
	}

	// Both present and different: [gui] decides.
	configs := newJGRPPConfigs(t)
	setRaw(t, configs, "gui", "ticks_per_minute", "100")
	setRaw(t, configs, "game_time", "ticks_per_minute", "200")
	if n := apply(configs, 100); n != 0 {
		t.Errorf("value of [gui]: %d changes", n)
	}
	if n := apply(configs, 200); n != 1 {
		t.Errorf("value of [game_time] only: %d changes", n)
	}
	if get(configs, "gui") != "200" || get(configs, "game_time") != "200" {
		t.Errorf("[gui] = %q, [game_time] = %q", get(configs, "gui"), get(configs, "game_time"))
	}

	// Only [game_time]: it decides, and both get written on a change.
	configs = newJGRPPConfigs(t)
	setRaw(t, configs, "game_time", "ticks_per_minute", "200")
	if n := apply(configs, 200); n != 0 {
		t.Errorf("only [game_time], same value: %d changes", n)
	}
	if n := apply(configs, 74); n != 1 {
		t.Errorf("only [game_time], default: %d changes", n)
	}
	if get(configs, "gui") != "74" || get(configs, "game_time") != "74" {
		t.Errorf("[gui] = %q, [game_time] = %q", get(configs, "gui"), get(configs, "game_time"))
	}

	// Neither: the default is no change and writes nothing.
	configs = newJGRPPConfigs(t)
	before := contents(configs)
	if n := apply(configs, 74); n != 0 || contents(configs) != before {
		t.Errorf("default on a fresh file: %d changes", n)
	}
	if n := apply(configs, 75); n != 1 || get(configs, "gui") != "75" || get(configs, "game_time") != "75" {
		t.Errorf("75: %d changes, [gui] = %q, [game_time] = %q", n, get(configs, "gui"), get(configs, "game_time"))
	}

	// A value that cannot be read is replaced everywhere.
	configs = newJGRPPConfigs(t)
	setRaw(t, configs, "gui", "ticks_per_minute", "soon")
	if n := apply(configs, 74); n != 1 {
		t.Errorf("unreadable [gui]: %d changes", n)
	}
	if get(configs, "gui") != "74" || get(configs, "game_time") != "74" {
		t.Errorf("[gui] = %q, [game_time] = %q", get(configs, "gui"), get(configs, "game_time"))
	}
}

func TestEnumValuesWithSpaces(t *testing.T) {
	const id = "difficulty.train_flip_reverse_allowed"
	configs := newJGRPPConfigs(t)
	changes := mustApplyFor(t, FlavorJGRPP, configs, map[string]any{id: "end of line only"})
	if len(changes) != 1 {
		t.Fatalf("changes = %v", changes)
	}
	c := changes[0]
	// The console needs quotes; the configuration file does not: OpenTTD keeps the
	// rest of the line, and compares the whole of it with the name of the value.
	if c.RconCommand != `setting difficulty.train_flip_reverse_allowed "end of line only"` || c.INIValue != "end of line only" {
		t.Errorf("command %q, file value %q", c.RconCommand, c.INIValue)
	}
	if !strings.Contains(configs.Main.String(), "\ntrain_flip_reverse_allowed = end of line only\n") {
		t.Errorf("openttd.cfg:\n%s", configs.Main)
	}
	reloaded := reloadConfigs(t, configs)
	if got := ReadSnapshotFor(FlavorJGRPP, reloaded).Values[id]; got != "end of line only" {
		t.Errorf("reloaded value = %#v", got)
	}
	if again := mustApplyFor(t, FlavorJGRPP, reloaded, map[string]any{id: "end of line only"}); len(again) != 0 {
		t.Errorf("same value changed %v", changeIDs(again))
	}

	for value, wantCommand := range map[string]string{
		"none": "setting difficulty.train_flip_reverse_allowed none",
		"all":  "setting difficulty.train_flip_reverse_allowed all",
	} {
		changes := mustApplyFor(t, FlavorJGRPP, configs, map[string]any{id: value})
		if len(changes) != 1 || changes[0].RconCommand != wantCommand || changes[0].INIValue != value {
			t.Errorf("%s: changes = %v", value, changes)
		}
	}

	// How such a value is read back: quoted, by position, and not at all.
	d, _ := LookupFor(FlavorJGRPP, id)
	for raw, want := range map[string]any{
		"end of line only":    "end of line only",
		`"end of line only"`:  "end of line only",
		"all":                 "all",
		"0":                   "all",
		"1":                   "end of line only",
		"2":                   "none",
		"3":                   "all", // no such position: the default
		"End of line only":    "all", // OpenTTD compares names exactly
		"end of  line only":   "all",
		"end of line only  x": "all",
		"unknown":             "all",
		`"end of line only`:   "end of line only", // OpenTTD removes a quote at the start and one at the end, if any
	} {
		configs := newJGRPPConfigs(t)
		setRaw(t, configs, d.Section, d.Key, raw)
		if got := ReadSnapshotFor(FlavorJGRPP, configs).Values[id]; got != want {
			t.Errorf("%s = %q: got %#v, want %#v", id, raw, got, want)
		}
	}

	// consoleCommand quotes any blank, and only for enums.
	spaced := SettingDef{ID: "a.b", Type: TypeEnum}
	for value, want := range map[string]string{"x": "setting a.b x", "x y": `setting a.b "x y"`, "x\ty": "setting a.b \"x\ty\"", "-2": "setting a.b -2"} {
		if got := consoleCommand(spaced, value); got != want {
			t.Errorf("consoleCommand(%q) = %q, want %q", value, got, want)
		}
	}
	for _, value := range []any{"nope", "End of line only", "end of line", "", "1", 1} {
		if _, err := ApplyPatchFor(FlavorJGRPP, newJGRPPConfigs(t), map[string]any{id: value}); !errors.Is(err, ErrInvalidSetting) {
			t.Errorf("%#v: err = %v, want ErrInvalidSetting", value, err)
		}
	}
}

func TestNonContiguousAndNegativeEnums(t *testing.T) {
	type tc struct {
		id, value string
		command   string
	}
	for _, tt := range []tc{
		{"difficulty.vehicle_breakdowns", "64", "setting difficulty.vehicle_breakdowns 64"},
		{"difficulty.vehicle_breakdowns", "0", "setting difficulty.vehicle_breakdowns 0"},
		{"difficulty.vehicle_breakdowns", "2", "setting difficulty.vehicle_breakdowns 2"},
		{"economy.town_growth_rate", "-2", "setting economy.town_growth_rate -2"},
		{"economy.town_growth_rate", "-1", "setting economy.town_growth_rate -1"},
		{"economy.town_growth_rate", "4", "setting economy.town_growth_rate 4"},
		{"linkgraph.distribution_pax", "20", "setting linkgraph.distribution_pax 20"},
		{"linkgraph.distribution_mail", "21", "setting linkgraph.distribution_mail 21"},
		{"linkgraph.distribution_armoured", "2", "setting linkgraph.distribution_armoured 2"},
		{"linkgraph.distribution_default", "20", "setting linkgraph.distribution_default 20"},
		{"linkgraph.distribution_default", "21", "setting linkgraph.distribution_default 21"},
		{"difficulty.reliability_decay_speed", "-5", "setting difficulty.reliability_decay_speed -5"},
	} {
		configs := newJGRPPConfigs(t)
		changes, err := ApplyPatchFor(FlavorJGRPP, configs, map[string]any{tt.id: tt.value})
		if err != nil || len(changes) != 1 {
			t.Errorf("%s = %s: changes %v, error %v", tt.id, tt.value, changes, err)
			continue
		}
		if changes[0].RconCommand != tt.command || changes[0].INIValue != tt.value {
			t.Errorf("%s = %s: command %q, file value %q", tt.id, tt.value, changes[0].RconCommand, changes[0].INIValue)
		}
		if got := ReadSnapshotFor(FlavorJGRPP, reloadConfigs(t, configs)).Values[tt.id]; got != tt.value {
			t.Errorf("%s = %s: read back %#v", tt.id, tt.value, got)
		}
	}

	// Values are never mistaken for positions: 1 is Reduced, not the second option.
	for _, tt := range []struct {
		id, raw string
		want    any
	}{
		{"difficulty.vehicle_breakdowns", "1", "1"},
		{"difficulty.vehicle_breakdowns", "64", "64"},
		{"difficulty.vehicle_breakdowns", "3", "1"}, // not a value: the default
		{"difficulty.vehicle_breakdowns", "65", "1"},
		{"difficulty.vehicle_breakdowns", "-1", "1"},
		{"economy.town_growth_rate", "-2", "-2"},
		{"economy.town_growth_rate", "-3", "2"},
		{"economy.town_growth_rate", "0", "0"},
		{"economy.town_growth_rate", "5", "2"},
		{"linkgraph.distribution_pax", "3", "0"},
		{"linkgraph.distribution_pax", "20", "20"},
		{"linkgraph.distribution_default", "2", "0"}, // Symmetric is not offered for other cargo
		{"linkgraph.distribution_default", "21", "21"},
	} {
		configs := newJGRPPConfigs(t)
		setRaw(t, configs, strings.SplitN(tt.id, ".", 2)[0], strings.SplitN(tt.id, ".", 2)[1], tt.raw)
		if got := ReadSnapshotFor(FlavorJGRPP, configs).Values[tt.id]; got != tt.want {
			t.Errorf("%s = %s: got %#v, want %#v", tt.id, tt.raw, got, tt.want)
		}
	}

	for _, tt := range []struct{ id, value string }{
		{"difficulty.vehicle_breakdowns", "3"},
		{"difficulty.vehicle_breakdowns", "-1"},
		{"difficulty.vehicle_breakdowns", "63"},
		{"economy.town_growth_rate", "-3"},
		{"economy.town_growth_rate", "5"},
		{"linkgraph.distribution_default", "2"},
		{"linkgraph.distribution_pax", "22"},
		{"difficulty.reliability_decay_speed", "6"},
		{"difficulty.reliability_decay_speed", "-6"},
	} {
		if _, err := ApplyPatchFor(FlavorJGRPP, newJGRPPConfigs(t), map[string]any{tt.id: tt.value}); !errors.Is(err, ErrInvalidSetting) {
			t.Errorf("%s = %s: err = %v, want ErrInvalidSetting", tt.id, tt.value, err)
		}
	}
	if _, err := ApplyPatchFor(FlavorJGRPP, newJGRPPConfigs(t), map[string]any{"economy.town_growth_rate": -2}); !errors.Is(err, ErrInvalidSetting) {
		t.Errorf("a number for an enum: err = %v, want ErrInvalidSetting", err)
	}

	// Vanilla has none of these values.
	for _, tt := range []struct{ id, value string }{
		{"difficulty.vehicle_breakdowns", "64"}, {"economy.town_growth_rate", "-1"}, {"linkgraph.distribution_pax", "20"},
		{"game_creation.tree_placer", "3"}, {"game_creation.amount_of_rivers", "4"}, {"game_creation.map_x", "13"},
	} {
		if _, err := ApplyPatch(newConfigs(t), map[string]any{tt.id: tt.value}); !errors.Is(err, ErrInvalidSetting) {
			t.Errorf("vanilla %s = %s: err = %v, want ErrInvalidSetting", tt.id, tt.value, err)
		}
	}
}

func TestJGRPPMapSizes(t *testing.T) {
	apply := func(x, y string) error {
		configs := newJGRPPConfigs(t)
		before := contents(configs)
		_, err := ApplyPatchFor(FlavorJGRPP, configs, map[string]any{"game_creation.map_x": x, "game_creation.map_y": y})
		if err != nil && contents(configs) != before {
			t.Errorf("%s x %s: configs were modified", x, y)
		}
		return err
	}
	for _, size := range [][2]string{{"6", "6"}, {"12", "12"}, {"14", "14"}, {"20", "8"}, {"8", "20"}, {"13", "15"}, {"6", "20"}, {"15", "13"}} {
		if err := apply(size[0], size[1]); err != nil {
			t.Errorf("%s x %s: %v", size[0], size[1], err)
		}
	}
	for _, size := range [][2]string{{"15", "14"}, {"14", "15"}, {"20", "9"}, {"20", "20"}, {"19", "10"}} {
		err := apply(size[0], size[1])
		if !errors.Is(err, ErrInvalidSetting) || !strings.Contains(err.Error(), "game_creation.map_x") || !strings.Contains(err.Error(), "game_creation.map_y") {
			t.Errorf("%s x %s: err = %v, want ErrInvalidSetting naming both sizes", size[0], size[1], err)
		}
	}
	for _, size := range [][2]string{{"21", "6"}, {"5", "8"}, {"8", "21"}} {
		if err := apply(size[0], size[1]); !errors.Is(err, ErrInvalidSetting) {
			t.Errorf("%s x %s: err = %v, want ErrInvalidSetting", size[0], size[1], err)
		}
	}

	// The side that is not in the patch is the stored one.
	configs := newJGRPPConfigs(t) // 7 x 8
	if _, err := ApplyPatchFor(FlavorJGRPP, configs, map[string]any{"game_creation.map_x": "20"}); err != nil {
		t.Errorf("20 x 8: %v", err)
	}
	if _, err := ApplyPatchFor(FlavorJGRPP, configs, map[string]any{"game_creation.map_y": "9"}); !errors.Is(err, ErrInvalidSetting) {
		t.Errorf("20 x 9: err = %v", err)
	}
	if _, err := ApplyPatchFor(FlavorJGRPP, configs, map[string]any{"game_creation.map_y": "8"}); err != nil {
		t.Errorf("20 x 8 again: %v", err)
	}
	if got := ReadSnapshotFor(FlavorJGRPP, configs).Values; got["game_creation.map_x"] != "20" || got["game_creation.map_y"] != "8" {
		t.Errorf("sizes = %v x %v", got["game_creation.map_x"], got["game_creation.map_y"])
	}

	// A default side counts too: only 8 is allowed next to 20 when nothing is stored.
	fresh := &ini.ServerConfigs{Main: ini.New(), Private: ini.New(), Secrets: ini.New()}
	if _, err := ApplyPatchFor(FlavorJGRPP, fresh, map[string]any{"game_creation.map_x": "20"}); err != nil {
		t.Errorf("20 x default 8: %v", err)
	}
	if _, err := ApplyPatchFor(FlavorJGRPP, fresh, map[string]any{"game_creation.map_x": "20", "game_creation.map_y": "9"}); !errors.Is(err, ErrInvalidSetting) {
		t.Errorf("20 x 9: err = %v", err)
	}

	// Other changes are not held back by a map that was already too large.
	over := newJGRPPConfigs(t)
	setRaw(t, over, "game_creation", "map_x", "20")
	setRaw(t, over, "game_creation", "map_y", "20")
	if changes, err := ApplyPatchFor(FlavorJGRPP, over, map[string]any{"network.max_clients": 30}); err != nil || len(changes) != 1 {
		t.Errorf("unrelated change: %v, %v", changes, err)
	}

	// Vanilla keeps its own limits and no sum rule.
	for _, v := range []string{"6", "12"} {
		if _, err := ApplyPatch(newConfigs(t), map[string]any{"game_creation.map_x": v, "game_creation.map_y": "12"}); err != nil {
			t.Errorf("vanilla %s x 12: %v", v, err)
		}
	}
	for _, v := range []string{"5", "13", "20"} {
		if _, err := ApplyPatch(newConfigs(t), map[string]any{"game_creation.map_x": v}); !errors.Is(err, ErrInvalidSetting) {
			t.Errorf("vanilla map_x = %s: err = %v", v, err)
		}
	}
}

func TestJGRPPMinutesPerCalendarYear(t *testing.T) {
	const id = "economy.minutes_per_calendar_year"
	wallclock := func() *ini.ServerConfigs {
		configs := newJGRPPConfigs(t)
		mustApplyFor(t, FlavorJGRPP, configs, map[string]any{"economy.timekeeping_units": "1"})
		return configs
	}
	// 0 freezes the calendar; 12 and more are real lengths. 1 to 11 would be
	// changed by OpenTTD (1 becomes 12, 2 to 11 become 0), so they are refused.
	for _, v := range []int{0, 12, 13, 30, 100, 10080} {
		configs := wallclock()
		changes, err := ApplyPatchFor(FlavorJGRPP, configs, map[string]any{id: v})
		wantChanges := 1
		if v == 12 {
			wantChanges = 0 // the default
		}
		if err != nil || len(changes) != wantChanges {
			t.Errorf("%d: changes %v, error %v", v, changes, err)
			continue
		}
		if wantChanges == 1 && (changes[0].RconCommand != fmt.Sprintf("setting %s %d", id, v) || changes[0].INIValue != strconv.Itoa(v)) {
			t.Errorf("%d: %+v", v, changes[0])
		}
	}
	for _, v := range []int{1, 2, 5, 11, 10081, -1} {
		if _, err := ApplyPatchFor(FlavorJGRPP, wallclock(), map[string]any{id: v}); !errors.Is(err, ErrInvalidSetting) || !strings.Contains(err.Error(), "0 or between 12 and 10080") {
			t.Errorf("%d: err = %v, want ErrInvalidSetting", v, err)
		}
	}
	// JSON numbers, as the API gets them.
	if _, err := ApplyPatchFor(FlavorJGRPP, wallclock(), map[string]any{id: float64(0)}); err != nil {
		t.Errorf("0 as float64: %v", err)
	}
	if _, err := ApplyPatchFor(FlavorJGRPP, wallclock(), map[string]any{id: json.Number("7")}); !errors.Is(err, ErrInvalidSetting) {
		t.Errorf("7 as json.Number: %v", err)
	}

	// Only Wallclock timekeeping allows anything but 12, in the same patch or stored.
	calendar := newJGRPPConfigs(t)
	for _, v := range []int{0, 13} {
		if _, err := ApplyPatchFor(FlavorJGRPP, calendar, map[string]any{id: v}); !errors.Is(err, ErrInvalidSetting) {
			t.Errorf("calendar, %d: err = %v", v, err)
		}
	}
	if _, err := ApplyPatchFor(FlavorJGRPP, calendar, map[string]any{id: 12}); err != nil {
		t.Errorf("calendar, 12: %v", err)
	}
	changes := mustApplyFor(t, FlavorJGRPP, newJGRPPConfigs(t), map[string]any{"economy.minutes_per_calendar_year": 60, "economy.timekeeping_units": "1"})
	if got := []string{changes[0].RconCommand, changes[1].RconCommand}; !slices.Equal(got, []string{"setting economy.timekeeping_units 1", "setting economy.minutes_per_calendar_year 60"}) {
		t.Errorf("commands = %q: Wallclock must come first", got)
	}
	if _, err := ApplyPatchFor(FlavorJGRPP, wallclock(), map[string]any{"economy.timekeeping_units": "0", "economy.minutes_per_calendar_year": 60}); !errors.Is(err, ErrInvalidSetting) {
		t.Errorf("calendar and 60 together: %v", err)
	}

	// Vanilla still accepts the whole range 0 to 10080 and is still new game only.
	d, _ := Lookup(id)
	if *d.Min != 0 || *d.Max != 10080 || d.AllowZero || d.ApplyMode != ApplyNewGame {
		t.Errorf("vanilla %s = %+v", id, d)
	}
}

func TestJGRPPSavegameFormat(t *testing.T) {
	const id = "misc.savegame_format"
	d, ok := LookupFor(FlavorJGRPP, id)
	if !ok || d.Section != "misc" || d.Key != "savegame_format" || d.File != FileMain || !d.JGRPPOnly || d.Category != CategoryAutosave || d.Default != "" || !d.literal {
		t.Fatalf("%s = %+v", id, d)
	}
	// The console command "setting" does not search the [misc] table (see
	// _generic_setting_tables), so the setting can only be changed on disk.
	if d.ApplyMode != ApplyRestart {
		t.Errorf("apply mode = %s, want %s", d.ApplyMode, ApplyRestart)
	}
	var values []string
	for _, o := range d.Options {
		values = append(values, o.Value)
	}
	if want := []string{"", "zstd", "lzma", "zlib", "lzo", "none"}; !slices.Equal(values, want) {
		t.Errorf("options = %q, want %q", values, want)
	}
	if _, ok := Lookup(id); ok {
		t.Error("vanilla has misc.savegame_format")
	}

	configs := newJGRPPConfigs(t)
	before := contents(configs)
	if changes := mustApplyFor(t, FlavorJGRPP, configs, map[string]any{id: ""}); len(changes) != 0 || contents(configs) != before {
		t.Errorf("the default is a change: %v", changes)
	}
	changes := mustApplyFor(t, FlavorJGRPP, configs, map[string]any{id: "zstd"})
	if len(changes) != 1 || changes[0].INIValue != "zstd" || changes[0].RconCommand != "" {
		t.Fatalf("changes = %+v", changes)
	}
	if !strings.Contains(configs.Main.String(), "\n[misc]\nsavegame_format = zstd\n") {
		t.Errorf("openttd.cfg:\n%s", configs.Main)
	}
	if got := ReadSnapshotFor(FlavorJGRPP, reloadConfigs(t, configs)).Values[id]; got != "zstd" {
		t.Errorf("read back %#v", got)
	}

	// Back to the default: an explicit empty string, not a key without value,
	// which OpenTTD reads as "not set".
	changes = mustApplyFor(t, FlavorJGRPP, configs, map[string]any{id: ""})
	if len(changes) != 1 || changes[0].INIValue != `""` || changes[0].RconCommand != "" {
		t.Fatalf("changes = %+v", changes)
	}
	if got, _ := configs.Main.Get("misc", "savegame_format"); got != `""` {
		t.Errorf("file holds %q", got)
	}
	reloaded := reloadConfigs(t, configs)
	if got := ReadSnapshotFor(FlavorJGRPP, reloaded).Values[id]; got != "" {
		t.Errorf("read back %#v", got)
	}
	if again := mustApplyFor(t, FlavorJGRPP, reloaded, map[string]any{id: ""}); len(again) != 0 {
		t.Errorf("default again: %v", again)
	}

	// The value is text for OpenTTD: a number is no position, and a level makes it
	// something else than any option.
	for raw, want := range map[string]any{"zlib": "zlib", "lzo": "lzo", "none": "none", "0": "", "1": "", "5": "", "zlib:6": "", "ZSTD": "", "gzip": ""} {
		configs := newJGRPPConfigs(t)
		setRaw(t, configs, "misc", "savegame_format", raw)
		if got := ReadSnapshotFor(FlavorJGRPP, configs).Values[id]; got != want {
			t.Errorf("savegame_format = %q: got %#v, want %#v", raw, got, want)
		}
	}
	for _, bad := range []any{"gzip", "zstd:3", "ZSTD", "zlib ", 1, true} {
		if _, err := ApplyPatchFor(FlavorJGRPP, newJGRPPConfigs(t), map[string]any{id: bad}); !errors.Is(err, ErrInvalidSetting) {
			t.Errorf("%#v: err = %v, want ErrInvalidSetting", bad, err)
		}
	}
}

func TestJGRPPSecretSettings(t *testing.T) {
	d, ok := LookupFor(FlavorJGRPP, "network.settings_password")
	if !ok || d.File != FileSecrets || !d.Sensitive || d.Type != TypePassword || d.MaxBytes != 32 || !d.JGRPPOnly {
		t.Fatalf("settings_password = %+v", d)
	}
	configs := newJGRPPConfigs(t)
	const secret = `s3ttings "pw"`
	changes := mustApplyFor(t, FlavorJGRPP, configs, map[string]any{"network.settings_password": secret})
	if len(changes) != 1 || changes[0].RconCommand != `setting network.settings_password "s3ttings \"pw\""` || changes[0].INIValue != secret {
		t.Fatalf("changes = %+v", changes)
	}
	if got, _ := configs.Secrets.Get("network", "settings_password"); ini.Unquote(got) != secret {
		t.Errorf("secrets.cfg holds %q", got)
	}
	for _, text := range []string{configs.Main.String(), configs.Private.String()} {
		if strings.Contains(text, "s3ttings") {
			t.Error("the password is in a file that is not secrets.cfg")
		}
	}
	snapshot := ReadSnapshotFor(FlavorJGRPP, configs)
	data, _ := json.Marshal(snapshot)
	if !snapshot.SecretsSet["network.settings_password"] || strings.Contains(string(data), "s3ttings") {
		t.Errorf("snapshot = %s", data)
	}
	if text := fmt.Sprintf("%v %s", changes[0], changes); strings.Contains(text, "s3ttings") || !strings.Contains(text, "[redacted]") {
		t.Errorf("not redacted: %s", text)
	}
	changes = mustApplyFor(t, FlavorJGRPP, configs, map[string]any{"network.settings_password": ""})
	if len(changes) != 1 || !changes[0].Cleared || changes[0].RconCommand != "setting network.settings_password *" {
		t.Errorf("clearing: %+v", changes)
	}
	for _, bad := range []string{"*", strings.Repeat("p", 33), "p\nq", `back\`} {
		if _, err := ApplyPatchFor(FlavorJGRPP, configs, map[string]any{"network.settings_password": bad}); !errors.Is(err, ErrInvalidSetting) {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
	// Vanilla does not know it.
	if _, err := ApplyPatch(newConfigs(t), map[string]any{"network.settings_password": "x"}); !errors.Is(err, ErrInvalidSetting) {
		t.Errorf("vanilla: err = %v", err)
	}
}

func TestJGRPPResultsAreCopies(t *testing.T) {
	before, err := json.Marshal([]any{CategoriesFor(FlavorJGRPP), CatalogFor(FlavorJGRPP)})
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
		if len(d.iniSections) > 0 {
			d.iniSections[0] = "x"
		}
	}
	CategoriesFor(FlavorJGRPP)[0].ID = "x"
	defs := CatalogFor(FlavorJGRPP)
	for _, d := range defs {
		mutate(d)
	}
	defs[0].ID = "x"
	for _, id := range []string{"game_time.ticks_per_minute", "game_creation.map_x", "economy.town_growth_rate", "linkgraph.distribution_pax"} {
		d, _ := LookupFor(FlavorJGRPP, id)
		mutate(d)
	}
	changes := mustApplyFor(t, FlavorJGRPP, newJGRPPConfigs(t), map[string]any{"game_time.ticks_per_minute": 100, "linkgraph.distribution_pax": "20", "difficulty.max_loan": 10000})
	for _, c := range changes {
		mutate(c.Def)
	}
	after, err := json.Marshal([]any{CategoriesFor(FlavorJGRPP), CatalogFor(FlavorJGRPP)})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("modifying returned values changed the catalog")
	}
	for _, d := range CatalogFor(FlavorJGRPP) {
		if len(d.iniSections) > 0 && d.iniSections[0] != "gui" {
			t.Errorf("%s: sections were modified: %v", d.ID, d.iniSections)
		}
	}
	// The vanilla catalog is not derived from by reference.
	if d, _ := Lookup("economy.town_growth_rate"); len(d.Options) != 5 {
		t.Errorf("vanilla town_growth_rate has %d options", len(d.Options))
	}
	if d, _ := Lookup("game_creation.map_x"); len(d.Options) != 7 {
		t.Errorf("vanilla map_x has %d options", len(d.Options))
	}
}

func TestJGRPPJSONShape(t *testing.T) {
	d, _ := LookupFor(FlavorJGRPP, "game_time.ticks_per_minute")
	data, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"id":"game_time.ticks_per_minute"`, `"jgrppOnly":true`, `"category":"time"`, `"applyMode":"live"`, `"default":74`, `"min":1`, `"max":8192`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("JSON lacks %s: %s", want, data)
		}
	}
	if strings.Contains(string(data), "gui") {
		t.Errorf("JSON exposes the sections of the file: %s", data)
	}
	d, _ = LookupFor(FlavorJGRPP, "network.max_clients")
	if data, _ := json.Marshal(d); strings.Contains(string(data), "jgrppOnly") {
		t.Errorf("a vanilla setting says it is JGRPP's: %s", data)
	}
}

func TestJGRPPSecretsInRawConfigs(t *testing.T) {
	current := newJGRPPConfigs(t)
	main := current.Main.String()
	for _, key := range []string{"settings_password", "default_company_pass", "company_password_storage_token", "company_password_storage_secret"} {
		for name, tt := range map[string]struct {
			file    ConfigFile
			content string
		}{
			"openttd.cfg":          {FileMain, strings.Replace(main, "[network]\n", "[network]\n"+key+" = LEAKED\n", 1)},
			"openttd.cfg quoted":   {FileMain, main + "\n[network]\n\"" + key + "\" LEAKED\n"},
			"private.cfg":          {FilePrivate, "[network]\n" + key + " = LEAKED\n" + current.Private.String()},
			"private.cfg list":     {FilePrivate, current.Private.String() + "\n[bans]\n  " + key + "=LEAKED\n"},
			"openttd.cfg no space": {FileMain, main + "\n[misc]\n" + key + "=LEAKED\n"},
		} {
			f, err := ValidateRawINI(tt.file, tt.content, current)
			if !errors.Is(err, ErrForbiddenConfig) || f != nil {
				t.Errorf("%s in %s: error = %v, want ErrForbiddenConfig", key, name, err)
				continue
			}
			if strings.Contains(err.Error(), "LEAKED") {
				t.Errorf("%s in %s: error discloses the value: %v", key, name, err)
			}
		}
		// An empty value is no secret.
		if _, err := ValidateRawINI(FileMain, main+"\n[network]\n"+key+" =\n", current); err != nil {
			t.Errorf("empty %s: %v", key, err)
		}
	}
	for _, key := range secretKeys {
		if !slices.Contains([]string{
			"server_password", "rcon_password", "admin_password", "client_secret_key", "server_invite_code_secret",
			"settings_password", "default_company_pass", "company_password_storage_token", "company_password_storage_secret",
		}, key) {
			t.Errorf("unexpected secret key %s", key)
		}
	}
	if len(secretKeys) != 9 {
		t.Errorf("%d secret keys, want 9", len(secretKeys))
	}

	// What JGRPP writes for time and keys is fine.
	edited := main + "\n[game_time]\nticks_per_minute = 80\n\n[gui]\nticks_per_minute = 80\n"
	if _, err := ValidateRawINI(FileMain, edited, current); err != nil {
		t.Errorf("game_time and gui sections: %v", err)
	}
	private := current.Private.String() + "\n[settings_authorized_keys]\nSOME PUBLIC KEY\n"
	if f, err := ValidateRawINI(FilePrivate, private, current); err != nil || !slices.Equal(f.RawLines("settings_authorized_keys"), []string{"SOME PUBLIC KEY"}) {
		t.Errorf("settings_authorized_keys: %v", err)
	}
}
