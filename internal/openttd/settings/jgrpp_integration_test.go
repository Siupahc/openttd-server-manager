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
	"cmp"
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
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ulikunitz/xz"

	"openttd-server-manager/internal/openttd/ini"
	"openttd-server-manager/internal/saves"
)

const (
	defaultJGRPPContainerBin = "/data/shared/openttd/jgrpp-0.74.0/openttd"

	idSavegameFormat = "misc.savegame_format"
	idSettingsPasswd = "network.settings_password"
	idTrainFlip      = "difficulty.train_flip_reverse_allowed"
)

// testServer is a running dedicated server.
type testServer struct {
	*server
	// size and head look at a file below the working directory of the server.
	size func(rel string) (int64, error)
	head func(rel string, n int) ([]byte, error)
	// stop quits the server, which otherwise happens at the end of the test.
	stop func()
}

// testTarget says how to start a server on this machine.
type testTarget struct {
	mode  string // "direct", "wsl" or "docker"
	bin   string
	image string
	// tarball is the host path of the release archive that docker mode extracts.
	tarball string
}

// binaryTarget starts the Linux binary bin, through WSL if the tests run on
// Windows. The test is skipped if that is not possible.
func binaryTarget(t *testing.T, bin string) testTarget {
	t.Helper()
	switch runtime.GOOS {
	case "linux":
		if _, err := os.Stat(bin); err != nil {
			t.Skipf("%s is not available: %v", bin, err)
		}
		return testTarget{mode: "direct", bin: bin}
	case "windows":
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "wsl", "sh", "-c", `test -x "$SERVER_BIN"`)
		cmd.Env = wslEnv(map[string]string{"SERVER_BIN": bin})
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("%s is not an executable of WSL: %v: %s", bin, err, out)
		}
		return testTarget{mode: "wsl", bin: bin}
	}
	t.Skipf("binaries cannot be tested on %s", runtime.GOOS)
	return testTarget{}
}

// requireImage skips the test if Docker or the image is not available.
func requireImage(t *testing.T, image string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", image).CombinedOutput(); err != nil {
		t.Skipf("docker image %s is not available: %v: %s", image, err, out)
	}
}

func jgrppTarget(t *testing.T) testTarget {
	t.Helper()
	if bin := os.Getenv("JGRPP_TEST_BIN"); bin != "" {
		return binaryTarget(t, bin)
	}
	image := cmp.Or(os.Getenv("OPENTTD_JGRPP_IMAGE"), os.Getenv("OPENTTD_TEST_IMAGE"), defaultImage)
	requireImage(t, image)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	target := testTarget{mode: "docker", image: image, tarball: os.Getenv("JGRPP_TEST_TARBALL")}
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

// wslEnv is the environment of a wsl command that passes vars on to the
// Linux side, which wsl.exe only does for the names listed in WSLENV.
func wslEnv(vars map[string]string) []string {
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
func startJGRPP(t *testing.T, configs *ini.ServerConfigs) *testServer {
	t.Helper()
	return startTarget(t, jgrppTarget(t), configs)
}

// startTarget runs a dedicated server with the given configs and returns once
// its first map is running.
func startTarget(t *testing.T, target testTarget, configs *ini.ServerConfigs) *testServer {
	t.Helper()
	id := "ottd-settings-it-" + randomHex(t, 6)
	files := map[string]*ini.File{"openttd": configs.Main, "private": configs.Private, "secrets": configs.Secrets}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	var (
		cmd       *exec.Cmd
		forceKill func()
		ts        = &testServer{}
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
		ts.size = func(rel string) (int64, error) {
			info, err := os.Stat(filepath.Join(dir, rel))
			if err != nil {
				return 0, err
			}
			return info.Size(), nil
		}
		ts.head = func(rel string, n int) ([]byte, error) {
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
		const script = `trap 'rm -rf "$SERVER_DIR"' EXIT
mkdir -p "$SERVER_DIR/save" && cd "$SERVER_DIR" &&
for f in openttd private secrets; do eval "printf %s \"\$CFG_$f\"" | base64 -d > $f.cfg; done &&
chmod 600 secrets.cfg &&
"$SERVER_BIN" -D -x -c "$SERVER_DIR/openttd.cfg" -d net=3 2>&1
`
		scriptPath := filepath.Join(t.TempDir(), "server.sh")
		if err := os.WriteFile(scriptPath, []byte(script), 0o644); err != nil {
			t.Fatal(err)
		}
		vars := map[string]string{"SERVER_BIN": target.bin, "SERVER_DIR": dir}
		for name, f := range files {
			vars["CFG_"+name] = base64.StdEncoding.EncodeToString(f.Bytes())
		}
		cmd = exec.CommandContext(ctx, "wsl", "sh", wslPath(scriptPath))
		cmd.Env = wslEnv(vars)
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
		ts.size = func(rel string) (int64, error) {
			out, err := sh("stat -c %s " + dir + "/" + rel)
			if err != nil {
				return 0, err
			}
			return strconv.ParseInt(strings.TrimSpace(out), 10, 64)
		}
		ts.head = func(rel string, n int) ([]byte, error) {
			out, err := sh(fmt.Sprintf("head -c %d %s/%s | base64 -w0", n, dir, rel))
			if err != nil {
				return nil, err
			}
			return base64.StdEncoding.DecodeString(strings.TrimSpace(out))
		}

	default: // docker
		script := "mkdir -p /tmp/srv && cd /tmp/srv &&\n"
		args := []string{"run", "--rm", "-i", "--name", id, "--network", "none", "--entrypoint", "/bin/sh", "-e", "SERVER_BIN=" + target.bin}
		if target.tarball != "" {
			tarPath := decompressXZTar(t, target.tarball)
			// OpenGFX comes from the image, where its own OpenTTD looks for it.
			script += `mkdir -p /tmp/jgrpp && tar -xf /jgrpp.tar -C /tmp/jgrpp --strip-components=1 &&
mkdir -p /tmp/jgrpp/baseset && ln -sf /usr/share/games/openttd/baseset/* /tmp/jgrpp/baseset/ &&
`
			args = append(args, "-v", tarPath+":/jgrpp.tar:ro")
		}
		script += `for f in openttd private secrets; do eval "printf %s \"\$CFG_$f\"" | base64 -d > $f.cfg; done &&
exec "$SERVER_BIN" -D -x -c /tmp/srv/openttd.cfg -d net=3 2>&1`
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
		ts.size = func(rel string) (int64, error) {
			out, err := sh("stat -c %s /tmp/srv/" + rel)
			if err != nil {
				return 0, err
			}
			return strconv.ParseInt(strings.TrimSpace(out), 10, 64)
		}
		ts.head = func(rel string, n int) ([]byte, error) {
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
	cmd.Stderr = cmd.Stdout // OpenTTD writes its debug output there
	if err := cmd.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	s := &server{t: t, name: id, stdin: stdin, lines: make(chan string, 10000)}
	ts.server = s
	go func() {
		defer close(s.lines)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			s.lines <- strings.TrimRight(scanner.Text(), "\r")
		}
	}()
	// Tests that start several servers one after the other stop them early.
	ts.stop = sync.OnceFunc(func() {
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
			// In WSL, the trap of the script removed the directory.
		case <-time.After(60 * time.Second):
			forceKill()
			t.Errorf("server did not quit")
		}
	})
	t.Cleanup(ts.stop)

	s.waitFor(mapReady)
	time.Sleep(settle)
	return ts
}

// jgrppConfigs generates configs for the newest JGRPP release.
func jgrppConfigs(t *testing.T) *ini.ServerConfigs {
	t.Helper()
	return testConfigs(t, newestJGRPP)
}

func TestJGRPPMatchesCatalog(t *testing.T) {
	t.Parallel()
	checkRelease(t, newestJGRPP, jgrppTarget(t))
}

func TestJGRPPConsoleQuotingAndPasswords(t *testing.T) {
	t.Parallel()
	configs := jgrppConfigs(t)
	s := startJGRPP(t, configs)
	apply := func(id, value string) {
		t.Helper()
		for _, c := range mustApplyFor(t, newestJGRPP, configs, map[string]any{id: value}) {
			s.run(c.RconCommand)
		}
		d, _ := LookupFor(newestJGRPP, id)
		want := plain(mustNormalize(t, d, value))
		if got := s.query("setting", id)[id].value; got != want {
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
	mustApplyFor(t, newestJGRPP, configs, map[string]any{idSavegameFormat: "zstd"})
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
