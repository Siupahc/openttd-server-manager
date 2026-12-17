//go:build integration

// Tests of the JGRPP catalog (FlavorJGRPP) against a real JGR's Patch Pack
// 0.74.0 dedicated server.
//
//	go test -tags integration -v ./internal/openttd/settings/ -run TestJGRPP
//
// The server is started in one of three ways, whichever fits the machine:
//
//  1. JGRPP_TEST_BIN is the path of a Linux JGRPP binary and the tests run on
//     Linux: it is started directly, in a temporary directory.
//  2. JGRPP_TEST_BIN is the path of a Linux JGRPP binary inside WSL2 (such as
//     /tmp/jgrpp/openttd) and the tests run on Windows: it is started through
//     "wsl", in a temporary directory of the distribution.
//  3. JGRPP_TEST_BIN is empty: a Docker container is started from
//     OPENTTD_JGRPP_IMAGE (or OPENTTD_TEST_IMAGE, or the image "docker compose
//     build" produces). The binary is JGRPP_CONTAINER_BIN (default
//     /data/shared/openttd/jgrpp-0.74.0/openttd), or, if JGRPP_TEST_TARBALL is
//     the host path of a jgrpp-linux-dedicated.tar.xz, the one extracted from it
//     inside the container (OpenGFX is taken from the image).
//
// The tests are skipped if no server can be started. In the first two modes the
// binary needs an OpenGFX baseset next to it (baseset/opengfx-8.0).
package settings

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ulikunitz/xz"

	"openttd-server-manager/internal/openttd/ini"
	"openttd-server-manager/internal/saves"
)

const (
	defaultJGRPPContainerBin = "/data/shared/openttd/jgrpp-0.74.0/openttd"

	idSavegameFormat = "misc.savegame_format"
	idMinutesPerYear = "economy.minutes_per_calendar_year"
	idSettingsPasswd = "network.settings_password"
	idTrainFlip      = "difficulty.train_flip_reverse_allowed"
)

// jgrppSettingLine matches what IConsoleGetSetting prints:
//
//	Current value for 'x' is: '1' (min: [(0) ]0, max: 5, def: 1)   numbers
//	Current value for 'x' is: '1' (def: 1)                         enums that are not a range
//	Current value for 'x' is: 'text'                                strings and passwords
var jgrppSettingLine = regexp.MustCompile(`Current value for '([^']+)' is: '(.*)'(?: \((?:min: (\(0\) )?(-?\d+), max: (-?\d+), )?def: (-?\d+)\))?$`)

// jgrppNotLive are the ApplyNewGame settings of JGRPP that the console lets one
// change during a network game, without any effect on that game. They are those
// of notLive, except game_creation.min_river_length and
// game_creation.river_route_random, which JGRPP refuses like any other setting
// of a new game, and game_creation.tree_placer, which it accepts.
var jgrppNotLive = append(slices.DeleteFunc(slices.Clone(notLive), func(id string) bool {
	return id == "game_creation.min_river_length" || id == "game_creation.river_route_random"
}), "game_creation.tree_placer")

var jgrppPortSeq atomic.Int32

// jgrppServer is a running JGRPP dedicated server.
type jgrppServer struct {
	*server
	// size and head look at a file below the working directory of the server.
	size func(rel string) (int64, error)
	head func(rel string, n int) ([]byte, error)
}

// jgrppTarget says how to start JGRPP on this machine.
type jgrppTarget struct {
	mode  string // "direct", "wsl" or "docker"
	bin   string
	image string
	// tarball is the host path of the release archive that docker mode extracts.
	tarball string
}

func jgrppEnvTarget(t *testing.T) jgrppTarget {
	t.Helper()
	if bin := os.Getenv("JGRPP_TEST_BIN"); bin != "" {
		switch runtime.GOOS {
		case "linux":
			if _, err := os.Stat(bin); err != nil {
				t.Skipf("JGRPP_TEST_BIN %s is not available: %v", bin, err)
			}
			return jgrppTarget{mode: "direct", bin: bin}
		case "windows":
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "wsl", "sh", "-c", `test -x "$JGRPP_BIN"`)
			cmd.Env = jgrppWSLEnv(map[string]string{"JGRPP_BIN": bin})
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Skipf("JGRPP_TEST_BIN %s is not an executable of WSL: %v: %s", bin, err, out)
			}
			return jgrppTarget{mode: "wsl", bin: bin}
		default:
			t.Skipf("JGRPP_TEST_BIN is not supported on %s", runtime.GOOS)
		}
	}

	image := os.Getenv("OPENTTD_JGRPP_IMAGE")
	if image == "" {
		image = os.Getenv("OPENTTD_TEST_IMAGE")
	}
	if image == "" {
		image = defaultImage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", image).CombinedOutput(); err != nil {
		t.Skipf("docker image %s is not available: %v: %s", image, err, out)
	}
	target := jgrppTarget{mode: "docker", image: image, tarball: os.Getenv("JGRPP_TEST_TARBALL")}
	if target.tarball != "" {
		if _, err := os.Stat(target.tarball); err != nil {
			t.Skipf("JGRPP_TEST_TARBALL %s is not available: %v", target.tarball, err)
		}
		target.bin = "/tmp/jgrpp/openttd"
		return target
	}
	target.bin = os.Getenv("JGRPP_CONTAINER_BIN")
	if target.bin == "" {
		target.bin = defaultJGRPPContainerBin
	}
	if out, err := exec.CommandContext(ctx, "docker", "run", "--rm", "--entrypoint", "/bin/sh", image, "-c", `test -x "$1"`, "sh", target.bin).CombinedOutput(); err != nil {
		t.Skipf("%s is not an executable of the image %s: %v: %s", target.bin, image, err, out)
	}
	return target
}

// jgrppWSLEnv is the environment of a wsl command that passes vars on to the
// Linux side, which wsl.exe only does for the names listed in WSLENV.
func jgrppWSLEnv(vars map[string]string) []string {
	var env []string
	names := []string{}
	for _, kv := range os.Environ() {
		if strings.EqualFold(strings.SplitN(kv, "=", 2)[0], "WSLENV") {
			if v := strings.SplitN(kv, "=", 2)[1]; v != "" {
				names = append(names, v)
			}
			continue
		}
		env = append(env, kv)
	}
	for name, value := range vars {
		env = append(env, name+"="+value)
		names = append(names, name)
	}
	return append(env, "WSLENV="+strings.Join(names, ":"))
}

// wslPath is the path in WSL of a file of a Windows drive.
func wslPath(p string) string {
	p = filepath.ToSlash(p)
	if len(p) > 2 && p[1] == ':' {
		return "/mnt/" + strings.ToLower(p[:1]) + p[2:]
	}
	return p
}

func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// decompressXZTar turns a .tar.xz release archive into a plain .tar file in a
// test-owned temp directory so the runtime container (which intentionally does
// not ship xz-utils) can unpack it with GNU tar alone. Plain .tar files are
// returned as-is.
func decompressXZTar(t *testing.T, archivePath string) string {
	t.Helper()
	abs, err := filepath.Abs(archivePath)
	if err != nil {
		t.Fatalf("resolve JGRPP_TEST_TARBALL %q: %v", archivePath, err)
	}
	src, err := os.Open(abs)
	if err != nil {
		t.Fatalf("open JGRPP_TEST_TARBALL %q: %v", abs, err)
	}
	defer src.Close()

	var magic [6]byte
	if _, err := io.ReadFull(src, magic[:]); err != nil {
		t.Fatalf("read header of %q: %v", abs, err)
	}
	if magic != [6]byte{0xfd, '7', 'z', 'X', 'Z', 0x00} {
		return abs
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("rewind %q: %v", abs, err)
	}

	xr, err := xz.NewReader(src)
	if err != nil {
		t.Fatalf("xz reader for %q: %v", abs, err)
	}
	outPath := filepath.Join(t.TempDir(), "jgrpp.tar")
	dst, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create temporary tar: %v", err)
	}
	if _, err := io.Copy(dst, xr); err != nil {
		_ = dst.Close()
		t.Fatalf("decompress %q: %v", abs, err)
	}
	if err := dst.Close(); err != nil {
		t.Fatalf("close temporary tar: %v", err)
	}
	return outPath
}

// startJGRPP runs a JGRPP dedicated server with the given configs and returns
// once its first map is running.
func startJGRPP(t *testing.T, configs *ini.ServerConfigs) *jgrppServer {
	t.Helper()
	target := jgrppEnvTarget(t)
	id := "ottd-jgrpp-it-" + randomHex(t, 6)
	files := map[string]*ini.File{"openttd": configs.Main, "private": configs.Private, "secrets": configs.Secrets}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	var (
		cmd       *exec.Cmd
		forceKill func()
		js        = &jgrppServer{}
	)
	switch target.mode {
	case "direct":
		dir := t.TempDir()
		for name, f := range files {
			perm := os.FileMode(0o644)
			if name == "secrets" {
				perm = 0o600
			}
			if err := os.WriteFile(filepath.Join(dir, name+".cfg"), f.Bytes(), perm); err != nil {
				t.Fatal(err)
			}
		}
		cmd = exec.CommandContext(ctx, target.bin, "-D", "-x", "-c", filepath.Join(dir, "openttd.cfg"), "-d", "net=3")
		cmd.Dir = dir
		forceKill = cancel
		js.size = func(rel string) (int64, error) {
			info, err := os.Stat(filepath.Join(dir, rel))
			if err != nil {
				return 0, err
			}
			return info.Size(), nil
		}
		js.head = func(rel string, n int) ([]byte, error) {
			f, err := os.Open(filepath.Join(dir, rel))
			if err != nil {
				return nil, err
			}
			defer f.Close()
			buf := make([]byte, n)
			_, err = io.ReadFull(f, buf)
			return buf, err
		}

	case "wsl":
		dir := "/tmp/" + id
		// wsl.exe hands a command line to a shell of the distribution, which expands
		// every $variable of it, so the script is a file (/mnt/c/...) that reads
		// its variables from the environment.
		const script = `trap 'rm -rf "$JGRPP_DIR"' EXIT
mkdir -p "$JGRPP_DIR/save" && cd "$JGRPP_DIR" &&
for f in openttd private secrets; do eval "printf %s \"\$CFG_$f\"" | base64 -d > $f.cfg; done &&
chmod 600 secrets.cfg &&
"$JGRPP_BIN" -D -x -c "$JGRPP_DIR/openttd.cfg" -d net=3 2>&1
`
		scriptPath := filepath.Join(t.TempDir(), "jgrpp.sh")
		if err := os.WriteFile(scriptPath, []byte(script), 0o644); err != nil {
			t.Fatal(err)
		}
		vars := map[string]string{"JGRPP_BIN": target.bin, "JGRPP_DIR": dir}
		for name, f := range files {
			vars["CFG_"+name] = base64.StdEncoding.EncodeToString(f.Bytes())
		}
		cmd = exec.CommandContext(ctx, "wsl", "sh", wslPath(scriptPath))
		cmd.Env = jgrppWSLEnv(vars)
		forceKill = func() {
			cancel()
			out, err := exec.Command("wsl", "sh", "-c", "pkill -f "+id+"; rm -rf "+dir).CombinedOutput()
			if err != nil {
				t.Logf("clean up %s: %v: %s", dir, err, out)
			}
		}
		sh := func(command string) (string, error) {
			out, err := exec.Command("wsl", "sh", "-c", command).Output()
			return string(out), err
		}
		js.size = func(rel string) (int64, error) {
			out, err := sh("stat -c %s " + dir + "/" + rel)
			if err != nil {
				return 0, err
			}
			return strconv.ParseInt(strings.TrimSpace(out), 10, 64)
		}
		js.head = func(rel string, n int) ([]byte, error) {
			out, err := sh(fmt.Sprintf("head -c %d %s/%s | base64 -w0", n, dir, rel))
			if err != nil {
				return nil, err
			}
			return base64.StdEncoding.DecodeString(strings.TrimSpace(out))
		}

	default: // docker
		script := "mkdir -p /tmp/srv && cd /tmp/srv &&\n"
		args := []string{"run", "--rm", "-i", "--name", id, "--network", "none", "--entrypoint", "/bin/sh", "-e", "JGRPP_BIN=" + target.bin}
		if target.tarball != "" {
			tarPath := decompressXZTar(t, target.tarball)
			// OpenGFX comes from the image, where OpenTTD 15.3 looks for it.
			script += `mkdir -p /tmp/jgrpp && tar -xf /jgrpp.tar -C /tmp/jgrpp --strip-components=1 &&
mkdir -p /tmp/jgrpp/baseset && ln -sf /usr/share/games/openttd/baseset/* /tmp/jgrpp/baseset/ &&
`
			args = append(args, "-v", tarPath+":/jgrpp.tar:ro")
		}
		script += `for f in openttd private secrets; do eval "printf %s \"\$CFG_$f\"" | base64 -d > $f.cfg; done &&
exec "$JGRPP_BIN" -D -x -c /tmp/srv/openttd.cfg -d net=3 2>&1`
		for name, f := range files {
			args = append(args, "-e", "CFG_"+name+"="+base64.StdEncoding.EncodeToString(f.Bytes()))
		}
		args = append(args, target.image, "-c", strings.ReplaceAll(script, "\r", ""))
		cmd = exec.CommandContext(ctx, "docker", args...)
		forceKill = func() {
			out, err := exec.Command("docker", "rm", "-f", id).CombinedOutput()
			t.Logf("removed container: %s %v", out, err)
		}
		sh := func(command string) (string, error) {
			out, err := exec.Command("docker", "exec", id, "sh", "-c", command).Output()
			return string(out), err
		}
		js.size = func(rel string) (int64, error) {
			out, err := sh("stat -c %s /tmp/srv/" + rel)
			if err != nil {
				return 0, err
			}
			return strconv.ParseInt(strings.TrimSpace(out), 10, 64)
		}
		js.head = func(rel string, n int) ([]byte, error) {
			out, err := sh(fmt.Sprintf("head -c %d /tmp/srv/%s | base64 -w0", n, rel))
			if err != nil {
				return nil, err
			}
			return base64.StdEncoding.DecodeString(strings.TrimSpace(out))
		}
	}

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
	s := &server{t: t, name: id, stdin: stdin, lines: make(chan string, 10000)}
	js.server = s
	go func() {
		defer close(s.lines)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			s.lines <- strings.TrimRight(scanner.Text(), "\r")
		}
	}()
	t.Cleanup(func() {
		defer cancel()
		// Best effort: the server is killed below either way.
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
			if target.mode == "wsl" {
				// The trap of the script removed the directory.
				return
			}
		case <-time.After(30 * time.Second):
			forceKill()
			t.Errorf("server did not quit")
		}
	})

	s.waitFor(mapReady)
	time.Sleep(settle)
	return js
}

// queryJGRPP reads settings with the console command "setting" or
// "setting_newgame".
func (s *server) queryJGRPP(command string, ids ...string) map[string]settingInfo {
	s.t.Helper()
	commands := make([]string, len(ids))
	for i, id := range ids {
		commands[i] = command + " " + id
	}
	output := s.run(commands...)
	result := map[string]settingInfo{}
	for _, line := range output {
		if m := jgrppSettingLine.FindStringSubmatch(line); m != nil {
			result[m[1]] = settingInfo{value: m[2], zeroIsSpecial: m[3] != "", min: m[4], max: m[5], def: m[6]}
		}
	}
	for _, id := range ids {
		if _, ok := result[id]; !ok {
			s.t.Errorf("JGRPP does not know %s (%s):\n%s", id, command, strings.Join(output, "\n"))
		}
	}
	return result
}

// jgrppConsoleDefs are the settings of the JGRPP catalog that the console
// commands "setting" and "setting_newgame" know. misc.savegame_format lives in
// _misc_settings, which they do not search.
func jgrppConsoleDefs() []SettingDef {
	var defs []SettingDef
	for _, d := range CatalogFor(FlavorJGRPP) {
		if d.ID != idSavegameFormat {
			defs = append(defs, d)
		}
	}
	return defs
}

func jgrppConsoleIDs() []string {
	var ids []string
	for _, d := range jgrppConsoleDefs() {
		ids = append(ids, d.ID)
	}
	return ids
}

// jgrppConfigs generates configs for a small map, with ports that no other
// server of the tests uses, as the tests share the network of the machine.
func jgrppConfigs(t *testing.T) *ini.ServerConfigs {
	t.Helper()
	n := int(jgrppPortSeq.Add(1))
	configs, err := ini.GenerateServerConfigs(ini.ServerConfigParams{
		Flavor: ini.FlavorJGRPP, ServerName: "JGRPP Integration", GamePort: 33979 + n, AdminPort: 34979 + n,
		AdminPassword: "integration-admin", MapX: 6, MapY: 6,
	})
	if err != nil {
		t.Fatal(err)
	}
	return configs
}

// jgrppTestPatch changes every setting of the JGRPP catalog to a value other
// than its default.
func jgrppTestPatch() map[string]any {
	patch := map[string]any{}
	for _, d := range CatalogFor(FlavorJGRPP) {
		patch[d.ID] = otherValue(d)
	}
	patch["network.server_name"] = `Say "hi" \o/ #1; a=b`
	patch["network.server_password"] = `"quoted" pw`
	patch["network.rcon_password"] = `r c#;\"on`
	patch[idSettingsPasswd] = `s e#t;\"gs`
	patch["network.restart_game_year"] = 3000
	patch["game_time.time_in_minutes"] = true
	patch["game_time.ticks_per_minute"] = 100
	patch["game_time.clock_offset"] = 42
	patch[idTrainFlip] = "end of line only"
	patch["difficulty.vehicle_breakdowns"] = "64"
	patch["economy.town_growth_rate"] = "-2"
	patch["linkgraph.distribution_pax"] = "20"
	patch[idSavegameFormat] = "zstd"
	// jgrppConfigs already holds the first non-default map size.
	patch["game_creation.map_x"], patch["game_creation.map_y"] = "7", "7"
	// The generated configs hold the manager's default of 15, not the one of the
	// catalog (16), which otherValue would turn into 15.
	patch["game_creation.water_borders"] = 7
	return patch
}

// jgrppApplyAll applies a patch that changes every setting of the catalog.
func jgrppApplyAll(t *testing.T, configs *ini.ServerConfigs, patch map[string]any) []Change {
	t.Helper()
	changes := mustApplyFor(t, FlavorJGRPP, configs, patch)
	if len(changes) != len(CatalogFor(FlavorJGRPP)) {
		var missing []string
		for _, d := range CatalogFor(FlavorJGRPP) {
			if !slices.Contains(changeIDs(changes), d.ID) {
				missing = append(missing, fmt.Sprintf("%s (patch %v, default %v)", d.ID, patch[d.ID], d.Default))
			}
		}
		t.Fatalf("%d of %d settings changed, not %v", len(changes), len(CatalogFor(FlavorJGRPP)), missing)
	}
	return changes
}

// quoteArg quotes a console argument that has blanks.
func quoteArg(v string) string {
	if v == "" || strings.ContainsAny(v, " \t") {
		return `"` + v + `"`
	}
	return v
}

func TestJGRPPCatalogDefinitions(t *testing.T) {
	t.Parallel()
	configs := jgrppConfigs(t)
	// The range of minutes_per_calendar_year depends on the running game.
	mustApplyFor(t, FlavorJGRPP, configs, map[string]any{"economy.timekeeping_units": "1"})
	s := startJGRPP(t, configs)
	defs := jgrppConsoleDefs()
	if len(defs) != 337 {
		t.Fatalf("%d settings are visible in the console, want 337", len(defs))
	}
	info := s.queryJGRPP("setting", jgrppConsoleIDs()...)

	for _, d := range defs {
		got, ok := info[d.ID]
		if !ok {
			continue
		}
		hasRange := got.min != "" && got.max != ""
		switch d.Type {
		case TypeBool:
			def := "0"
			if d.Default.(bool) {
				def = "1"
			}
			if got.min != "0" || got.max != "1" || got.def != def {
				t.Errorf("%s: JGRPP says min %s max %s def %s, want a boolean with default %s", d.ID, got.min, got.max, got.def, def)
			}
		case TypeInt:
			if !hasRange {
				t.Errorf("%s: JGRPP reports no range for an integer: %+v", d.ID, got)
				continue
			}
			min := got.min
			switch {
			case d.ID == idMinutesPerYear:
				// JGRPP accepts 0 to 10080 and the catalog 0 or 12 to 10080 (see
				// jgrppModified), because ChangeMinutesPerYear() changes 1 to 11.
				if min != "0" {
					t.Errorf("%s: JGRPP says min %s, want 0", d.ID, min)
				}
				min = strconv.Itoa(*d.Min)
			case got.zeroIsSpecial:
				if d.Step != nil && min != strconv.Itoa(*d.Step) {
					t.Errorf("%s: smallest non-zero value is %s, step is %d", d.ID, min, *d.Step)
				}
				if d.Step != nil {
					min = "0"
				}
			}
			if min != strconv.Itoa(*d.Min) || got.max != strconv.Itoa(*d.Max) || got.def != plain(d.Default) {
				t.Errorf("%s: JGRPP says min %s max %s def %s, catalog has %d %d %v", d.ID, min, got.max, got.def, *d.Min, *d.Max, d.Default)
			}
		case TypeEnum:
			def, err := strconv.Atoi(got.def)
			if err != nil {
				t.Errorf("%s: no default reported: %+v", d.ID, got)
				continue
			}
			first, numeric := strconv.Atoi(d.Options[0].Value)
			wantMin, wantMax := first, first+len(d.Options)-1
			wantDef := strconv.Itoa(def)
			if numeric != nil {
				wantMin, wantMax = 0, len(d.Options)-1
				if def < len(d.Options) {
					wantDef = d.Options[def].Value
				}
			}
			if d.ID == "game_creation.town_name" {
				wantMax = 255 // room for NewGRF town names
			}
			// Enums with gaps (such as difficulty.vehicle_breakdowns, whose values
			// are 0, 64, 1 and 2) have no range in the console.
			if hasRange && (got.min != strconv.Itoa(wantMin) || got.max != strconv.Itoa(wantMax)) {
				t.Errorf("%s: JGRPP says min %s max %s, want %d %d", d.ID, got.min, got.max, wantMin, wantMax)
			}
			if !hasRange {
				t.Logf("%s: no range in the console (def %s), %d options", d.ID, got.def, len(d.Options))
			}
			if d.Default != wantDef {
				t.Errorf("%s: JGRPP says def %s (%s), catalog has %v", d.ID, got.def, wantDef, d.Default)
			}
		default:
			if got.min != "" || got.def != "" {
				t.Errorf("%s: JGRPP says it is a number: %+v", d.ID, got)
			}
		}
	}

	// Every enum spelling and both ends of every range are understood.
	type probe struct{ id, value string }
	var probes []probe
	for _, d := range defs {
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
			probes = append(probes, probe{d.ID, v})
		}
	}
	for chunk := range slices.Chunk(probes, 100) {
		var commands []string
		for _, p := range chunk {
			commands = append(commands, "setting_newgame "+p.id+" "+quoteArg(p.value), "setting_newgame "+p.id)
		}
		output := s.run(commands...)
		var values []settingInfo
		for _, line := range output {
			if m := jgrppSettingLine.FindStringSubmatch(line); m != nil {
				values = append(values, settingInfo{value: m[2]})
			}
		}
		if len(values) != len(chunk) {
			t.Errorf("%d answers for %d settings:\n%s", len(values), len(chunk), strings.Join(output, "\n"))
			continue
		}
		for i, p := range chunk {
			if values[i].value != p.value {
				t.Errorf("%s: set %q, JGRPP has %q", p.id, p.value, values[i].value)
			}
		}
	}
}

func TestJGRPPLoadsPatchedConfigs(t *testing.T) {
	t.Parallel()
	configs := jgrppConfigs(t)
	patch := jgrppTestPatch()
	catalog := CatalogFor(FlavorJGRPP)
	if len(catalog) != 338 {
		t.Fatalf("%d settings in the catalog, want 338", len(catalog))
	}
	jgrppApplyAll(t, configs, patch)
	if v, _ := configs.Main.Get("version", "ini_version"); v != "8" {
		t.Fatalf("ini_version = %q, want 8", v)
	}
	s := startJGRPP(t, configs)
	info := s.queryJGRPP("setting", jgrppConsoleIDs()...)
	loaded := 0
	for _, d := range jgrppConsoleDefs() {
		if want := plain(mustNormalize(t, d, patch[d.ID])); info[d.ID].value != want {
			t.Errorf("%s (%s): JGRPP loaded %q, want %q", d.ID, d.File, info[d.ID].value, want)
		} else {
			loaded++
		}
	}
	t.Logf("JGRPP loaded %d of %d console-visible settings", loaded, len(jgrppConsoleDefs()))
}

func TestJGRPPLiveChanges(t *testing.T) {
	t.Parallel()
	configs := jgrppConfigs(t)
	s := startJGRPP(t, configs)
	before := s.queryJGRPP("setting", jgrppConsoleIDs()...)

	patch := jgrppTestPatch()
	changes := jgrppApplyAll(t, configs, patch)
	rejected := map[string]bool{}
	var sent []Change
	// The changes are in catalog order, which puts economy.timekeeping_units
	// before economy.minutes_per_calendar_year.
	for _, c := range changes {
		if c.Def.ID == idSavegameFormat {
			continue // not a console setting; it needs a restart anyway
		}
		command := c.RconCommand
		if c.Def.ApplyMode != ApplyLive {
			command = consoleCommand(c.Def, mustNormalize(t, c.Def, patch[c.Def.ID]))
		}
		output := strings.Join(s.run(command), "\n")
		rejected[c.Def.ID] = strings.Contains(output, "not available during network games")
		for _, complaint := range []string{"not a valid value", "unknown setting", "Usage:", "not found", "out of range", "Invalid"} {
			if strings.Contains(output, complaint) {
				t.Errorf("%s: %q was refused:\n%s", c.Def.ID, command, output)
			}
		}
		sent = append(sent, c)
	}
	time.Sleep(settle)
	after := s.queryJGRPP("setting", jgrppConsoleIDs()...)

	for _, c := range sent {
		id := c.Def.ID
		want := plain(mustNormalize(t, c.Def, patch[id]))
		wantRejected := c.Def.ApplyMode == ApplyNewGame && !slices.Contains(jgrppNotLive, id)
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

func TestJGRPPConsoleQuotingAndPasswords(t *testing.T) {
	t.Parallel()
	configs := jgrppConfigs(t)
	s := startJGRPP(t, configs)
	apply := func(id, value string) {
		t.Helper()
		for _, c := range mustApplyFor(t, FlavorJGRPP, configs, map[string]any{id: value}) {
			s.run(c.RconCommand)
		}
		d, _ := LookupFor(FlavorJGRPP, id)
		want := plain(mustNormalize(t, d, value))
		if got := s.queryJGRPP("setting", id)[id].value; got != want {
			t.Errorf("%s: JGRPP has %q, want %q", id, got, want)
		}
	}
	for _, v := range []string{
		`Say "hi"`, `"`, `""x""`, `back\slash`, `two \\ slashes`, `a\"b`, `\\"`, `# ; = ' *`,
		"Zürich 名前 🚂", strings.Repeat("n", maxServerNameBytes),
	} {
		apply("network.server_name", v)
	}
	for _, id := range []string{idServerPassword, idRconPassword, idSettingsPasswd} {
		apply(id, `  spaced "pw" \ `+"x  ")
		apply(id, "**")
		apply(id, `quote"`)
		apply(id, strings.Repeat("p", maxPasswordBytes))
		apply(id, "") // sent as *
	}
	// Values with blanks need the quotes of consoleCommand.
	for _, v := range []string{"all", "end of line only", "none", "end of line only", "all"} {
		apply(idTrainFlip, v)
	}
}

func TestJGRPPZstdSavegameHeader(t *testing.T) {
	t.Parallel()
	configs := jgrppConfigs(t)
	mustApplyFor(t, FlavorJGRPP, configs, map[string]any{idSavegameFormat: "zstd"})
	if got, _ := configs.Main.Get("misc", "savegame_format"); got != "zstd" {
		t.Fatalf("[misc] savegame_format = %q", got)
	}
	s := startJGRPP(t, configs)
	s.run("save zstdtest")

	// JGRPP compresses and writes the savegame in a thread.
	const rel = "save/zstdtest.sav"
	var last int64 = -1
	deadline := time.Now().Add(60 * time.Second)
	for {
		size, err := s.size(rel)
		if err == nil && size > 0 && size == last {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s was not written: size %d, %v", rel, size, err)
		}
		last = -1
		if err == nil {
			last = size
		}
		time.Sleep(500 * time.Millisecond)
	}

	header, err := s.head(rel, 8)
	if err != nil {
		t.Fatalf("read the header: %v", err)
	}
	t.Logf("header %q % x", header, header)
	if !bytes.HasPrefix(header, []byte("OTTS")) && binary.BigEndian.Uint16(header[4:6])&0x8000 == 0 {
		t.Errorf("header %q is neither zstd (OTTS) nor an extended savegame version", header)
	}
	if got := saves.DetectHeaderFlavor(header); got != saves.FlavorJGRPP {
		t.Errorf("DetectHeaderFlavor(%q) = %q, want %q", header, got, saves.FlavorJGRPP)
	}
}
