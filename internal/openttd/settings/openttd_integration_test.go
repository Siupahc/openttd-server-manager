//go:build integration

// Tests of the newest vanilla catalog against a real OpenTTD 16.0 dedicated
// server.
//
//	go test -tags integration -v ./internal/openttd/settings/ -run TestOpenTTD
//
// The server is the Linux binary OPENTTD_TEST_BIN, which needs OpenGFX in
// baseset/ next to it, and runs directly on Linux or through "wsl" on Windows.
// Without it, a container of OPENTTD_TEST_IMAGE is used, by default the image
// "docker compose build" produces. The tests are skipped if neither is available.
//
// See releases_integration_test.go for the tests of all releases.
package settings

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"openttd-server-manager/internal/openttd/ini"
)

const (
	defaultImage = "openttd-server-manager-openttd-manager:latest"
	// imageBin is the OpenTTD binary of the image.
	imageBin = "/usr/local/bin/openttd"
	mapReady = "Map generated, starting game"
	// settle is how long a running server gets to execute queued commands or to
	// switch games.
	settle = 2 * time.Second
)

// settingLine matches what the console commands "setting" and "setting_newgame"
// print. The wording varies with the flavor and the age of a release:
//
//	Current value for 'x' is '1' (min: 0, max: 5, def: 1).          vanilla
//	Current value for 'x' is '1' (min: 0, max: 5).                  before 15.0-beta3
//	Current value for 'x' is: '1' (min: (0) 10, max: 50, def: 20)   JGRPP
//	Current value for 'x' is: '1' (def: 1)                          JGRPP, enums with gaps
//	Current value for 'x' is 'text'.                                strings and passwords
var settingLine = regexp.MustCompile(`Current value for '([^']+)' is:? '(.*)'(?: \((?:min: (\(0\) )?(-?\d+), max: (-?\d+))?(?:, )?(?:def: (-?\d+))?\))?\.?$`)

type settingInfo struct {
	value         string
	zeroIsSpecial bool
	min, max, def string // empty for strings
}

type server struct {
	t     *testing.T
	name  string
	stdin io.WriteCloser
	lines chan string
	seq   int
}

// vanillaTarget says how to start the newest vanilla release on this machine.
func vanillaTarget(t *testing.T) testTarget {
	t.Helper()
	if bin := os.Getenv("OPENTTD_TEST_BIN"); bin != "" {
		return binaryTarget(t, bin)
	}
	image := cmp.Or(os.Getenv("OPENTTD_TEST_IMAGE"), defaultImage)
	requireImage(t, image)
	return testTarget{mode: "docker", image: image, bin: imageBin}
}

// startServer runs a server of the newest vanilla release with the given configs
// and returns once its first map is running.
func startServer(t *testing.T, configs *ini.ServerConfigs) *testServer {
	t.Helper()
	return startTarget(t, vanillaTarget(t), configs)
}

// waitFor returns the output up to and excluding the first line containing text.
//
// The dedicated server polls stdin with select but reads it through a buffer, so
// lines that arrived together stay unread until more input shows up. Sending
// comment lines while waiting makes it work through them.
func (s *server) waitFor(text string) []string {
	s.t.Helper()
	var seen []string
	timeout := time.After(3 * time.Minute)
	nudge := time.NewTicker(100 * time.Millisecond)
	defer nudge.Stop()
	for {
		select {
		case <-nudge.C:
			s.send("#")
		case line, ok := <-s.lines:
			if !ok {
				s.t.Fatalf("server exited while waiting for %q:\n%s", text, strings.Join(seen, "\n"))
			}
			if strings.Contains(line, text) {
				return seen
			}
			seen = append(seen, line)
		case <-timeout:
			s.t.Fatalf("timeout waiting for %q:\n%s", text, strings.Join(seen, "\n"))
		}
	}
}

func (s *server) send(commands ...string) {
	s.t.Helper()
	if _, err := io.WriteString(s.stdin, strings.Join(commands, "\n")+"\n"); err != nil {
		s.t.Fatalf("write to console: %v", err)
	}
}

// run executes console commands and returns what they printed.
func (s *server) run(commands ...string) []string {
	s.t.Helper()
	s.seq++
	marker := fmt.Sprintf("@@done-%d", s.seq)
	s.send(append(slices.Clone(commands), "echo "+marker)...)
	return s.waitFor(marker)
}

// query reads settings with the console command "setting" or "setting_newgame".
func (s *server) query(command string, ids ...string) map[string]settingInfo {
	s.t.Helper()
	commands := make([]string, len(ids))
	for i, id := range ids {
		commands[i] = command + " " + id
	}
	output := s.run(commands...)
	result := map[string]settingInfo{}
	for _, line := range output {
		if m := settingLine.FindStringSubmatch(line); m != nil {
			result[m[1]] = settingInfo{value: m[2], zeroIsSpecial: m[3] != "", min: m[4], max: m[5], def: m[6]}
		}
	}
	for _, id := range ids {
		if _, ok := result[id]; !ok {
			s.t.Errorf("OpenTTD does not know %s (%s)", id, command)
		}
	}
	return result
}

func baseConfigs(t *testing.T) *ini.ServerConfigs {
	t.Helper()
	return testConfigs(t, Newest(FlavorVanilla))
}

func TestOpenTTDMatchesCatalog(t *testing.T) {
	t.Parallel()
	checkRelease(t, Newest(FlavorVanilla), vanillaTarget(t))
}

func mustNormalize(t *testing.T, d SettingDef, v any) any {
	t.Helper()
	n, err := normalize(d, v)
	if err != nil {
		t.Fatalf("%s: %v", d.ID, err)
	}
	return n
}

func TestOpenTTDConsoleQuoting(t *testing.T) {
	t.Parallel()
	configs := baseConfigs(t)
	s := startServer(t, configs)
	apply := func(id, value string) {
		t.Helper()
		for _, c := range mustApply(t, configs, map[string]any{id: value}) {
			s.run(c.RconCommand)
		}
		d, _ := vanillaLookup(id)
		want := plain(mustNormalize(t, d, value))
		if got := s.query("setting", id)[id].value; got != want {
			t.Errorf("%s: OpenTTD has %q, want %q", id, got, want)
		}
	}
	for _, v := range []string{
		`Say "hi"`, `"`, `""x""`, `back\slash`, `two \\ slashes`, `a\"b`, `\\"`, `# ; = ' *`,
		"Zürich 名前 🚂", strings.Repeat("n", maxServerNameBytes),
	} {
		apply("network.server_name", v)
	}
	for _, id := range []string{idServerPassword, idRconPassword} {
		apply(id, `  spaced "pw" \ `+"x  ")
		apply(id, "**")
		apply(id, strings.Repeat("p", maxPasswordBytes))
		apply(id, "") // sent as *
	}
}

// ApplyNewGame settings that are part of the game state keep the value of a
// loaded savegame, whatever is configured, and apply to the next new game.
func TestOpenTTDNewGameSettings(t *testing.T) {
	t.Parallel()
	s := startServer(t, baseConfigs(t))
	patch := testPatch(Newest(FlavorVanilla))
	var ids []string
	for _, d := range vanillaCatalog() {
		switch {
		case d.ApplyMode != ApplyNewGame:
		case d.ID == "game_creation.map_x" || d.ID == "game_creation.map_y" || d.ID == "game_creation.heightmap_rotation": // SettingFlag::NotInSave
		case d.ID == "economy.minutes_per_calendar_year": // range depends on the running game
		case d.ID == "construction.map_height_limit": // setting_newgame is rejected in GM_NORMAL (CheckMaxHeightLevel)
		default:
			ids = append(ids, d.ID)
		}
	}
	original := s.query("setting", ids...)

	s.run("save original")
	time.Sleep(settle)
	for _, id := range ids {
		d, _ := vanillaLookup(id)
		s.run("setting_newgame " + id + " " + plain(mustNormalize(t, d, patch[id])))
	}
	s.run("load original.sav")
	time.Sleep(settle)
	loaded := s.query("setting", ids...)
	for _, id := range ids {
		if loaded[id].value != original[id].value {
			t.Errorf("%s: loaded game has %q, savegame was made with %q", id, loaded[id].value, original[id].value)
		}
	}

	s.send("newgame")
	s.waitFor(mapReady)
	time.Sleep(settle)
	fresh := s.query("setting", ids...)
	for _, id := range ids {
		d, _ := vanillaLookup(id)
		if want := plain(mustNormalize(t, d, patch[id])); fresh[id].value != want {
			t.Errorf("%s: new game has %q, want %q", id, fresh[id].value, want)
		}
	}
}

// gui.autosave_interval is ApplyRestart because OpenTTD accepts a live change
// but keeps its old autosave timer. This test takes over a minute.
func TestOpenTTDAutosaveIntervalNeedsRestart(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("takes over a minute")
	}
	start := func(minutes int) *testServer {
		configs := baseConfigs(t)
		mustApply(t, configs, map[string]any{"gui.autosave_interval": minutes})
		return startServer(t, configs)
	}
	autosaved := func(s *testServer) bool {
		size, err := s.size("save/autosave/autosave0.sav")
		return err == nil && size > 0
	}

	changed := start(0)
	changed.run("setting gui.autosave_interval 1")
	if got := changed.query("setting", "gui.autosave_interval")["gui.autosave_interval"].value; got != "1" {
		t.Fatalf("live change not accepted: %q", got)
	}
	configured := start(1)

	time.Sleep(80 * time.Second)
	if !autosaved(configured) {
		t.Fatal("a server configured with a 1 minute interval did not autosave")
	}
	if autosaved(changed) {
		t.Error("the live change took effect, gui.autosave_interval could be ApplyLive")
	}
}

// ValidateRawINI refuses these lines because OpenTTD reads them differently than
// package ini does.
func TestOpenTTDRawLineQuirks(t *testing.T) {
	t.Parallel()
	configs := baseConfigs(t)
	content := "[network\nmax_companies = 3\n" + configs.Main.String()
	content = strings.Replace(content, "max_clients = 25", "max_clients\nmax_clients = 40", 1)
	content = strings.Replace(content, "min_active_clients = 0", "\"min_active_clients\nmin_active_clients = 3", 1)
	f, err := ini.Parse(strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	configs.Main = f
	s := startServer(t, configs)
	info := s.query("setting", "network.max_companies", "network.max_clients", "network.min_active_clients")
	for id, want := range map[string]string{
		"network.max_companies":      "3",  // a header without "]" opens a section
		"network.max_clients":        "25", // a bare key hides the assignment
		"network.min_active_clients": "0",  // so does one with an unmatched quote
	} {
		if info[id].value != want {
			t.Errorf("%s = %q, want %q", id, info[id].value, want)
		}
	}
}
