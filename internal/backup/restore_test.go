package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"openttd-server-manager/internal/openttd/ini"
)

const craftedName = "backup-crafted.tar.gz"

// snapshot returns every entry below dir with the content of the files.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries := map[string]string{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			entries[p+"/"] = ""
			return nil
		}
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p)))
		entries[p] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func loadConfig(t *testing.T, dir, name string) *ini.File {
	t.Helper()
	f, err := ini.LoadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

type entry struct {
	name     string
	content  string
	typeflag byte // 0 means a regular file
	link     string
}

func tarGz(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Typeflag: e.typeflag, Linkname: e.link, Mode: 0o640}
		if hdr.Typeflag == 0 {
			hdr.Typeflag = tar.TypeReg
			hdr.Size = int64(len(e.content))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("header %q: %v", e.name, err)
		}
		if hdr.Size > 0 {
			if _, err := tw.Write([]byte(e.content)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func install(t *testing.T, s *Store, data []byte) {
	t.Helper()
	write(t, filepath.Join(s.dir, serverID), craftedName, string(data))
}

// liveServer is a server directory that a rejected restore must leave alone.
func liveServer(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "server")
	write(t, dir, "openttd.cfg", "[version]\nini_version = 7\n[network]\nserver_port = 3980\n")
	write(t, dir, "secrets.cfg", "live secret")
	write(t, dir, "save/live.sav", "live save")
	write(t, dir, "scenario/live.scn", "live scenario")
	write(t, dir, "newgrf/live.grf", "live grf")
	return dir
}

func TestRestoreRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newStore(t)
	dir := filepath.Join(t.TempDir(), "server")
	write(t, dir, "openttd.cfg", "[version]\nini_version = 7\n\n[difficulty]\nmax_no_competitors = 3\n\n"+
		"[network]\nserver_name = Old Name\nserver_port = 3979\nserver_admin_port = 14000\n"+
		"server_admin_chat = false\nallow_insecure_admin_login = true\n")
	write(t, dir, "private.cfg", "[server_bind_addresses]\n127.0.0.1\n\n[network]\nclient_name = old\n")
	write(t, dir, "secrets.cfg", "old secret")
	write(t, dir, "save/game.sav", "game v1")
	write(t, dir, "save/sub/deep.sav", "deep")
	write(t, dir, "save/autosave/auto0.sav", "auto")
	write(t, dir, "scenario/map.scn", "map v1")
	write(t, dir, "newgrf/a.grf", "grf v1")

	backup, err := s.Create(ctx, serverID, "Server", dir, false, 0)
	if err != nil {
		t.Fatal(err)
	}

	write(t, dir, "openttd.cfg", "[version]\nini_version = 7\n\n[difficulty]\nmax_no_competitors = 9\n\n"+
		"[network]\nserver_name = New Name\nserver_port = 3985\nserver_admin_port = 14005\n"+
		"server_admin_chat = true\nallow_insecure_admin_login = false\n")
	write(t, dir, "private.cfg", "[server_bind_addresses]\n0.0.0.0\n\n[network]\nclient_name = new\n")
	write(t, dir, "secrets.cfg", "new secret")
	write(t, dir, "save/game.sav", "game v2")
	write(t, dir, "save/stale.sav", "stale")
	if err := os.RemoveAll(filepath.Join(dir, "save", "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "scenario")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "newgrf/a.grf", "grf v2")
	write(t, dir, "newgrf/b.grf", "extra")
	write(t, dir, "logs/openttd.log", "log")

	result, err := s.Restore(ctx, serverID, backup.Name, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"newgrf/a.grf", "openttd.cfg", "private.cfg", "save/game.sav", "save/sub/deep.sav", "scenario/map.scn"}
	if result.BackupName != backup.Name || !slices.Equal(result.RestoredFiles, want) {
		t.Fatalf("result = %+v, want files %v", result, want)
	}

	for name, content := range map[string]string{
		"save/game.sav":     "game v1",
		"save/sub/deep.sav": "deep",
		"scenario/map.scn":  "map v1",
		"newgrf/a.grf":      "grf v1",
		"secrets.cfg":       "new secret",
		"logs/openttd.log":  "log",
	} {
		if got := read(t, dir, name); got != content {
			t.Errorf("%s = %q, want %q", name, got, content)
		}
	}
	got := snapshot(t, dir)
	for _, gone := range []string{"save/stale.sav", "save/autosave/auto0.sav", "newgrf/b.grf"} {
		if _, ok := got[gone]; ok {
			t.Errorf("%s still exists", gone)
		}
	}
	for p := range maps.Keys(got) {
		if strings.Contains(p, ".tmp-") {
			t.Errorf("leftover %s", p)
		}
	}

	main := loadConfig(t, dir, "openttd.cfg")
	for _, c := range []struct{ section, key, want string }{
		{"difficulty", "max_no_competitors", "3"},
		{"network", "server_name", "Old Name"},
		{"network", "server_port", "3985"},
		{"network", "server_admin_port", "14005"},
		{"network", "server_admin_chat", "true"},
		{"network", "allow_insecure_admin_login", "false"},
		{"version", "ini_version", "7"},
	} {
		if v, _ := main.Get(c.section, c.key); v != c.want {
			t.Errorf("%s.%s = %q, want %q", c.section, c.key, v, c.want)
		}
	}
	private := loadConfig(t, dir, "private.cfg")
	if lines := private.RawLines("server_bind_addresses"); !slices.Equal(lines, ini.BindAddresses()) {
		t.Errorf("bind addresses = %q", lines)
	}
	if v, _ := private.Get("network", "client_name"); v != "old" {
		t.Errorf("client_name = %q", v)
	}
}

func TestRestoreWithoutCurrentFiles(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	install(t, s, tarGz(t,
		entry{name: "openttd.cfg", content: "[network]\nserver_port = 3979\n"},
		entry{name: "save/", typeflag: tar.TypeDir},
		entry{name: "save/a.sav", content: "a"},
	))
	dir := t.TempDir()
	if _, err := s.Restore(context.Background(), serverID, craftedName, dir); err != nil {
		t.Fatal(err)
	}
	main := loadConfig(t, dir, "openttd.cfg")
	if v, _ := main.Get("version", "ini_version"); v != "7" {
		t.Errorf("ini_version = %q", v)
	}
	if v, _ := main.Get("network", "server_port"); v != "3979" {
		t.Errorf("server_port = %q", v)
	}
	if got := read(t, dir, "save/a.sav"); got != "a" {
		t.Errorf("save = %q", got)
	}
}

func TestRestoreEmptiesUnarchivedDirectories(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	install(t, s, tarGz(t, entry{name: "save/a.sav", content: "a"}))
	dir := liveServer(t)
	config := read(t, dir, "openttd.cfg")
	if _, err := s.Restore(context.Background(), serverID, craftedName, dir); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"./": "", "openttd.cfg": config, "secrets.cfg": "live secret",
		"save/": "", "save/a.sav": "a", "scenario/": "", "newgrf/": "",
	}
	if got := snapshot(t, dir); !maps.Equal(got, want) {
		t.Errorf("server directory = %q", got)
	}
}

func TestRestoreIgnoresSecretsAndManifest(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	install(t, s, tarGz(t,
		entry{name: "secrets.cfg", content: "evil"},
		entry{name: "save/secrets.cfg", content: "evil"},
		entry{name: "save/Secrets.CFG.bak", content: "evil"},
		entry{name: "manifest.json", content: "{}"},
		entry{name: "save/a.sav", content: "a"},
	))
	dir := liveServer(t)
	result, err := s.Restore(context.Background(), serverID, craftedName, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.RestoredFiles, []string{"save/a.sav"}) {
		t.Errorf("restored %v", result.RestoredFiles)
	}
	if got := read(t, dir, "secrets.cfg"); got != "live secret" {
		t.Errorf("secrets.cfg = %q", got)
	}
	for p, content := range snapshot(t, dir) {
		if content == "evil" {
			t.Errorf("%s was written", p)
		}
	}
}

func TestRestoreRejectsMaliciousArchives(t *testing.T) {
	t.Parallel()
	good := entry{name: "save/good.sav", content: "good"}
	bad := func(name string) []entry { return []entry{good, {name: name, content: "evil"}} }
	cases := map[string][]entry{
		"traversal":        bad("../escape.txt"),
		"nested traversal": bad("save/../../escape.txt"),
		"inner traversal":  bad("save/../secrets.cfg"),
		"absolute":         bad("/etc/passwd"),
		"backslash":        bad(`save\..\..\escape.txt`),
		"drive letter":     bad("C:/escape.txt"),
		"control char":     bad("save/a\nb.sav"),
		"dot prefix":       bad("./save/a.sav"),
		"unexpected file":  bad("evil.txt"),
		"unexpected dir":   bad("logs/evil.log"),
		"dir name as file": bad("save"),
		"config subpath":   bad("openttd.cfg/x"),
		"duplicate":        bad("save/good.sav"),
		"file as dir":      bad("save/good.sav/x"),
		"symlink":          {good, {name: "save/link", typeflag: tar.TypeSymlink, link: "../secrets.cfg"}},
		"secrets symlink":  {good, {name: "secrets.cfg", typeflag: tar.TypeSymlink, link: "/etc/passwd"}},
		"hardlink":         {good, {name: "save/link", typeflag: tar.TypeLink, link: "secrets.cfg"}},
		"fifo":             {good, {name: "save/fifo", typeflag: tar.TypeFifo}},
		"only secrets":     {{name: "secrets.cfg", content: "evil"}},
		"empty":            {},
		"huge config":      {good, {name: "openttd.cfg", content: strings.Repeat("#", maxConfigBytes+1)}},
	}
	many := make([]entry, maxRestoreFiles+1)
	for i := range many {
		many[i] = entry{name: fmt.Sprintf("save/%d.sav", i)}
	}
	cases["too many files"] = many

	archives := map[string][]byte{"not gzip": []byte("garbage")}
	for name, entries := range cases {
		archives[name] = tarGz(t, entries...)
	}
	valid := tarGz(t, good)
	archives["truncated"] = valid[:len(valid)-12]
	corrupt := slices.Clone(valid)
	corrupt[len(corrupt)-5] ^= 0xff // checksum
	archives["bad checksum"] = corrupt

	// A header announcing more content than allowed.
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if err := tar.NewWriter(gz).WriteHeader(&tar.Header{
		Name: "save/big.sav", Typeflag: tar.TypeReg, Size: maxRestoreBytes + 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	archives["too large"] = buf.Bytes()

	for name, data := range archives {
		t.Run(name, func(t *testing.T) {
			s, _ := newStore(t)
			install(t, s, data)
			dir := liveServer(t)
			before := snapshot(t, filepath.Dir(dir))

			result, err := s.Restore(context.Background(), serverID, craftedName, dir)
			if !errors.Is(err, ErrInvalidArchive) {
				t.Fatalf("error = %v, want ErrInvalidArchive", err)
			}
			if result.RestoredFiles == nil || len(result.RestoredFiles) != 0 {
				t.Errorf("restored files = %#v", result.RestoredFiles)
			}
			if after := snapshot(t, filepath.Dir(dir)); !maps.Equal(before, after) {
				t.Errorf("directory changed: %q", after)
			}
		})
	}
}

func TestRestoreErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newStore(t)
	dir := liveServer(t)
	before := snapshot(t, dir)

	check := func(id, name, serverDir string, want error) {
		t.Helper()
		if _, err := s.Restore(ctx, id, name, serverDir); !errors.Is(err, want) {
			t.Errorf("Restore(%q, %q) = %v, want %v", id, name, err, want)
		}
	}
	check(serverID, "backup-missing.tar.gz", dir, ErrNotFound)
	check(serverID, "../backup-x.tar.gz", dir, ErrInvalidName)
	check(serverID, "secrets.cfg", dir, ErrInvalidName)
	check("../x", craftedName, dir, ErrInvalidInput)
	check(serverID, craftedName, "", ErrInvalidInput)

	install(t, s, tarGz(t, entry{name: "save/a.sav", content: "a"}))
	check(serverID, craftedName, filepath.Join(t.TempDir(), "missing"), ErrNotFound)

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Restore(cancelled, serverID, craftedName, dir); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled restore = %v", err)
	}
	if after := snapshot(t, dir); !maps.Equal(before, after) {
		t.Errorf("directory changed: %q", after)
	}
}

func TestSwapInRollsBack(t *testing.T) {
	t.Parallel()
	dir := liveServer(t)
	staging := restorePrefix + "x"
	write(t, dir, staging+"/new/save/a.sav", "a")
	write(t, dir, staging+"/old/keep", "")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	// The directories are swapped first; moving openttd.cfg aside then fails,
	// because a non-empty directory is in the way.
	write(t, dir, staging+"/old/openttd.cfg/block", "")
	before := snapshot(t, dir)
	if err := swapIn(root, staging, []string{"openttd.cfg", "save/a.sav"}); err == nil {
		t.Fatal("swap succeeded")
	} else if errors.Is(err, errRollback) {
		t.Fatalf("rollback failed: %v", err)
	}
	after := snapshot(t, dir)
	// Empty directories prepared inside the staging area do not matter.
	maps.DeleteFunc(after, func(p, _ string) bool { return strings.HasPrefix(p, staging+"/new/") })
	maps.DeleteFunc(before, func(p, _ string) bool { return strings.HasPrefix(p, staging+"/new/") })
	if !maps.Equal(before, after) {
		t.Errorf("not rolled back: %q", after)
	}
}
