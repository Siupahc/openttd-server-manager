package newgrf

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"openttd-server-manager/internal/openttd/ini"
)

// imageEnv names a Docker image with OpenTTD 15.3 and a base graphics set.
// Without it the tests against the real binary are skipped.
const imageEnv = "OPENTTD_TEST_IMAGE"

func dockerImage(t *testing.T) string {
	t.Helper()
	image := os.Getenv(imageEnv)
	if image == "" {
		t.Skipf("set %s to test against a real OpenTTD", imageEnv)
	}
	return image
}

func docker(t *testing.T, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// runOpenTTD starts a dedicated server on a copy of serverDir with the given
// [newgrf] lines, lets it save its configuration on exit and returns the
// [newgrf] lines it wrote, along with its output.
func runOpenTTD(t *testing.T, image, serverDir string, lines []string) ([]string, string) {
	t.Helper()
	cfg := ini.New()
	if err := cfg.Set("version", "ini_version", "7"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetRawLines("newgrf", lines); err != nil {
		t.Fatal(err)
	}
	if err := cfg.WriteFile(filepath.Join(serverDir, "openttd.cfg"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Copied into the container, so that file names are case sensitive.
	const script = `cp -r /work /tmp/srv && cd /tmp/srv &&
		(sleep 10; echo quit) | timeout 60 openttd -D 127.0.0.1:3979 -c /tmp/srv/openttd.cfg -d grf=1 2>&1
		cp /tmp/srv/openttd.cfg /work/openttd.out.cfg`
	out := docker(t, "run", "--rm", "--network", "none", "--user", "0:0", "-v", serverDir+":/work",
		"--entrypoint", "sh", image, "-c", script)
	written, err := ini.LoadFile(filepath.Join(serverDir, "openttd.out.cfg"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var got []string
	for _, line := range written.RawLines("newgrf") {
		// OpenTTD writes a blank after the "=" of an empty value.
		got = append(got, strings.TrimRight(line, " "))
	}
	return got, out
}

// realGRF copies a NewGRF shipped with OpenTTD or OpenGFX out of the image and
// gives it a GRF ID that is not reserved for system NewGRFs.
func realGRF(t *testing.T, image, path, grfid string) []byte {
	t.Helper()
	dir := t.TempDir()
	docker(t, "run", "--rm", "--user", "0:0", "-v", dir+":/out", "--entrypoint", "cp", image, path, "/out/real.grf")
	data, err := os.ReadFile(filepath.Join(dir, "real.grf"))
	if err != nil {
		t.Fatal(err)
	}
	// Walk the pseudo sprites up to Action 8.
	for at := containerHeaderLen + 1; at+11 <= len(data); {
		size := int(data[at]) | int(data[at+1])<<8 | int(data[at+2])<<16 | int(data[at+3])<<24
		if data[at+4] != pseudoSprite || size == 0 {
			break
		}
		if data[at+5] == actionInfo && size > 6 {
			copy(data[at+7:at+11], grfid)
			return data
		}
		at += 5 + size
	}
	t.Fatalf("no Action 8 found in %s", path)
	return nil
}

// TestAgainstOpenTTD compares checksums, file names and accepted files with
// what OpenTTD itself makes of the same NewGRFs.
func TestAgainstOpenTTD(t *testing.T) {
	image := dockerImage(t)
	s, _ := newStore(t)

	v1 := buildV1(action8(8, "TST1", "Minimal v1", "container 1"))
	v2 := buildV2(spriteSection(), []byte("\x14\x00"), action8(8, "TST2", "ÞMinimal v2 — ü", "container 2"))
	extra := realGRF(t, image, "/opt/openttd/baseset/opengfx-8.0/ogfxe_extra.grf", "REAL")
	base := realGRF(t, image, "/opt/openttd/baseset/openttd.grf", "BASE")
	tarred := buildTar(t,
		member{name: "My_Pack-1.0/", typeflag: tar.TypeDir},
		member{name: "My_Pack-1.0/Inner V1.GRF", data: buildV1(action8(7, "TAR1", "Tarred v1", ""))},
		member{name: "My_Pack-1.0/inner_v2.grf", data: buildV2(spriteSection(), action8(8, "TAR2", "Tarred v2", ""))},
		member{name: "My_Pack-1.0/" + strings.Repeat("x", 110) + "/deep.grf", data: buildV1(action8(8, "TAR3", "Deep", ""))},
	)

	var items []Item
	for _, f := range []struct {
		name string
		data []byte
	}{
		{"minimal_v1.grf", v1}, {"Minimal V2.grf", v2}, {"ogfx_extra.grf", extra}, {"base.grf", base},
		{"Test Pack.TAR", tarred},
	} {
		items = append(items, upload(t, s, f.name, f.data)...)
	}
	var entries []ActiveEntry
	for i, item := range items {
		entries = append(entries, active(item, uint32(i), 4294967295))
	}
	entries[0].Params = nil

	server := t.TempDir()
	want, err := s.SyncToServer(server, entries)
	if err != nil {
		t.Fatal(err)
	}

	// Given file names only, OpenTTD works out GRF IDs and checksums itself.
	var bare []string
	for _, line := range want {
		at := len(line) - len(strings.TrimPrefix(line, `"`))
		bare = append(bare, line[:at]+line[at+len("GRFID123|")+32+len("|"):])
	}
	t.Logf("lines without checksums:\n%s", strings.Join(bare, "\n"))
	got, out := runOpenTTD(t, image, server, bare)
	if !slices.Equal(got, want) {
		t.Errorf("OpenTTD computed:\n%s\nwant:\n%s\noutput:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), out)
	} else {
		t.Logf("OpenTTD agrees:\n%s", strings.Join(got, "\n"))
	}

	// Our own lines are read back unchanged and every NewGRF gets loaded.
	got, out = runOpenTTD(t, image, server, want)
	if !slices.Equal(got, want) {
		t.Errorf("OpenTTD rewrote our lines as:\n%s\noutput:\n%s", strings.Join(got, "\n"), out)
	}
	for _, item := range items {
		if !strings.Contains(out, "set "+item.GRFID) {
			t.Errorf("%s (%s) was not loaded:\n%s", item.GRFID, item.Name, out)
		}
	}

	// ParseConfigLines understands what OpenTTD writes.
	for i, e := range s.ParseConfigLines(got) {
		if e.GRFID != entries[i].GRFID || e.MD5 != entries[i].MD5 || !slices.Equal(e.Params, entries[i].Params) {
			t.Errorf("parsed entry %d = %+v, want %+v", i, e, entries[i])
		}
	}
}

// TestOpenTTDRejectsWhatWeReject makes sure the parser is not needlessly
// strict.
func TestOpenTTDRejectsWhatWeReject(t *testing.T) {
	image := dockerImage(t)
	graphicsFirst := buildV1(action8(8, "BAD1", "n", ""))
	graphicsFirst[9] = 0x01

	server := t.TempDir()
	dir := filepath.Join(server, "newgrf")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	valid := buildV1(action8(8, "GOOD", "n", ""))
	files := map[string][]byte{
		"good.grf":     valid,
		"graphics.grf": graphicsFirst,
		"version.grf":  buildV1(action8(9, "BAD2", "n", "")),
		"system.grf":   buildV1(action8(8, "\xffAD3", "n", "")),
		"zero.grf":     buildV1(action8(8, "\x00\x00\x00\x00", "n", "")),
		"dot.tar":      buildTar(t, member{name: "./a.grf", data: buildV1(action8(8, "BAD4", "n", ""))}),
		"long.tar": buildTar(t, member{name: strings.Repeat("n", 150) + ".grf",
			data: buildV1(action8(8, "BAD5", "n", "")), format: tar.FormatPAX}),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
		var err error
		if strings.HasSuffix(name, extTar) {
			_, err = ParseArchive(bytes.NewReader(data), int64(len(data)))
		} else {
			_, err = Parse(data)
		}
		if (err == nil) != (name == "good.grf") {
			t.Errorf("%s: our parser says %v", name, err)
		}
	}
	lines := []string{
		"good.grf =", "graphics.grf =", "version.grf =", "system.grf =", "zero.grf =", "dot.tar/./a.grf =",
		"long.tar/" + strings.Repeat("n", 150) + ".grf =",
	}
	got, out := runOpenTTD(t, image, server, lines)
	want := []string{"474F4F44|" + md5Of(valid) + "|good.grf ="}
	if !slices.Equal(got, want) {
		t.Errorf("OpenTTD accepted:\n%s\nwant:\n%s\noutput:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), out)
	}
}
