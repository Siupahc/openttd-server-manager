package settings

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"openttd-server-manager/internal/openttd/versions"
)

// releasesFile holds what the supported releases report about their settings.
// TestReleases (releases_integration_test.go) measures it on the real binaries.
// Its tab separated lines are
//
//	releases <flavor> <version> ...       oldest first
//	<id> <first> <last> <min> <max> <default> <console>
//
// where <first> and <last> are the releases the line applies to, and everything
// in between. "-" stands for something the release does not report. <min> starts
// with "0|" if 0 is allowed in addition to the range. <console> tells whether a
// running network game accepts or refuses a new value. Settings that are not in
// the catalog only have the first three columns.
const releasesFile = "testdata/releases.tsv"

const (
	consoleAccepts = "accepted"
	consoleRefuses = "refused"
	notReported    = "-"

	idMapHeightLimit = "construction.map_height_limit"
)

// fact is what a range of releases reports about a setting.
type fact struct {
	id, first, last string
	min, max, def   string
	zeroIsSpecial   bool
	console         string
}

func (f fact) line() string {
	if f.console == "" {
		return strings.Join([]string{f.id, f.first, f.last}, "\t")
	}
	lo := f.min
	if f.zeroIsSpecial {
		lo = "0|" + lo
	}
	return strings.Join([]string{f.id, f.first, f.last, lo, f.max, f.def, f.console}, "\t")
}

// releaseFacts is the content of releasesFile.
type releaseFacts struct {
	releases map[Flavor][]string
	facts    []fact
}

func readReleases(t *testing.T) releaseFacts {
	t.Helper()
	file, err := os.Open(filepath.FromSlash(releasesFile))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	r := releaseFacts{releases: map[Flavor][]string{}}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		fields := strings.Split(line, "\t")
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case fields[0] == "releases" && len(fields) > 2:
			r.releases[Flavor(fields[1])] = fields[2:]
		case len(fields) == 3:
			r.facts = append(r.facts, fact{id: fields[0], first: fields[1], last: fields[2]})
		case len(fields) == 7:
			f := fact{id: fields[0], first: fields[1], last: fields[2], max: fields[4], def: fields[5], console: fields[6]}
			f.min, f.zeroIsSpecial = strings.CutPrefix(fields[3], "0|")
			r.facts = append(r.facts, f)
		default:
			t.Fatalf("%s: malformed line %q", releasesFile, line)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return r
}

// of returns the facts about one release by setting ID.
func (r releaseFacts) of(t *testing.T, version string) map[string]fact {
	t.Helper()
	facts := map[string]fact{}
	for _, f := range r.facts {
		if versions.FlavorOf(f.first) != versions.FlavorOf(version) ||
			versions.Compare(version, f.first) < 0 || versions.Compare(version, f.last) > 0 {
			continue
		}
		if _, dup := facts[f.id]; dup {
			t.Fatalf("%s: overlapping lines for %s in %s", releasesFile, f.id, version)
		}
		facts[f.id] = f
	}
	return facts
}

// supportedReleases returns the versions of all measured releases.
func supportedReleases(t *testing.T) []string {
	t.Helper()
	r := readReleases(t)
	return append(slices.Clone(r.releases[FlavorVanilla]), r.releases[FlavorJGRPP]...)
}

// ignoredByRunningGame are the settings of a new game that some releases let one
// change while a network game is running, without any effect on that game.
var ignoredByRunningGame = []string{
	"game_creation.map_x",
	"game_creation.map_y",
	"game_creation.starting_year",
	"game_creation.oil_refinery_limit",
	"game_creation.heightmap_rotation",
	"game_creation.water_borders",
	"game_creation.custom_town_number",
	"game_creation.custom_industry_number",
	"game_creation.custom_sea_level",
	"game_creation.min_river_length",
	"game_creation.river_route_random",
	"game_creation.tree_placer",
}

// defaultUnknown are the settings whose default is unknown for the releases that
// do not report any, which are the ones before 15.0-beta3 and JGRPP 0.67.0. The
// defaults of the others were taken from a server without configuration, but
// these have another value there: the first is set (see bareConfigs), and the
// default of the second makes the map generator choose a limit.
var defaultUnknown = []string{idTimekeepingUnits, idMapHeightLimit}

// clientSections are the sections of settings that only matter to the program of
// a player. The catalog has the few settings of [gui] that matter to a dedicated
// server.
var clientSections = []string{"gui", "locale", "client_locale", "music", "sound", "news_display", "company", "window", "debug", "currency"}

func isClientSetting(id string) bool {
	section, _, _ := strings.Cut(id, ".")
	return slices.Contains(clientSections, section) || strings.HasPrefix(id, "vehicle.servint_")
}

// notInCatalog are the settings of the releases that are deliberately not
// offered. Anything else a release reports must be in its catalog, so that a new
// release whose settings were not looked at fails the tests.
var notInCatalog = map[string]string{
	"network.admin_password":             "owned by the manager",
	"network.allow_insecure_admin_login": "owned by the manager",
	"network.server_admin_chat":          "owned by the manager",
	"network.server_admin_port":          "owned by the manager",
	"network.server_port":                "owned by the manager",

	"network.client_public_key":               "identity of the server",
	"network.client_secret_key":               "identity of the server",
	"network.server_invite_code":              "identity of the server",
	"network.server_invite_code_secret":       "identity of the server",
	"network.network_id":                      "identity of the server",
	"network.company_password_storage_secret": "identity of the server",
	"network.company_password_storage_token":  "identity of the server",

	"network.client_name":          "for clients",
	"network.connect_to_ip":        "for clients",
	"network.default_company_pass": "for clients",
	"network.last_joined":          "for clients",
	"network.participate_survey":   "for clients",
	"network.use_relay_service":    "for clients",

	"network.frame_freq": "developer setting of the network protocol",
	"network.sync_freq":  "developer setting of the network protocol",

	"game_creation.generation_seed":       "not read from configuration files",
	"game_creation.generation_unique_id":  "not read from configuration files",
	"game_creation.se_flat_world_height":  "for the scenario editor",
	"game_creation.water_border_presets":  "choice of the new game window that sets water_borders",
	"linkgraph.distribution_per_cargo[*]": "overrides per cargo that depend on the NewGRFs of a game",
}

// excluded reports whether the catalog of b deliberately lacks a setting.
func excluded(b Build, id string) bool {
	if _, ok := notInCatalog[id]; ok {
		return true
	}
	if b.Flavor() == FlavorJGRPP {
		return slices.Contains(jgrppRemoved, id)
	}
	// Vanilla only lets one change it in the scenario editor.
	return id == "game_creation.snow_line_height"
}

// checkFact returns how a catalog entry contradicts what a release reports.
func checkFact(b Build, d SettingDef, f fact) []string {
	var problems []string
	complain := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	hasRange := f.min != notReported && f.max != notReported
	wantDefault := func(want string) {
		if f.def != want && !(f.def == notReported && slices.Contains(defaultUnknown, d.ID)) {
			complain("default %v, the release has %s", d.Default, f.def)
		}
	}
	switch d.Type {
	case TypeBool:
		if f.min != "0" || f.max != "1" {
			complain("boolean, the release has %s to %s", f.min, f.max)
		}
		wantDefault(map[bool]string{false: "0", true: "1"}[d.Default.(bool)])
	case TypeInt:
		lo := strconv.Itoa(*d.Min)
		switch {
		case !hasRange:
			complain("integer, the release reports no range")
		case d.Step != nil:
			// 0 is special, and the smallest other value is one step.
			if !f.zeroIsSpecial || f.min != strconv.Itoa(*d.Step) || lo != "0" {
				complain("from %s in steps of %d, the release has %s", lo, *d.Step, f.min)
			}
		case d.ID == idMinutesPerCalendarYear && b.Flavor() == FlavorJGRPP:
			// The values 1 to 11 are not offered; see jgrppModified.
			if f.min != "0" || lo != "12" || !d.AllowZero {
				complain("minimum %s, the release has %s", lo, f.min)
			}
		default:
			if f.min != lo || d.AllowZero != (f.zeroIsSpecial && f.min != "0") {
				complain("minimum %s (zero %v), the release has %s (zero %v)", lo, d.AllowZero, f.min, f.zeroIsSpecial)
			}
		}
		if f.max != strconv.Itoa(*d.Max) {
			complain("maximum %d, the release has %s", *d.Max, f.max)
		}
		wantDefault(plain(d.Default))
	case TypeEnum:
		index := slices.IndexFunc(d.Options, func(o EnumOption) bool { return o.Value == d.Default })
		first, last, def, numeric := 0, len(d.Options)-1, strconv.Itoa(index), false
		if n, err := strconv.Atoi(d.Options[0].Value); err == nil { // the values are numbers
			first, last, def = n, n+len(d.Options)-1, d.Default.(string)
			numeric = true
		}
		if d.ID == "game_creation.town_name" {
			last = 255 // room for NewGRF town names
		}
		// JGRPP has no range to report if there are gaps between the values.
		gaps := d.ID == "difficulty.vehicle_breakdowns" || strings.HasPrefix(d.ID, "linkgraph.distribution_")
		for i, o := range d.Options {
			if numeric && !gaps && o.Value != strconv.Itoa(first+i) {
				complain("option %q, want %d", o.Value, first+i)
			}
		}
		if !(gaps && b.Flavor() == FlavorJGRPP) && (f.min != strconv.Itoa(first) || f.max != strconv.Itoa(last)) {
			complain("options %d to %d, the release has %s to %s", first, last, f.min, f.max)
		}
		wantDefault(def)
	default:
		if hasRange {
			complain("text, the release has a range of %s to %s", f.min, f.max)
		}
	}

	switch f.console {
	case consoleAccepts:
		if d.ApplyMode == ApplyNewGame && !slices.Contains(ignoredByRunningGame, d.ID) {
			complain("only for new games, the release accepts changes of a running game")
		}
		// Vanilla accepts a new autosave interval, but keeps using the old one.
		if d.ApplyMode == ApplyRestart && !(d.ID == "gui.autosave_interval" && b.Flavor() == FlavorVanilla) {
			complain("needs a restart, the release accepts changes of a running game")
		}
	case consoleRefuses:
		if d.ApplyMode != ApplyNewGame {
			complain("applied %s, the release refuses changes of a running game", d.ApplyMode)
		}
	default:
		complain("nothing is known about changes of a running game")
	}
	return problems
}

// TestCatalogMatchesReleases compares the catalog of every supported release
// with what that release reports: the settings it has, and their limits,
// defaults and apply modes.
func TestCatalogMatchesReleases(t *testing.T) {
	r := readReleases(t)
	for _, flavor := range []Flavor{FlavorVanilla, FlavorJGRPP} {
		list := r.releases[flavor]
		if len(list) == 0 {
			t.Fatalf("no %s releases", flavor)
		}
		if !slices.IsSortedFunc(list, versions.Compare) {
			t.Errorf("%s releases are not in order: %v", flavor, list)
		}
	}
	for _, version := range supportedReleases(t) {
		t.Run(version, func(t *testing.T) {
			b, facts, inCatalog := BuildOf(version), r.of(t, version), map[string]bool{}
			for _, d := range CatalogFor(b) {
				inCatalog[d.ID] = true
				if d.literal {
					continue // misc.savegame_format, which the console does not know
				}
				f, ok := facts[d.ID]
				if !ok {
					t.Errorf("%s does not exist in this release", d.ID)
					continue
				}
				for _, problem := range checkFact(b, d, f) {
					t.Errorf("%s: %s", d.ID, problem)
				}
			}
			for id := range facts {
				if inCatalog[id] == excluded(b, id) {
					t.Errorf("%s: in the catalog %v, deliberately left out %v", id, inCatalog[id], excluded(b, id))
				}
			}
		})
	}
}

// TestHistories checks that the histories only name settings of their lists and
// releases that exist.
func TestHistories(t *testing.T) {
	r := readReleases(t)
	for _, c := range []struct {
		flavor    Flavor
		defs      []SettingDef
		histories map[string]history
	}{{FlavorVanilla, catalog, vanillaHistory}, {FlavorJGRPP, catalogJGRPP, jgrppHistory}} {
		known := func(id, version string) {
			if i := slices.Index(r.releases[c.flavor], version); i < 1 {
				t.Errorf("%s: %q is not a supported %s release after the first", id, version, c.flavor)
			}
		}
		for id, h := range c.histories {
			if _, ok := find(c.defs, id); !ok {
				t.Errorf("%s is not a %s setting", id, c.flavor)
			}
			if h.since == "" && h.until == "" && len(h.earlier) == 0 {
				t.Errorf("%s: empty history", id)
			}
			if h.since != "" {
				known(id, h.since)
			}
			if h.until != "" {
				known(id, h.until)
			}
			for i, f := range h.earlier {
				known(id, f.before)
				if i > 0 && versions.Compare(f.before, h.earlier[i-1].before) >= 0 {
					t.Errorf("%s: earlier attributes are not listed newest first", id)
				}
			}
		}
	}
}

func TestBuildOf(t *testing.T) {
	tests := []struct {
		version string
		flavor  Flavor
		want    string
	}{
		{"15.3", FlavorVanilla, "15.3"},
		{"16.0-RC2", FlavorVanilla, "16.0-RC2"},
		{"16.0-m", FlavorVanilla, "16.0"},
		{"jgrpp-0.72.0-m", FlavorJGRPP, "jgrpp-0.72.0"},
		{"jgrpp-0.74.0", FlavorJGRPP, "jgrpp-0.74.0"},
		{"", FlavorVanilla, ""},
		{"20261219-master-g0123456789", FlavorVanilla, ""},
		{"jgrpp-nightly", FlavorJGRPP, ""},
	}
	for _, tt := range tests {
		if b := BuildOf(tt.version); b.Flavor() != tt.flavor || b.Version() != tt.want {
			t.Errorf("BuildOf(%q) = %s %q, want %s %q", tt.version, b.Flavor(), b.Version(), tt.flavor, tt.want)
		}
	}
	// Versions without a catalog of their own get the nearest one.
	same := func(a, b Build) bool { return slices.Equal(ids(CatalogFor(a)), ids(CatalogFor(b))) }
	if !same(BuildOf("99.1"), Newest(FlavorVanilla)) || !same(BuildOf("16.0"), Newest(FlavorVanilla)) {
		t.Error("a future release does not have the newest vanilla catalog")
	}
	if !same(BuildOf("jgrpp-9.0"), newestJGRPP) || !same(BuildOf("jgrpp-0.74.0"), newestJGRPP) {
		t.Error("a future JGRPP release does not have the newest catalog")
	}
	if !same(BuildOf("14.1"), BuildOf("15.0-beta1")) {
		t.Error("an unsupported old release does not have the oldest catalog")
	}
}

// TestCatalogsDiffer spells out what changed between releases, to catch
// mistakes in both the histories and the measured reference.
func TestCatalogsDiffer(t *testing.T) {
	has := func(version, id string) bool {
		_, ok := LookupFor(BuildOf(version), id)
		return ok
	}
	get := func(version, id string) SettingDef {
		t.Helper()
		d, ok := LookupFor(BuildOf(version), id)
		if !ok {
			t.Fatalf("%s does not have %s", version, id)
		}
		return d
	}
	for _, tt := range []struct {
		id              string
		without, within []string
	}{
		{"difficulty.line_reverse_mode", []string{"16.0-beta1", "16.0", "", "jgrpp-0.72.0", "jgrpp-0.74.0"}, []string{"15.0-beta1", "15.3", "jgrpp-0.65.4", "jgrpp-0.71.2"}},
		{"difficulty.train_flip_reverse_allowed", []string{"15.0-beta1", "15.3", "jgrpp-0.71.2"}, []string{"16.0-beta1", "16.0", "", "jgrpp-0.72.0"}},
		{"economy.place_houses", []string{"15.0-beta1"}, []string{"15.0-beta2", "15.3", "16.0", "jgrpp-0.65.4"}},
		{"network.autoclean_unprotected", []string{"15.0-beta1", "16.0"}, []string{"jgrpp-0.65.4", "jgrpp-0.74.0"}},
	} {
		for _, v := range tt.without {
			if has(v, tt.id) {
				t.Errorf("%q has %s", v, tt.id)
			}
		}
		for _, v := range tt.within {
			if !has(v, tt.id) {
				t.Errorf("%q lacks %s", v, tt.id)
			}
		}
	}

	if a, b := get("15.3", "vehicle.max_trains"), get("16.0", "vehicle.max_trains"); *a.Max != 5000 || *b.Max != 10000 {
		t.Errorf("max_trains: %d in 15.3, %d in 16.0", *a.Max, *b.Max)
	}
	if a, b := get("15.0", "game_creation.water_borders"), get("15.1", "game_creation.water_borders"); a.Default != 15 || b.Default != 16 {
		t.Errorf("water_borders: default %v in 15.0, %v in 15.1", a.Default, b.Default)
	}
	if a, b := get("jgrpp-0.71.0", "vehicle.never_expire_vehicles"), get("jgrpp-0.71.1", "vehicle.never_expire_vehicles"); a.ApplyMode != ApplyNewGame || b.ApplyMode != ApplyLive {
		t.Errorf("never_expire_vehicles: %s in 0.71.0, %s in 0.71.1", a.ApplyMode, b.ApplyMode)
	}
}

// TestPatchFollowsRelease checks that changes are validated with the limits of
// the release, and that values written for another release are reported the way
// the release reads them.
func TestPatchFollowsRelease(t *testing.T) {
	old, current := BuildOf("15.3"), BuildOf("16.0")
	configs := newConfigs(t)
	patch := map[string]any{"vehicle.max_trains": 8000}
	if _, err := ApplyPatchFor(old, configs, patch); err == nil {
		t.Error("15.3 accepted 8000 trains")
	}
	changes := mustApplyFor(t, current, configs, patch)
	if len(changes) != 1 || changes[0].RconCommand != "setting vehicle.max_trains 8000" {
		t.Errorf("changes = %v", changes)
	}
	if got := ReadSnapshotFor(current, configs).Values["vehicle.max_trains"]; got != 8000 {
		t.Errorf("16.0 reads %v trains", got)
	}
	if got := ReadSnapshotFor(old, configs).Values["vehicle.max_trains"]; got != 5000 {
		t.Errorf("15.3 reads %v trains, want its limit", got)
	}
	// The stored value still has to be replaced if that limit is chosen.
	if changes := mustApplyFor(t, old, configs, map[string]any{"vehicle.max_trains": 5000}); len(changes) != 1 {
		t.Errorf("changes = %v, want the limit to be written", changes)
	}

	flip := map[string]any{"difficulty.train_flip_reverse_allowed": "none"}
	if _, err := ApplyPatchFor(old, configs, flip); err == nil {
		t.Error("15.3 accepted a setting of 16.0")
	}
	if changes := mustApplyFor(t, current, configs, flip); len(changes) != 1 {
		t.Errorf("changes = %v", changes)
	}
	if _, ok := ReadSnapshotFor(old, configs).Values["difficulty.train_flip_reverse_allowed"]; ok {
		t.Error("15.3 reports a setting of 16.0")
	}
}

// TestChangeLiveIn covers servers that still run another release than the one
// they are configured for.
func TestChangeLiveIn(t *testing.T) {
	old, current := BuildOf("15.3"), BuildOf("16.0")
	for _, tt := range []struct {
		id    string
		value any
		old   bool
	}{
		{"vehicle.max_trains", 5000, true},
		{"vehicle.max_trains", 8000, false},                      // beyond its limit
		{"difficulty.train_flip_reverse_allowed", "none", false}, // unknown
		{"network.server_name", "Another name", true},            // text
		{"economy.town_growth_rate", "4", true},                  // enum
		{"game_creation.water_borders", 3, false},                // never live
		{"construction.autoslope", false, true},                  // boolean
	} {
		changes := mustApplyFor(t, current, newConfigs(t), map[string]any{tt.id: tt.value})
		if len(changes) != 1 {
			t.Fatalf("%s: changes = %v", tt.id, changes)
		}
		if got := changes[0].LiveIn(old); got != tt.old {
			t.Errorf("%s in 15.3: live %v, want %v", changes[0], got, tt.old)
		}
		if got, want := changes[0].LiveIn(current), changes[0].RconCommand != ""; got != want {
			t.Errorf("%s in 16.0: live %v, want %v", changes[0], got, want)
		}
	}
}
