//go:build integration

// Tests of the catalogs of all supported releases against their real dedicated
// servers.
//
//	go test -tags integration -v -timeout 60m -parallel 12 ./internal/openttd/settings/ -run TestReleases
//
// OPENTTD_RELEASES_DIR is a directory with a subdirectory per release, named
// like its version (such as 15.3 or jgrpp-0.74.0), which holds the Linux binary
// "openttd" and OpenGFX in baseset/. It is a path of Linux, or of WSL when the
// tests run on Windows.
//
// With -update the measurements replace testdata/releases.tsv. Do that after
// adding a release to the directory, then run the unit tests: they tell what the
// catalogs lack.
package settings

import (
	"flag"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"openttd-server-manager/internal/openttd/ini"
	"openttd-server-manager/internal/openttd/versions"
)

var update = flag.Bool("update", false, "write "+releasesFile)

// listedSetting matches a line of the console command "list_settings".
var listedSetting = regexp.MustCompile(`^(?:\[[^\]]*\] )?([a-z_]+(?:\.[a-z0-9_]+(?:\[\d+\])?)+) = `)

var perCargo = regexp.MustCompile(`^linkgraph\.distribution_per_cargo\[\d+\]$`)

var portSeq atomic.Int32

// testPorts returns ports that no other server of the tests uses, as the tests
// share the network of the machine.
func testPorts() (game, admin int) {
	n := int(portSeq.Add(1))
	return 33979 + n, 34979 + n
}

// testConfigs generates the configs the manager makes for a build, with a small
// map.
func testConfigs(t *testing.T, b Build) *ini.ServerConfigs {
	t.Helper()
	game, admin := testPorts()
	configs, err := ini.GenerateServerConfigs(ini.ServerConfigParams{
		Flavor: string(b.Flavor()), ServerName: "Settings Integration", GamePort: game, AdminPort: admin,
		AdminPassword: "integration-admin", MapX: 6, MapY: 6,
	})
	if err != nil {
		t.Fatal(err)
	}
	return configs
}

// bareConfigs leaves everything at the defaults of the release, except for the
// ports and the timekeeping, which the range of
// economy.minutes_per_calendar_year depends on.
func bareConfigs(t *testing.T) *ini.ServerConfigs {
	t.Helper()
	game, admin := testPorts()
	configs := &ini.ServerConfigs{Main: ini.New(), Private: ini.New(), Secrets: ini.New()}
	for _, f := range []*ini.File{configs.Main, configs.Private, configs.Secrets} {
		if err := f.Set("version", "ini_version", "7"); err != nil {
			t.Fatal(err)
		}
	}
	for _, kv := range [][3]string{
		{"network", "server_port", strconv.Itoa(game)},
		{"network", "server_admin_port", strconv.Itoa(admin)},
		{"economy", "timekeeping_units", timekeepingWallclock},
	} {
		if err := configs.Main.Set(kv[0], kv[1], kv[2]); err != nil {
			t.Fatal(err)
		}
	}
	return configs
}

// testPatch changes every setting of a build to a value other than its default,
// and other than what testConfigs sets.
func testPatch(b Build) map[string]any {
	patch := map[string]any{}
	for _, d := range CatalogFor(b) {
		patch[d.ID] = otherValue(d)
	}
	for id, v := range map[string]any{
		"network.server_name":         `Say "hi" \o/ #1; a=b`,
		"network.server_password":     `"quoted" pw`,
		"network.rcon_password":       `r c#;\"on`,
		idSettingsPasswd:              `s e#t;\"gs`,
		"network.restart_game_year":   3000,
		idMapX:                        "7",
		idMapY:                        "7",
		"game_creation.water_borders": 7,
		idTrainFlip:                   "end of line only",
		"game_time.ticks_per_minute":  100,
		"game_time.clock_offset":      42,
		idSavegameFormat:              "zstd",
	} {
		if _, ok := patch[id]; ok {
			patch[id] = v
		}
	}
	if b.Flavor() == FlavorJGRPP {
		patch["difficulty.vehicle_breakdowns"] = "64"
		patch["economy.town_growth_rate"] = "-2"
		patch["linkgraph.distribution_pax"] = "20"
	}
	return patch
}

// applyAll applies a patch that changes every setting of a build.
func applyAll(t *testing.T, b Build, configs *ini.ServerConfigs, patch map[string]any) []Change {
	t.Helper()
	changes := mustApplyFor(t, b, configs, patch)
	for _, d := range CatalogFor(b) {
		if !slices.Contains(changeIDs(changes), d.ID) {
			t.Errorf("%s was not changed (patch %v, default %v)", d.ID, patch[d.ID], d.Default)
		}
	}
	return changes
}

// consoleDefs are the settings of a build that its console knows, which are all
// but misc.savegame_format: that lives in _misc_settings, which the commands
// "setting" and "setting_newgame" do not search.
func consoleDefs(b Build) []SettingDef {
	return slices.DeleteFunc(CatalogFor(b), func(d SettingDef) bool { return d.literal })
}

// quoteArg quotes a console argument that has blanks.
func quoteArg(v string) string {
	if v == "" || strings.ContainsAny(v, " \t") {
		return `"` + v + `"`
	}
	return v
}

// defaultOf turns the value of a server without configuration into the number
// that newer releases report as the default.
func defaultOf(d SettingDef, value string) string {
	switch d.Type {
	case TypeBool:
		if value == "true" || value == "on" {
			return "1"
		}
		return "0"
	case TypeEnum:
		if _, err := strconv.Atoi(value); err != nil {
			return strconv.Itoa(slices.IndexFunc(d.Options, func(o EnumOption) bool { return o.Value == value }))
		}
	}
	return value
}

// measureDefinitions returns what a server without configuration reports about
// its settings, and checks that it understands every enum spelling and both ends
// of every range of the catalog.
func measureDefinitions(t *testing.T, b Build, target testTarget) map[string]fact {
	t.Helper()
	s := startTarget(t, target, bareConfigs(t))
	defs := consoleDefs(b)
	facts := map[string]fact{}
	for _, line := range s.run("list_settings") {
		if m := listedSetting.FindStringSubmatch(line); m != nil && !isClientSetting(m[1]) {
			id := perCargo.ReplaceAllString(m[1], "linkgraph.distribution_per_cargo[*]")
			facts[id] = fact{id: id}
		}
	}
	if len(facts) < 200 {
		t.Fatalf("the server lists %d settings", len(facts))
	}

	for id, info := range s.query("setting", ids(defs)...) {
		f := fact{id: id, min: info.min, max: info.max, def: info.def, zeroIsSpecial: info.zeroIsSpecial}
		if d, _ := find(defs, id); f.def == "" && d.Type != TypeString && d.Type != TypePassword && !slices.Contains(defaultUnknown, id) {
			// The release is too old to tell its defaults, but it uses them.
			f.def = defaultOf(d, info.value)
		}
		for _, p := range []*string{&f.min, &f.max, &f.def} {
			if *p == "" {
				*p = notReported
			}
		}
		facts[id] = f
	}

	type probe struct{ id, value string }
	var probes []probe
	for _, d := range defs {
		if b.Flavor() == FlavorVanilla && (d.ID == idMapHeightLimit || d.ID == "construction.freeform_edges") {
			// Even setting_newgame checks these against the running game: the
			// height limit cannot change at all, and the edges have to stay freeform
			// if water_borders is random, as by default since 15.1. checkLoads
			// covers both.
			continue
		}
		switch d.Type {
		case TypeBool:
			probes = append(probes, probe{d.ID, "true"}, probe{d.ID, "false"})
		case TypeEnum:
			for _, o := range d.Options {
				probes = append(probes, probe{d.ID, o.Value})
			}
		case TypeInt:
			probes = append(probes, probe{d.ID, strconv.Itoa(*d.Max)}, probe{d.ID, strconv.Itoa(*d.Min)})
			if d.AllowZero {
				probes = append(probes, probe{d.ID, "0"})
			}
		}
	}
	for chunk := range slices.Chunk(probes, 100) {
		var commands []string
		for _, p := range chunk {
			commands = append(commands, "setting_newgame "+p.id+" "+quoteArg(p.value), "setting_newgame "+p.id)
		}
		var values []string
		for _, line := range s.run(commands...) {
			if m := settingLine.FindStringSubmatch(line); m != nil {
				values = append(values, m[2])
			}
		}
		if len(values) != len(chunk) {
			t.Errorf("%d answers for %d settings", len(values), len(chunk))
			continue
		}
		for i, p := range chunk {
			if values[i] != p.value {
				t.Errorf("%s: set %q, the release has %q", p.id, p.value, values[i])
			}
		}
	}
	s.stop()
	return facts
}

// checkLoads checks that the release reads every setting the way ApplyPatchFor
// writes it.
func checkLoads(t *testing.T, b Build, target testTarget) {
	t.Helper()
	configs, patch, defs := testConfigs(t, b), testPatch(b), consoleDefs(b)
	applyAll(t, b, configs, patch)
	s := startTarget(t, target, configs)
	info := s.query("setting", ids(defs)...)
	for _, d := range defs {
		if want := plain(mustNormalize(t, d, patch[d.ID])); info[d.ID].value != want {
			t.Errorf("%s (%s): the release loaded %q, want %q", d.ID, d.File, info[d.ID].value, want)
		}
	}
	s.stop()
}

// measureConsole changes every setting of a running network game and adds to
// facts whether the release accepted that.
func measureConsole(t *testing.T, b Build, target testTarget, facts map[string]fact) {
	t.Helper()
	configs, patch, defs := testConfigs(t, b), testPatch(b), consoleDefs(b)
	s := startTarget(t, target, configs)
	before := s.query("setting", ids(defs)...)
	// In catalog order, which puts economy.timekeeping_units before
	// economy.minutes_per_calendar_year.
	for _, c := range applyAll(t, b, configs, patch) {
		if c.Def.literal {
			continue
		}
		command := c.RconCommand
		if c.Def.ApplyMode != ApplyLive {
			command = consoleCommand(c.Def, mustNormalize(t, c.Def, patch[c.Def.ID]))
		}
		output := strings.Join(s.run(command), "\n")
		for _, complaint := range []string{"not a valid value", "unknown setting", "Usage:", "not found", "out of range", "Invalid"} {
			if strings.Contains(output, complaint) {
				t.Errorf("%s: %q was refused:\n%s", c.Def.ID, command, output)
			}
		}
	}
	time.Sleep(settle)
	after := s.query("setting", ids(defs)...)
	for _, d := range defs {
		f := facts[d.ID]
		switch want := plain(mustNormalize(t, d, patch[d.ID])); after[d.ID].value {
		case want:
			f.console = consoleAccepts
		case before[d.ID].value:
			f.console = consoleRefuses
		default:
			t.Errorf("%s: %q after setting %q", d.ID, after[d.ID].value, want)
		}
		facts[d.ID] = f
	}
	s.stop()
}

// checkRelease measures a release and compares it with the catalog, and unless
// releasesFile is being updated, with that too.
func checkRelease(t *testing.T, b Build, target testTarget) map[string]fact {
	t.Helper()
	facts := measureDefinitions(t, b, target)
	checkLoads(t, b, target)
	measureConsole(t, b, target, facts)
	for _, d := range consoleDefs(b) {
		for _, problem := range checkFact(b, d, facts[d.ID]) {
			t.Errorf("%s: %s", d.ID, problem)
		}
	}
	for id := range facts {
		if _, ok := LookupFor(b, id); ok == excluded(b, id) {
			t.Errorf("%s: in the catalog %v, deliberately left out %v", id, ok, excluded(b, id))
		}
	}
	if *update {
		return facts
	}

	r := readReleases(t)
	version := b.Version()
	if version == "" {
		list := r.releases[b.Flavor()]
		version = list[len(list)-1]
	}
	want := r.of(t, version)
	for id, f := range facts {
		w, ok := want[id]
		f.first, f.last = w.first, w.last
		if !ok || f != w {
			t.Errorf("%s: measured %q, %s has %q", id, f.line(), releasesFile, w.line())
		}
	}
	for id := range want {
		if _, ok := facts[id]; !ok {
			t.Errorf("%s: in %s, but the release does not have it", id, releasesFile)
		}
	}
	return facts
}

// releaseDirs returns the versions in OPENTTD_RELEASES_DIR, oldest first.
func releaseDirs(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	if runtime.GOOS == "windows" {
		cmd := exec.Command("wsl", "sh", "-c", `ls "$RELEASES_DIR"`)
		cmd.Env = wslEnv(map[string]string{"RELEASES_DIR": dir})
		out, err := cmd.Output()
		if err != nil {
			t.Skipf("OPENTTD_RELEASES_DIR %s is not available: %v", dir, err)
		}
		names = strings.Fields(string(out))
	} else {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Skipf("OPENTTD_RELEASES_DIR is not available: %v", err)
		}
		for _, e := range entries {
			names = append(names, e.Name())
		}
	}
	names = slices.DeleteFunc(names, func(name string) bool { return versions.ValidateVersion(name) != nil })
	if len(names) == 0 {
		t.Skipf("no releases in %s", dir)
	}
	slices.SortFunc(names, versions.Compare)
	return names
}

func TestReleases(t *testing.T) {
	dir := os.Getenv("OPENTTD_RELEASES_DIR")
	if dir == "" {
		t.Skip("OPENTTD_RELEASES_DIR is not set")
	}
	list := releaseDirs(t, dir)
	var mu sync.Mutex
	measured := map[string]map[string]fact{}
	t.Run("release", func(t *testing.T) {
		for _, version := range list {
			t.Run(version, func(t *testing.T) {
				t.Parallel()
				facts := checkRelease(t, BuildOf(version), binaryTarget(t, path.Join(dir, version, "openttd")))
				mu.Lock()
				defer mu.Unlock()
				measured[version] = facts
			})
		}
	})
	if !*update {
		return
	}
	if len(measured) != len(list) {
		t.Fatalf("%d of %d releases were measured, %s is not updated", len(measured), len(list), releasesFile)
	}
	if err := os.MkdirAll(filepath.Dir(releasesFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.FromSlash(releasesFile), []byte(formatReleases(list, measured)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// formatReleases writes releasesFile, with one line for consecutive releases
// that agree on a setting.
func formatReleases(list []string, measured map[string]map[string]fact) string {
	var out strings.Builder
	out.WriteString("# What the supported OpenTTD releases report about their settings, measured on their\n" +
		"# binaries. Generated by TestReleases -update; see releases_test.go for the format.\n")
	for _, flavor := range []versions.Flavor{versions.FlavorVanilla, versions.FlavorJGRPP} {
		var releases []string
		all := map[string]bool{}
		for _, v := range list {
			if versions.FlavorOf(v) != flavor {
				continue
			}
			releases = append(releases, v)
			for id := range measured[v] {
				all[id] = true
			}
		}
		out.WriteString("\nreleases\t" + string(flavor) + "\t" + strings.Join(releases, "\t") + "\n")
		for _, id := range slices.Sorted(maps.Keys(all)) {
			var lines []fact
			previous := ""
			for _, v := range releases {
				f, ok := measured[v][id]
				if ok {
					f.first, f.last = v, v
					if n := len(lines) - 1; n >= 0 && lines[n].last == previous {
						merged := f
						merged.first, merged.last = lines[n].first, lines[n].last
						if merged == lines[n] {
							lines[n].last = v
							previous = v
							continue
						}
					}
					lines = append(lines, f)
				}
				previous = v
			}
			for _, f := range lines {
				out.WriteString(f.line() + "\n")
			}
		}
	}
	return out.String()
}
