//go:build integration

// Tests of the catalog against a real OpenTTD 15.3 dedicated server in Docker.
//
//	go test -tags integration -v ./internal/openttd/settings/
//
// The image is OPENTTD_TEST_IMAGE, by default the one "docker compose build"
// produces. The tests are skipped if Docker or the image is not available.
package settings

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"openttd-server-manager/internal/openttd/ini"
)

const (
	defaultImage = "openttd-server-manager-openttd-manager:latest"
	mapReady     = "Map generated, starting game"
	// settle is how long a running server gets to execute queued commands or to
	// switch games.
	settle = 2 * time.Second
)

// notLive are the settings of a new game that OpenTTD nevertheless lets one
// change while a network game is running, without any effect on that game.
var notLive = []string{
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
}

var settingLine = regexp.MustCompile(`Current value for '([^']+)' is '(.*)'(?: \(min: (\(0\) )?(-?\d+), max: (\d+), def: (-?\d+)\))?\.$`)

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

func testImage(t *testing.T) string {
	t.Helper()
	image := os.Getenv("OPENTTD_TEST_IMAGE")
	if image == "" {
		image = defaultImage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", image).CombinedOutput(); err != nil {
		t.Skipf("docker image %s is not available: %v: %s", image, err, out)
	}
	return image
}

// startServer runs a dedicated server with the given configs, without network
// access, and returns once its first map is running.
func startServer(t *testing.T, configs *ini.ServerConfigs) *server {
	t.Helper()
	image := testImage(t)

	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	s := &server{t: t, name: "ottd-settings-it-" + hex.EncodeToString(suffix), lines: make(chan string, 10000)}

	const script = `mkdir -p /tmp/srv && cd /tmp/srv &&
for f in openttd private secrets; do eval "printf %s \"\$CFG_$f\"" | base64 -d > $f.cfg; done &&
exec /usr/local/bin/openttd -D -x -c /tmp/srv/openttd.cfg -d net=3 2>&1`
	args := []string{"run", "--rm", "-i", "--name", s.name, "--network", "none", "--entrypoint", "/bin/sh"}
	for name, f := range map[string]*ini.File{"openttd": configs.Main, "private": configs.Private, "secrets": configs.Secrets} {
		args = append(args, "-e", "CFG_"+name+"="+base64.StdEncoding.EncodeToString(f.Bytes()))
	}
	args = append(args, image, "-c", strings.ReplaceAll(script, "\r", ""))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	cmd := exec.CommandContext(ctx, "docker", args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	s.stdin = stdin
	go func() {
		defer close(s.lines)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			s.lines <- strings.TrimRight(scanner.Text(), "\r")
		}
	}()
	t.Cleanup(func() {
		defer cancel()
		// Best effort: the container is force-removed below either way.
		_, _ = io.WriteString(stdin, "quit\n")
		_ = stdin.Close()
		done := make(chan error, 1)
		go func() {
			for range s.lines {
			}
			done <- cmd.Wait()
		}()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			out, err := exec.Command("docker", "rm", "-f", s.name).CombinedOutput()
			t.Errorf("server did not quit; removed container: %s %v", out, err)
		}
	})

	s.waitFor(mapReady)
	time.Sleep(settle)
	return s
}

// waitFor returns the output up to and excluding the first line containing text.
//
// The dedicated server polls stdin with select but reads it through a buffer, so
// lines that arrived together stay unread until more input shows up. Sending
// comment lines while waiting makes it work through them.
func (s *server) waitFor(text string) []string {
	s.t.Helper()
	var seen []string
	timeout := time.After(60 * time.Second)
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
			s.t.Errorf("OpenTTD does not know %s:\n%s", id, strings.Join(output, "\n"))
		}
	}
	return result
}

func catalogIDs() []string {
	var ids []string
	for _, d := range Catalog() {
		ids = append(ids, d.ID)
	}
	return ids
}

func baseConfigs(t *testing.T) *ini.ServerConfigs {
	t.Helper()
	configs, err := ini.GenerateServerConfigs(ini.ServerConfigParams{
		ServerName: "Settings Integration", GamePort: 3979, AdminPort: 14000, AdminPassword: "integration-admin",
		MapX: 6, MapY: 6,
	})
	if err != nil {
		t.Fatal(err)
	}
	return configs
}

// testPatch changes every setting of the catalog to a value other than its
// default.
func testPatch() map[string]any {
	patch := map[string]any{}
	for _, d := range Catalog() {
		patch[d.ID] = otherValue(d)
	}
	patch["network.server_name"] = `Say "hi" \o/ #1; a=b`
	patch["network.server_password"] = `"quoted" pw`
	patch["network.rcon_password"] = `r c#;\"on`
	patch["network.restart_game_year"] = 3000
	// baseConfigs already holds the first non-default map size.
	patch["game_creation.map_x"], patch["game_creation.map_y"] = "7", "7"
	// baseConfigs holds the manager's default of 15, not OpenTTD's default (16),
	// which otherValue would turn into 15.
	patch["game_creation.water_borders"] = 7
	return patch
}

func TestOpenTTDCatalogDefinitions(t *testing.T) {
	t.Parallel()
	configs := baseConfigs(t)
	// The range of minutes_per_calendar_year depends on the running game.
	mustApply(t, configs, map[string]any{"economy.timekeeping_units": "1"})
	s := startServer(t, configs)
	info := s.query("setting", catalogIDs()...)

	for _, d := range Catalog() {
		got := info[d.ID]
		switch d.Type {
		case TypeBool:
			def := "0"
			if d.Default.(bool) {
				def = "1"
			}
			if got.min != "0" || got.max != "1" || got.def != def {
				t.Errorf("%s: OpenTTD says min %s max %s def %s, want a boolean with default %s", d.ID, got.min, got.max, got.def, def)
			}
		case TypeInt:
			min := got.min
			if got.zeroIsSpecial {
				if d.Step != nil && min != strconv.Itoa(*d.Step) {
					t.Errorf("%s: smallest non-zero value is %s, step is %d", d.ID, min, *d.Step)
				}
				if d.Step != nil {
					min = "0"
				}
			}
			if min != strconv.Itoa(*d.Min) || got.max != strconv.Itoa(*d.Max) || got.def != plain(d.Default) {
				t.Errorf("%s: OpenTTD says min %s max %s def %s, catalog has %d %d %v", d.ID, min, got.max, got.def, *d.Min, *d.Max, d.Default)
			}
		case TypeEnum:
			def, err := strconv.Atoi(got.def)
			if err != nil {
				t.Errorf("%s: no default reported", d.ID)
				continue
			}
			first, named := strconv.Atoi(d.Options[0].Value)
			wantMin, wantMax := first, first+len(d.Options)-1
			wantDef := strconv.Itoa(def)
			if named != nil {
				wantMin, wantMax = 0, len(d.Options)-1
				if def < len(d.Options) {
					wantDef = d.Options[def].Value
				}
			}
			if d.ID == "game_creation.town_name" {
				wantMax = 255 // room for NewGRF town names
			}
			if got.min != strconv.Itoa(wantMin) || got.max != strconv.Itoa(wantMax) || d.Default != wantDef {
				t.Errorf("%s: OpenTTD says min %s max %s def %s, want %d %d and default %v", d.ID, got.min, got.max, got.def, wantMin, wantMax, d.Default)
			}
		default:
			if got.min != "" {
				t.Errorf("%s: OpenTTD says it is a number", d.ID)
			}
		}
	}

	// Every enum spelling and both ends of every range are understood.
	for _, d := range Catalog() {
		if d.ID == "construction.map_height_limit" {
			// OpenTTD 15.3's CheckMaxHeightLevel pre-check rejects changes whenever
			// _game_mode == GM_NORMAL, even for setting_newgame. Its range is checked
			// above and its config-file loading in TestOpenTTDLoadsPatchedConfigs.
			continue
		}
		var values []string
		switch d.Type {
		case TypeEnum:
			for _, o := range d.Options {
				values = append(values, o.Value)
			}
		case TypeInt:
			values = []string{strconv.Itoa(*d.Max), strconv.Itoa(*d.Min)}
			if d.AllowZero {
				values = append(values, "0")
			}
		}
		for _, v := range values {
			output := s.run("setting_newgame " + d.ID + " " + v)
			if got := s.query("setting_newgame", d.ID)[d.ID].value; got != v {
				t.Errorf("%s: set %q, OpenTTD has %q %v", d.ID, v, got, output)
			}
		}
	}
}

func TestOpenTTDLoadsPatchedConfigs(t *testing.T) {
	t.Parallel()
	configs := baseConfigs(t)
	patch := testPatch()
	if changes := mustApply(t, configs, patch); len(changes) != len(Catalog()) {
		t.Fatalf("%d of %d settings changed", len(changes), len(Catalog()))
	}
	s := startServer(t, configs)
	info := s.query("setting", catalogIDs()...)
	for _, d := range Catalog() {
		if want := plain(mustNormalize(t, d, patch[d.ID])); info[d.ID].value != want {
			t.Errorf("%s (%s): OpenTTD loaded %q, want %q", d.ID, d.File, info[d.ID].value, want)
		}
	}
}

func mustNormalize(t *testing.T, d SettingDef, v any) any {
	t.Helper()
	n, err := normalize(d, v)
	if err != nil {
		t.Fatalf("%s: %v", d.ID, err)
	}
	return n
}

func TestOpenTTDLiveChanges(t *testing.T) {
	t.Parallel()
	configs := baseConfigs(t)
	s := startServer(t, configs)
	before := s.query("setting", catalogIDs()...)

	patch := testPatch()
	changes := mustApply(t, configs, patch)
	if len(changes) != len(Catalog()) {
		t.Fatalf("%d of %d settings changed", len(changes), len(Catalog()))
	}
	rejected := map[string]bool{}
	for _, c := range changes {
		command := c.RconCommand
		if c.Def.ApplyMode != ApplyLive {
			command = "setting " + c.Def.ID + " " + c.INIValue
		}
		output := strings.Join(s.run(command), "\n")
		rejected[c.Def.ID] = strings.Contains(output, "not available during network games")
		for _, complaint := range []string{"not a valid value", "unknown setting", "Usage:", "not found"} {
			if strings.Contains(output, complaint) {
				t.Errorf("%s: %q was refused:\n%s", c.Def.ID, command, output)
			}
		}
	}
	time.Sleep(settle)
	after := s.query("setting", catalogIDs()...)

	for _, c := range changes {
		id := c.Def.ID
		want := plain(mustNormalize(t, c.Def, patch[id]))
		wantRejected := c.Def.ApplyMode == ApplyNewGame && !slices.Contains(notLive, id)
		if wantRejected {
			want = before[id].value
		}
		if rejected[id] != wantRejected {
			t.Errorf("%s (%s): rejected during a network game = %v", id, c.Def.ApplyMode, rejected[id])
		}
		if after[id].value != want {
			t.Errorf("%s (%s): value %q, want %q", id, c.Def.ApplyMode, after[id].value, want)
		}
	}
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
		d, _ := Lookup(id)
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
	patch := testPatch()
	var ids []string
	for _, d := range Catalog() {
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
		d, _ := Lookup(id)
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
		d, _ := Lookup(id)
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
	start := func(minutes int) *server {
		configs := baseConfigs(t)
		mustApply(t, configs, map[string]any{"gui.autosave_interval": minutes})
		return startServer(t, configs)
	}
	autosaves := func(s *server) string {
		out, err := exec.Command("docker", "exec", s.name, "sh", "-c", "ls /tmp/srv/save/autosave 2>/dev/null || true").CombinedOutput()
		if err != nil {
			t.Fatalf("list autosaves: %v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}

	changed := start(0)
	changed.run("setting gui.autosave_interval 1")
	if got := changed.query("setting", "gui.autosave_interval")["gui.autosave_interval"].value; got != "1" {
		t.Fatalf("live change not accepted: %q", got)
	}
	configured := start(1)

	time.Sleep(80 * time.Second)
	if autosaves(configured) == "" {
		t.Fatal("a server configured with a 1 minute interval did not autosave")
	}
	if got := autosaves(changed); got != "" {
		t.Errorf("the live change took effect, gui.autosave_interval could be ApplyLive: %s", got)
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
