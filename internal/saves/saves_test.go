package saves

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"
)

func newStore(t *testing.T, maxUpload int64) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := NewStore(dir, maxUpload)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return s, dir
}

func writeFile(t *testing.T, dir, rel, content string, modTime time.Time) string {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
	if !modTime.IsZero() {
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// entries returns the names in a directory, including dotfiles.
func entries(t *testing.T, dir string) []string {
	t.Helper()
	list, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range list {
		names = append(names, e.Name())
	}
	return names
}

func paths(files []SaveFile) []string {
	out := []string{}
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
}

func save(body string) string { return "OTTX\x01\x02\x03\x04" + body }

// operations runs every method taking a canonical path.
func operations(s *Store, path string) map[string]error {
	_, statErr := s.Stat(path)
	f, _, openErr := s.Open(path)
	if f != nil {
		f.Close()
	}
	_, renameErr := s.Rename(path, "renamed")
	deleteErr := s.Delete(path)
	_, launchErr := s.AbsPathForLaunch(path)
	return map[string]error{
		"Stat": statErr, "Open": openErr, "Rename": renameErr,
		"Delete": deleteErr, "AbsPathForLaunch": launchErr,
	}
}

func TestNewStore(t *testing.T) {
	if _, err := NewStore("", 0); err == nil {
		t.Error("empty server directory accepted")
	}
	for _, max := range []int64{0, -1} {
		s, err := NewStore("relative/./dir/", max)
		if err != nil {
			t.Fatal(err)
		}
		if s.maxUpload != DefaultMaxUploadBytes {
			t.Errorf("maxUpload = %d", s.maxUpload)
		}
		if !filepath.IsAbs(s.dir) || s.dir != filepath.Clean(s.dir) {
			t.Errorf("dir = %q", s.dir)
		}
	}
	s, _ := newStore(t, math.MaxInt64)
	if _, err := s.Upload("a.sav", strings.NewReader(save("x")), false); err != nil {
		t.Errorf("upload with maximal limit: %v", err)
	}
}

func TestValidateFilename(t *testing.T) {
	valid := []string{
		"a.sav", "My Game, 1st Jan 1950.sav", "Zürich 東京.sav", "a.b.sav", "console.sav",
		"COM0.sav", "COM10.sav", strings.Repeat("a", 124) + ".sav",
	}
	for _, name := range valid {
		if err := ValidateFilename(name, ".sav"); err != nil {
			t.Errorf("ValidateFilename(%q) = %v", name, err)
		}
	}
	invalid := []string{
		"", ".", "..", ".sav", ".hidden.sav", "a", "a.scn", "a.SAV", "a.sav.bak", "asav",
		"a/b.sav", `a\b.sav`, "/a.sav", `\a.sav`, "../a.sav", "C:a.sav", "a:stream.sav",
		"a\x00.sav", "a\n.sav", "a\t.sav", "a\x7f.sav", "a\u0085.sav", "a\u2028.sav",
		`a".sav`, "a;b.sav", " a.sav", "a.sav ", "\u00a0a.sav", "a\xff.sav",
		"CON.sav", "con.sav", "Prn.sav", "AUX.sav", "nul.sav", "COM1.sav", "com9.sav",
		"LPT1.sav", "lpt9.sav", "CON .sav", strings.Repeat("a", 125) + ".sav",
		strings.Repeat("é", 63) + ".sav",
	}
	for _, name := range invalid {
		if err := ValidateFilename(name, ".sav"); !errors.Is(err, ErrInvalidName) {
			t.Errorf("ValidateFilename(%q) = %v, want ErrInvalidName", name, err)
		}
	}
	if err := ValidateFilename("europe.scn", ".scn"); err != nil {
		t.Errorf("scenario: %v", err)
	}
	for _, ext := range []string{"", ".cfg"} {
		if err := ValidateFilename("secrets.cfg", ext); !errors.Is(err, ErrInvalidName) {
			t.Errorf("extension %q: %v", ext, err)
		}
	}
}

func TestValidateSaveNowName(t *testing.T) {
	valid := map[string]string{
		"foo": "foo", "foo.sav": "foo", "foo.SAV": "foo", "  foo.Sav \n": "foo",
		"foo.sav.sav": "foo", "foo .sav": "foo", "my game 2": "my game 2",
		"v1.2": "v1.2", "map.scn": "map.scn",
	}
	for raw, want := range valid {
		stem, path, err := ValidateSaveNowName(raw)
		if err != nil || stem != want || path != want+".sav" {
			t.Errorf("ValidateSaveNowName(%q) = %q, %q, %v; want stem %q", raw, stem, path, err, want)
		}
	}
	invalid := []string{
		"", "   ", ".sav", " .SAV", ".", "..", ".hidden", "../x", "a/b", `a\b`, "c:x",
		`a"b`, "a'b", "a;quit", "a`b", "a$b", "a%b", "a\nquit", "a\rb", "a\x00b",
		"a\u2029b", "con", "NUL.sav", strings.Repeat("a", 125),
	}
	for _, raw := range invalid {
		stem, path, err := ValidateSaveNowName(raw)
		if !errors.Is(err, ErrInvalidName) || stem != "" || path != "" {
			t.Errorf("ValidateSaveNowName(%q) = %q, %q, %v; want ErrInvalidName", raw, stem, path, err)
		}
	}
}

func TestResolve(t *testing.T) {
	s, dir := newStore(t, 0)
	cases := []struct {
		in, rel, name string
		kind          Kind
	}{
		{"foo.sav", "save/foo.sav", "foo.sav", KindManual},
		{"autosave/auto1.sav", "save/autosave/auto1.sav", "auto1.sav", KindAutosave},
		{"scenario/europe.scn", "scenario/europe.scn", "europe.scn", KindScenario},
	}
	check := func() {
		t.Helper()
		for _, c := range cases {
			abs, kind, name, err := s.Resolve(c.in)
			want := filepath.Join(dir, filepath.FromSlash(c.rel))
			if err != nil || abs != want || kind != c.kind || name != c.name {
				t.Errorf("Resolve(%q) = %q, %q, %q, %v", c.in, abs, kind, name, err)
			}
		}
	}
	check() // nothing exists
	for _, c := range cases {
		writeFile(t, dir, c.rel, save(""), time.Time{})
	}
	check()

	missing, err := NewStore(filepath.Join(dir, "nope"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := missing.Resolve("foo.sav"); err != nil {
		t.Errorf("missing server directory: %v", err)
	}
}

func TestPathTraversal(t *testing.T) {
	s, dir := newStore(t, 0)
	secret := writeFile(t, dir, "secrets.cfg", "secret", time.Time{})
	writeFile(t, dir, "openttd.cfg", "config", time.Time{})
	writeFile(t, dir, "save/.hidden.sav", save(""), time.Time{})
	writeFile(t, dir, "save/autosave/a.sav", save(""), time.Time{})

	attacks := []string{
		"", ".", "..", "../openttd.cfg", "autosave/../../secrets.cfg", "../secrets.cfg",
		"foo/bar.sav", `\foo.sav`, "/foo.sav", "/etc/passwd", "foo.sav/", ".hidden.sav",
		"save/foo.sav", "autosave/", "autosave", "scenario/", "autosave//a.sav",
		"autosave/x/a.sav", "autosave/..", `autosave\a.sav`, "./a.sav", "AUTOSAVE/a.sav",
		"scenario/a.sav", "europe.scn", "autosave/a.scn", "../x.sav", "scenario/../x.scn",
		"CON.sav", "autosave/NUL.sav", "a\x00.sav", "a.sav\x00", "a\x1b.sav",
		"C:/a.sav", `C:\a.sav`, "openttd.cfg",
	}
	for _, path := range attacks {
		if abs, _, _, err := s.Resolve(path); !errors.Is(err, ErrInvalidName) || abs != "" {
			t.Errorf("Resolve(%q) = %q, %v; want ErrInvalidName", path, abs, err)
		}
		for op, err := range operations(s, path) {
			if !errors.Is(err, ErrInvalidName) {
				t.Errorf("%s(%q) = %v; want ErrInvalidName", op, path, err)
			}
		}
	}
	for _, name := range []string{"../secrets.cfg", "../x.sav", "a/b.sav", `a\b.sav`, "/x.sav", ".x.sav"} {
		if _, err := s.Upload(name, strings.NewReader(save("evil")), true); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Upload(%q) = %v", name, err)
		}
		if _, err := s.Rename("autosave/a.sav", name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Rename to %q = %v", name, err)
		}
	}
	if got := readFile(t, secret); got != "secret" {
		t.Errorf("secrets.cfg = %q", got)
	}
}

func TestSymlinkedFiles(t *testing.T) {
	s, dir := newStore(t, 0)
	outside := writeFile(t, t.TempDir(), "outside.sav", save("outside"), time.Time{})
	inside := writeFile(t, dir, "secrets.cfg", "secret", time.Time{})
	writeFile(t, dir, "save/real.sav", save(""), time.Time{})
	symlink(t, outside, filepath.Join(dir, "save", "out.sav"))
	symlink(t, inside, filepath.Join(dir, "save", "in.sav"))
	symlink(t, filepath.Join("..", "secrets.cfg"), filepath.Join(dir, "save", "rel.sav"))
	symlink(t, filepath.Join(dir, "gone"), filepath.Join(dir, "save", "dangling.sav"))
	symlink(t, outside, filepath.Join(dir, "save", "autosave", "out.sav"))

	files, err := s.List()
	if err != nil || !slices.Equal(paths(files), []string{"real.sav"}) {
		t.Fatalf("List = %v, %v", paths(files), err)
	}
	if _, ok, err := s.LatestAutosave(); ok || err != nil {
		t.Errorf("LatestAutosave = %v, %v", ok, err)
	}
	for _, path := range []string{"out.sav", "in.sav", "rel.sav", "dangling.sav", "autosave/out.sav"} {
		if _, _, _, err := s.Resolve(path); !errors.Is(err, ErrNotFound) {
			t.Errorf("Resolve(%q) = %v", path, err)
		}
		for op, err := range operations(s, path) {
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("%s(%q) = %v", op, path, err)
			}
		}
	}

	// Neither renaming nor uploading writes through a link.
	if _, err := s.Rename("real.sav", "dangling"); !errors.Is(err, ErrAlreadyExists) {
		t.Errorf("Rename onto link = %v", err)
	}
	if _, err := s.Upload("out.sav", strings.NewReader(save("new")), false); !errors.Is(err, ErrAlreadyExists) {
		t.Errorf("Upload onto link = %v", err)
	}
	if _, err := s.Upload("out.sav", strings.NewReader(save("new")), true); err != nil {
		t.Errorf("Upload replacing link = %v", err)
	}
	if got := readFile(t, outside); got != save("outside") {
		t.Errorf("link target changed: %q", got)
	}
	if _, err := s.Stat("out.sav"); err != nil {
		t.Errorf("replaced link: %v", err)
	}
}

func TestSymlinkedDirectories(t *testing.T) {
	for _, linked := range []string{"save", "save/autosave", "scenario"} {
		for _, where := range []string{"outside", "inside"} {
			t.Run(linked+" "+where, func(t *testing.T) {
				s, dir := newStore(t, 0)
				target := t.TempDir()
				if where == "inside" {
					target = filepath.Join(dir, "other")
				}
				a := writeFile(t, target, "a.sav", save(""), time.Time{})
				writeFile(t, target, "a.scn", save(""), time.Time{})
				writeFile(t, target, "autosave/a.sav", save(""), time.Time{})
				symlink(t, target, filepath.Join(dir, filepath.FromSlash(linked)))

				path := map[string]string{"save": "a.sav", "save/autosave": "autosave/a.sav", "scenario": "scenario/a.scn"}[linked]
				if _, _, _, err := s.Resolve(path); !errors.Is(err, ErrNotFound) {
					t.Errorf("Resolve = %v", err)
				}
				for op, err := range operations(s, path) {
					if !errors.Is(err, ErrNotFound) {
						t.Errorf("%s = %v", op, err)
					}
				}
				if files, err := s.List(); err != nil || len(files) != 0 {
					t.Errorf("List = %v, %v", paths(files), err)
				}
				if linked != "save/autosave" {
					upload := map[string]string{"save": "new.sav", "scenario": "new.scn"}[linked]
					before := entries(t, target)
					if _, err := s.Upload(upload, strings.NewReader(save("")), true); err == nil {
						t.Error("upload through a linked directory succeeded")
					}
					if after := entries(t, target); !slices.Equal(before, after) {
						t.Errorf("target changed: %v -> %v", before, after)
					}
				}
				if got := readFile(t, a); got != save("") {
					t.Errorf("target file = %q", got)
				}
			})
		}
	}
}

func TestListEmpty(t *testing.T) {
	s, dir := newStore(t, 0)
	missing, err := NewStore(filepath.Join(dir, "missing"), 0)
	if err != nil {
		t.Fatal(err)
	}
	check := func(s *Store) {
		t.Helper()
		files, err := s.List()
		if err != nil || files == nil || len(files) != 0 {
			t.Errorf("List = %#v, %v", files, err)
		}
		data, err := json.Marshal(files)
		if err != nil || string(data) != "[]" {
			t.Errorf("JSON = %s, %v", data, err)
		}
		if f, ok, err := s.LatestAutosave(); ok || err != nil || f != (SaveFile{}) {
			t.Errorf("LatestAutosave = %v, %v, %v", f, ok, err)
		}
		for op, err := range operations(s, "x.sav") {
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("%s = %v", op, err)
			}
		}
	}
	check(missing)
	check(s)
	for _, d := range []string{"save/autosave", "scenario"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	check(s)
	if got := entries(t, filepath.Join(dir, "missing")); got != nil {
		t.Errorf("reading created %v", got)
	}
}

func TestListOrderingAndFiltering(t *testing.T) {
	s, dir := newStore(t, 0)
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))
	writeFile(t, dir, "save/old.sav", save(""), base)
	writeFile(t, dir, "save/tie-b.sav", save(""), base.Add(time.Hour))
	writeFile(t, dir, "save/autosave/tie.sav", save(""), base.Add(time.Hour))
	writeFile(t, dir, "scenario/tie.scn", save(""), base.Add(time.Hour))
	writeFile(t, dir, "save/new.sav", save("12345"), base.Add(2*time.Hour))
	for _, junk := range []string{
		"save/readme.txt", "save/wrong.scn", "save/UPPER.SAV", "save/.hidden.sav",
		"save/a;b.sav", "save/double.sav.tmp", "save/sub.sav/inner.sav",
		"save/other/deep.sav", "save/autosave/sub/deep.sav", "scenario/wrong.sav",
		"scenario/sub/deep.scn", "root.sav",
	} {
		writeFile(t, dir, junk, save(""), base.Add(3*time.Hour))
	}

	files, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"new.sav", "autosave/tie.sav", "scenario/tie.scn", "tie-b.sav", "old.sav"}
	if !slices.Equal(paths(files), want) {
		t.Fatalf("List = %v, want %v", paths(files), want)
	}
	first := files[0]
	if first.Name != "new.sav" || first.Kind != KindManual || first.SizeBytes != int64(len(save("12345"))) ||
		!first.ModifiedAt.Equal(base.Add(2*time.Hour)) || first.ModifiedAt.Location() != time.UTC {
		t.Errorf("first = %+v", first)
	}
	if files[1].Name != "tie.sav" || files[1].Kind != KindAutosave || files[2].Kind != KindScenario {
		t.Errorf("kinds = %+v", files[1:3])
	}
	for op, err := range operations(s, "sub.sav") {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s(directory) = %v", op, err)
		}
	}
}

func TestLatestAutosave(t *testing.T) {
	s, dir := newStore(t, 0)
	base := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	writeFile(t, dir, "save/manual.sav", save(""), base.Add(time.Hour))
	writeFile(t, dir, "save/autosave/junk.txt", "x", base.Add(time.Hour))
	if _, ok, err := s.LatestAutosave(); ok || err != nil {
		t.Fatalf("empty = %v, %v", ok, err)
	}
	latest := func(want string) {
		t.Helper()
		f, ok, err := s.LatestAutosave()
		if err != nil || !ok || f.Name != want || f.Path != "autosave/"+want || f.Kind != KindAutosave {
			t.Errorf("LatestAutosave = %+v, %v, %v; want %s", f, ok, err, want)
		}
	}
	writeFile(t, dir, "save/autosave/autosave9.sav", save(""), base.Add(-time.Hour))
	writeFile(t, dir, "save/autosave/autosave1.sav", save(""), base)
	latest("autosave1.sav") // time wins over name
	writeFile(t, dir, "save/autosave/autosave2.sav", save(""), base)
	latest("autosave2.sav")
	writeFile(t, dir, "save/autosave/autosave9.sav", save(""), base)
	writeFile(t, dir, "save/autosave/autosave10.sav", save(""), base)
	latest("autosave10.sav") // numbers compare by value
}

// TestLatestAutosaveAfterUpdate covers the last game of a manager up to 1.2.3.
func TestLatestAutosaveAfterUpdate(t *testing.T) {
	s, dir := newStore(t, 0)
	base := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	latest := func(want string) {
		t.Helper()
		if f, ok, err := s.LatestAutosave(); err != nil || !ok || f.Path != want {
			t.Errorf("LatestAutosave = %+v, %v, %v; want %s", f, ok, err, want)
		}
	}
	writeFile(t, dir, "save/exit.sav", save(""), base)
	latest("exit.sav")
	writeFile(t, dir, "save/autosave/autosave0.sav", save(""), base.Add(-time.Minute))
	latest("exit.sav")
	writeFile(t, dir, "save/autosave/exit.sav", save(""), base.Add(time.Minute))
	latest("autosave/exit.sav")
}

func TestCompareNatural(t *testing.T) {
	ordered := []string{"a", "a0", "a01", "a1", "a2", "a9", "a10", "a10b", "a11", "b1"}
	for i, a := range ordered {
		for j, b := range ordered {
			got := compareNatural(a, b)
			if (got < 0) != (i < j) || (got > 0) != (i > j) {
				t.Errorf("compareNatural(%q, %q) = %d", a, b, got)
			}
		}
	}
}

func TestUploadValid(t *testing.T) {
	for _, magic := range []string{"OTTZ", "OTTX", "OTTD", "OTTN"} {
		for _, c := range []struct {
			in, path, rel string
			kind          Kind
		}{
			{"game.sav", "game.sav", "save/game.sav", KindManual},
			{"Game.SaV", "Game.sav", "save/Game.sav", KindManual},
			{"europe.SCN", "scenario/europe.scn", "scenario/europe.scn", KindScenario},
		} {
			t.Run(magic+" "+c.in, func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				dir := filepath.Join(root, "servers", "new") // not yet created
				s, err := NewStore(dir, 0)
				if err != nil {
					t.Fatal(err)
				}
				content := magic + "\x00\x01\x00\x00" + strings.Repeat("data", 50_000)
				// OneByteReader exercises short reads across the header and into the body
				// without forcing 200k 1-byte write syscalls per subtest.
				r := io.MultiReader(iotest.OneByteReader(strings.NewReader(content[:64])), strings.NewReader(content[64:]))
				got, err := s.Upload(c.in, r, false)
				if err != nil {
					t.Fatal(err)
				}
				if got.Path != c.path || got.Kind != c.kind || got.Name != filepath.Base(c.rel) ||
					got.SizeBytes != int64(len(content)) || got.ModifiedAt.Location() != time.UTC {
					t.Errorf("Upload = %+v", got)
				}
				path := filepath.Join(dir, filepath.FromSlash(c.rel))
				if readFile(t, path) != content {
					t.Error("content differs")
				}
				if names := entries(t, filepath.Dir(path)); !slices.Equal(names, []string{got.Name}) {
					t.Errorf("entries = %v", names)
				}
				if runtime.GOOS != "windows" {
					info, err := os.Stat(path)
					if err != nil || info.Mode().Perm() != 0o640 {
						t.Errorf("mode = %v, %v", info.Mode(), err)
					}
				}
				stat, err := s.Stat(c.path)
				if err != nil || stat.SizeBytes != got.SizeBytes {
					t.Errorf("Stat = %+v, %v", stat, err)
				}
			})
		}
	}
}

func TestUploadRejected(t *testing.T) {
	boom := errors.New("boom")
	const limit = 32
	cases := []struct {
		name string
		r    func() io.Reader
		want error
	}{
		{"empty", func() io.Reader { return strings.NewReader("") }, ErrInvalidFile},
		{"magic only", func() io.Reader { return strings.NewReader("OTTX") }, ErrInvalidFile},
		{"seven bytes", func() io.Reader { return strings.NewReader("OTTX123") }, ErrInvalidFile},
		{"bad magic", func() io.Reader { return strings.NewReader("PK\x03\x04data data") }, ErrInvalidFile},
		{"lowercase magic", func() io.Reader { return strings.NewReader("ottx1234data") }, ErrInvalidFile},
		{"one too large", func() io.Reader { return strings.NewReader(save(strings.Repeat("a", limit-7))) }, ErrTooLarge},
		{"far too large", func() io.Reader { return strings.NewReader(save(strings.Repeat("a", 1<<20))) }, ErrTooLarge},
		{"failing reader", func() io.Reader { return iotest.ErrReader(boom) }, boom},
		{"failing header", func() io.Reader { return io.MultiReader(strings.NewReader("OTT"), iotest.ErrReader(boom)) }, boom},
		{"failing body", func() io.Reader { return io.MultiReader(strings.NewReader(save("ab")), iotest.ErrReader(boom)) }, boom},
		{"truncated", func() io.Reader {
			return io.MultiReader(strings.NewReader("OTT"), iotest.ErrReader(io.ErrUnexpectedEOF))
		}, io.ErrUnexpectedEOF},
	}
	for _, c := range cases {
		for _, overwrite := range []bool{false, true} {
			t.Run(c.name, func(t *testing.T) {
				s, dir := newStore(t, limit)
				if _, err := s.Upload("a.sav", c.r(), overwrite); !errors.Is(err, c.want) {
					t.Errorf("Upload = %v, want %v", err, c.want)
				}
				if names := entries(t, filepath.Join(dir, "save")); len(names) != 0 {
					t.Errorf("left behind %v", names)
				}
				writeFile(t, dir, "save/a.sav", "original", time.Time{})
				if _, err := s.Upload("a.sav", c.r(), overwrite); !errors.Is(err, c.want) {
					t.Errorf("Upload over existing = %v, want %v", err, c.want)
				}
				if names := entries(t, filepath.Join(dir, "save")); !slices.Equal(names, []string{"a.sav"}) {
					t.Errorf("entries = %v", names)
				}
				if got := readFile(t, filepath.Join(dir, "save", "a.sav")); got != "original" {
					t.Errorf("existing file = %q", got)
				}
			})
		}
	}

	t.Run("exactly the limit", func(t *testing.T) {
		s, _ := newStore(t, limit)
		if _, err := s.Upload("a.sav", strings.NewReader(save(strings.Repeat("a", limit-8))), false); err != nil {
			t.Error(err)
		}
	})
	t.Run("limit below header", func(t *testing.T) {
		s, _ := newStore(t, 4)
		if _, err := s.Upload("a.sav", strings.NewReader(save("")), false); !errors.Is(err, ErrTooLarge) {
			t.Errorf("Upload = %v", err)
		}
	})
	t.Run("bad names", func(t *testing.T) {
		s, dir := newStore(t, 0)
		for _, name := range []string{"", "a", "a.zip", "a.sav.exe", ".sav", ".SCN", "CON.sav", "a;.sav", "autosave/a.sav"} {
			if _, err := s.Upload(name, strings.NewReader(save("")), false); !errors.Is(err, ErrInvalidName) {
				t.Errorf("Upload(%q) = %v", name, err)
			}
		}
		if names := entries(t, dir); len(names) != 0 {
			t.Errorf("left behind %v", names)
		}
	})
	t.Run("directory in the way", func(t *testing.T) {
		s, dir := newStore(t, 0)
		writeFile(t, dir, "save/a.sav/keep", "x", time.Time{})
		for _, overwrite := range []bool{false, true} {
			if _, err := s.Upload("a.sav", strings.NewReader(save("")), overwrite); !errors.Is(err, ErrAlreadyExists) {
				t.Errorf("overwrite=%v: %v", overwrite, err)
			}
		}
		if names := entries(t, filepath.Join(dir, "save")); !slices.Equal(names, []string{"a.sav"}) {
			t.Errorf("entries = %v", names)
		}
	})
}

// linkModes runs a test with hard links and with the fallback for filesystems
// lacking them.
func linkModes(t *testing.T, test func(t *testing.T, newStore func() (*Store, string))) {
	for _, hardLinks := range []bool{true, false} {
		name := "hard links"
		if !hardLinks {
			name = "no hard links"
		}
		t.Run(name, func(t *testing.T) {
			test(t, func() (*Store, string) {
				s, dir := newStore(t, 0)
				if !hardLinks {
					s.link = func(*os.Root, string, string) error { return errors.ErrUnsupported }
				}
				return s, dir
			})
		})
	}
}

func TestUploadOverwrite(t *testing.T) {
	linkModes(t, func(t *testing.T, newStore func() (*Store, string)) {
		s, dir := newStore()
		path := filepath.Join(dir, "save", "a.sav")
		if _, err := s.Upload("a.sav", strings.NewReader(save("one")), false); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Upload("a.SAV", strings.NewReader(save("two")), false); !errors.Is(err, ErrAlreadyExists) {
			t.Fatalf("conflict = %v", err)
		}
		if got := readFile(t, path); got != save("one") {
			t.Errorf("content = %q", got)
		}
		got, err := s.Upload("a.sav", strings.NewReader(save("three")), true)
		if err != nil || got.SizeBytes != int64(len(save("three"))) {
			t.Fatalf("overwrite = %+v, %v", got, err)
		}
		if got := readFile(t, path); got != save("three") {
			t.Errorf("content = %q", got)
		}
		if names := entries(t, filepath.Dir(path)); !slices.Equal(names, []string{"a.sav"}) {
			t.Errorf("entries = %v", names)
		}
	})
}

func TestUploadRace(t *testing.T) {
	linkModes(t, func(t *testing.T, newStore func() (*Store, string)) {
		first, dir := newStore()
		const workers = 16
		var wg sync.WaitGroup
		results := make([]error, workers)
		start := make(chan struct{})
		for i := range workers {
			// Separate stores share no lock, so the filesystem must arbitrate.
			s, err := NewStore(dir, 0)
			if err != nil {
				t.Fatal(err)
			}
			s.link = first.link
			wg.Go(func() {
				<-start
				_, results[i] = s.Upload("race.sav", strings.NewReader(save(strings.Repeat("x", i))), false)
			})
		}
		close(start)
		wg.Wait()

		winner := -1
		for i, err := range results {
			switch {
			case err == nil && winner < 0:
				winner = i
			case err == nil:
				t.Fatalf("workers %d and %d both succeeded", winner, i)
			case !errors.Is(err, ErrAlreadyExists):
				t.Errorf("worker %d: %v", i, err)
			}
		}
		if winner < 0 {
			t.Fatal("nobody succeeded")
		}
		if got := readFile(t, filepath.Join(dir, "save", "race.sav")); got != save(strings.Repeat("x", winner)) {
			t.Errorf("content is not that of the winner: %d bytes", len(got))
		}
		if names := entries(t, filepath.Join(dir, "save")); !slices.Equal(names, []string{"race.sav"}) {
			t.Errorf("entries = %v", names)
		}
	})
}

func TestOpenDuringOverwrite(t *testing.T) {
	s, _ := newStore(t, 0)
	if _, err := s.Upload("a.sav", strings.NewReader(save("body")), false); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 50 {
			// Windows refuses to replace a file that is open.
			_, err := s.Upload("a.sav", strings.NewReader(save("body")), true)
			if err != nil && runtime.GOOS != "windows" {
				t.Errorf("Upload: %v", err)
			}
		}
	})
	for range 200 {
		f, _, err := s.Open("a.sav")
		if err != nil {
			// Only possible if replaced on every attempt.
			if !errors.Is(err, ErrNotFound) && runtime.GOOS != "windows" {
				t.Errorf("Open: %v", err)
			}
			continue
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil || string(data) != save("body") {
			t.Errorf("read %q, %v", data, err)
		}
	}
	wg.Wait()
}

func TestOpenStatLaunch(t *testing.T) {
	s, dir := newStore(t, 0)
	for path, rel := range map[string]string{
		"a.sav": "save/a.sav", "autosave/a.sav": "save/autosave/a.sav", "scenario/a.scn": "scenario/a.scn",
	} {
		want := writeFile(t, dir, rel, save(path), time.Time{})
		stat, err := s.Stat(path)
		if err != nil || stat.Path != path || stat.SizeBytes != int64(len(save(path))) {
			t.Errorf("Stat(%q) = %+v, %v", path, stat, err)
		}
		f, meta, err := s.Open(path)
		if err != nil {
			t.Fatalf("Open(%q): %v", path, err)
		}
		data, err := io.ReadAll(f)
		if err != nil || !bytes.Equal(data, []byte(save(path))) || meta != stat {
			t.Errorf("Open(%q) = %q, %+v, %v", path, data, meta, err)
		}
		if _, err := f.Write([]byte("x")); err == nil {
			t.Error("file is writable")
		}
		if err := f.Close(); err != nil {
			t.Error(err)
		}
		abs, err := s.AbsPathForLaunch(path)
		if err != nil || abs != want {
			t.Errorf("AbsPathForLaunch(%q) = %q, %v; want %q", path, abs, err, want)
		}
	}
}

func TestRename(t *testing.T) {
	linkModes(t, func(t *testing.T, newStore func() (*Store, string)) {
		s, dir := newStore()
		old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		writeFile(t, dir, "save/a.sav", save("a"), old)
		writeFile(t, dir, "save/taken.sav", save("taken"), old)
		writeFile(t, dir, "save/autosave/auto.sav", save("auto"), old)
		writeFile(t, dir, "scenario/map.scn", save("map"), old)

		for _, c := range []struct{ from, newName, to, rel string }{
			{"a.sav", "b", "b.sav", "save/b.sav"},
			{"b.sav", "c.SAV", "c.sav", "save/c.sav"},
			{"autosave/auto.sav", "kept", "autosave/kept.sav", "save/autosave/kept.sav"},
			{"scenario/map.scn", "world.v2.scn", "scenario/world.v2.scn", "scenario/world.v2.scn"},
		} {
			got, err := s.Rename(c.from, c.newName)
			if err != nil || got.Path != c.to || !got.ModifiedAt.Equal(old) {
				t.Fatalf("Rename(%q, %q) = %+v, %v", c.from, c.newName, got, err)
			}
			readFile(t, filepath.Join(dir, filepath.FromSlash(c.rel)))
			if _, err := s.Stat(c.from); !errors.Is(err, ErrNotFound) {
				t.Errorf("old path %q: %v", c.from, err)
			}
		}

		for _, name := range []string{"c", "c.sav", "c.SAV"} {
			got, err := s.Rename("c.sav", name)
			if err != nil || got.Path != "c.sav" {
				t.Errorf("no-op %q = %+v, %v", name, got, err)
			}
		}
		if _, err := s.Rename("ghost.sav", "ghost"); !errors.Is(err, ErrNotFound) {
			t.Errorf("no-op of missing file = %v", err)
		}
		if _, err := s.Rename("ghost.sav", "other"); !errors.Is(err, ErrNotFound) {
			t.Errorf("missing file = %v", err)
		}
		if _, err := s.Rename("c.sav", "taken"); !errors.Is(err, ErrAlreadyExists) {
			t.Errorf("conflict = %v", err)
		}
		if readFile(t, filepath.Join(dir, "save", "taken.sav")) != save("taken") ||
			readFile(t, filepath.Join(dir, "save", "c.sav")) != save("a") {
			t.Error("conflict changed files")
		}
		for _, name := range []string{"", ".sav", "x.scn", "x ", " x", "x/y", "..", "a;b", "CON", strings.Repeat("a", 125)} {
			if _, err := s.Rename("c.sav", name); !errors.Is(err, ErrInvalidName) {
				t.Errorf("Rename to %q = %v", name, err)
			}
		}
		if _, err := s.Rename("scenario/world.v2.scn", "x.sav"); !errors.Is(err, ErrInvalidName) {
			t.Errorf("scenario to .sav = %v", err)
		}

		// A change of case only must work on any filesystem.
		got, err := s.Rename("c.sav", "C")
		if err != nil || got.Path != "C.sav" {
			t.Fatalf("case rename = %+v, %v", got, err)
		}
		if names := entries(t, filepath.Join(dir, "save")); !slices.Equal(names, []string{"C.sav", "autosave", "taken.sav"}) {
			t.Errorf("entries = %v", names)
		}
	})
}

func TestDelete(t *testing.T) {
	s, dir := newStore(t, 0)
	for path, rel := range map[string]string{
		"a.sav": "save/a.sav", "autosave/a.sav": "save/autosave/a.sav", "scenario/a.scn": "scenario/a.scn",
	} {
		abs := writeFile(t, dir, rel, save(""), time.Time{})
		if err := s.Delete(path); err != nil {
			t.Errorf("Delete(%q) = %v", path, err)
		}
		if _, err := os.Lstat(abs); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%q still exists: %v", path, err)
		}
		if err := s.Delete(path); !errors.Is(err, ErrNotFound) {
			t.Errorf("second Delete(%q) = %v", path, err)
		}
	}
}

func TestSaveFileJSON(t *testing.T) {
	data, err := json.Marshal(SaveFile{Path: "a.sav", Name: "a.sav", Kind: KindManual, SizeBytes: 3,
		ModifiedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)})
	want := `{"path":"a.sav","name":"a.sav","kind":"manual","sizeBytes":3,"modifiedAt":"2026-01-01T00:00:00Z"}`
	if err != nil || string(data) != want {
		t.Errorf("JSON = %s, %v", data, err)
	}
}

// header builds a savegame starting with magic and the given savegame version.
func header(magic string, version uint16, body string) string {
	return magic + string([]byte{byte(version >> 8), byte(version)}) + "\x00\x00" + body
}

func TestDefaultMaxUploadBytes(t *testing.T) {
	if DefaultMaxUploadBytes != 256<<20 {
		t.Errorf("DefaultMaxUploadBytes = %d", DefaultMaxUploadBytes)
	}
}

func TestDetectHeaderFlavor(t *testing.T) {
	cases := []struct {
		name   string
		header string
		want   string
	}{
		{"zstd", "OTTS\x00\x01\x00\x00", FlavorJGRPP},
		{"zstd without version", "OTTS\x00\x00", FlavorJGRPP},
		{"zstd vanilla looking version", header("OTTS", 0x0001, ""), FlavorJGRPP},
		{"empty", "", ""},
		{"too short", "OTTX\x80", ""},
		{"too short zstd", "OTT", ""},
		{"unknown magic", "ABCD\x80\x00\x00\x00", ""},
		{"lowercase magic", "ottx\x80\x00\x00\x00", ""},
	}
	for _, magic := range []string{"OTTZ", "OTTX", "OTTD", "OTTN"} {
		cases = append(cases, []struct {
			name   string
			header string
			want   string
		}{
			{magic + " vanilla", header(magic, 0x0123, ""), FlavorVanilla},
			{magic + " vanilla max", header(magic, 0x7FFF, ""), FlavorVanilla},
			{magic + " vanilla zero", header(magic, 0, ""), FlavorVanilla},
			{magic + " jgrpp", header(magic, 0x8000|0x0123, ""), FlavorJGRPP},
			{magic + " jgrpp min", header(magic, 0x8000, ""), FlavorJGRPP},
			{magic + " jgrpp max", header(magic, 0xFFFF, ""), FlavorJGRPP},
			{magic + " six bytes", header(magic, 0x8001, "")[:6], FlavorJGRPP},
		}...)
	}
	for _, c := range cases {
		if got := DetectHeaderFlavor([]byte(c.header)); got != c.want {
			t.Errorf("%s: DetectHeaderFlavor(% x) = %q, want %q", c.name, c.header, got, c.want)
		}
	}
}

func TestUploadFlavor(t *testing.T) {
	cases := []struct {
		name, content, want string
	}{
		{"OTTS", header("OTTS", 0x0001, "zstd"), FlavorJGRPP},
		{"OTTS jgrpp version", header("OTTS", 0x8001, "zstd"), FlavorJGRPP},
	}
	for _, magic := range []string{"OTTZ", "OTTX", "OTTD", "OTTN"} {
		cases = append(cases,
			struct{ name, content, want string }{magic + " jgrpp", header(magic, 0x8000|300, "x"), FlavorJGRPP},
			struct{ name, content, want string }{magic + " vanilla", header(magic, 300, "x"), FlavorVanilla},
		)
	}
	for _, c := range cases {
		t.Run(c.name+" "+c.want, func(t *testing.T) {
			s, dir := newStore(t, 0)
			for _, upload := range []struct{ in, path, rel string }{
				{"g.sav", "g.sav", "save/g.sav"},
				{"m.scn", "scenario/m.scn", "scenario/m.scn"},
			} {
				got, err := s.Upload(upload.in, strings.NewReader(c.content), false)
				if err != nil {
					t.Fatal(err)
				}
				if got.Flavor != c.want {
					t.Errorf("Upload(%s).Flavor = %q, want %q", upload.in, got.Flavor, c.want)
				}
				if readFile(t, filepath.Join(dir, filepath.FromSlash(upload.rel))) != c.content {
					t.Error("content differs")
				}
				if stat, err := s.Stat(upload.path); err != nil || stat.Flavor != c.want {
					t.Errorf("Stat(%s) = %+v, %v", upload.path, stat, err)
				}
			}
		})
	}
}

func TestFlavorInQueries(t *testing.T) {
	linkModes(t, func(t *testing.T, newStore func() (*Store, string)) {
		s, dir := newStore()
		base := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
		writeFile(t, dir, "save/van.sav", header("OTTX", 0x0102, "v"), base)
		writeFile(t, dir, "save/jg.sav", header("OTTX", 0x8102, "j"), base.Add(time.Hour))
		writeFile(t, dir, "save/zstd.sav", header("OTTS", 0, "z"), base.Add(2*time.Hour))
		writeFile(t, dir, "save/autosave/autosave0.sav", header("OTTZ", 0x8100, "a"), base.Add(3*time.Hour))
		writeFile(t, dir, "scenario/map.scn", header("OTTN", 0x0100, "s"), base)
		writeFile(t, dir, "save/tiny.sav", "OTT", base)
		writeFile(t, dir, "save/empty.sav", "", base)
		writeFile(t, dir, "save/junk.sav", "this is not a savegame at all", base)

		want := map[string]string{
			"van.sav": FlavorVanilla, "jg.sav": FlavorJGRPP, "zstd.sav": FlavorJGRPP,
			"autosave/autosave0.sav": FlavorJGRPP, "scenario/map.scn": FlavorVanilla,
			"tiny.sav": "", "empty.sav": "", "junk.sav": "",
		}

		files, err := s.List() // must not fail on the corrupt files
		if err != nil {
			t.Fatal(err)
		}
		if len(files) != len(want) {
			t.Fatalf("List = %v", paths(files))
		}
		for _, f := range files {
			if f.Flavor != want[f.Path] {
				t.Errorf("List %s flavor = %q, want %q", f.Path, f.Flavor, want[f.Path])
			}
		}

		for path, flavor := range want {
			stat, err := s.Stat(path)
			if err != nil || stat.Flavor != flavor {
				t.Errorf("Stat(%s) = %+v, %v; want flavor %q", path, stat, err, flavor)
			}
			f, meta, err := s.Open(path)
			if err != nil {
				t.Errorf("Open(%s): %v", path, err)
				continue
			}
			if meta.Flavor != flavor {
				t.Errorf("Open(%s).Flavor = %q, want %q", path, meta.Flavor, flavor)
			}
			// Detecting the flavor must not move the read offset.
			if data, err := io.ReadAll(f); err != nil || len(data) != int(meta.SizeBytes) {
				t.Errorf("Open(%s) read %d bytes, %v; want %d", path, len(data), err, meta.SizeBytes)
			}
			f.Close()
		}

		latest, ok, err := s.LatestAutosave()
		if err != nil || !ok || latest.Flavor != FlavorJGRPP {
			t.Errorf("LatestAutosave = %+v, %v, %v", latest, ok, err)
		}

		// Rename keeps and reports the flavor, also for a no-op rename.
		for _, c := range []struct{ from, to, path, flavor string }{
			{"jg.sav", "jg2", "jg2.sav", FlavorJGRPP},
			{"van.sav", "van2", "van2.sav", FlavorVanilla},
			{"tiny.sav", "tiny2", "tiny2.sav", ""},
			{"zstd.sav", "zstd", "zstd.sav", FlavorJGRPP},
			{"scenario/map.scn", "world", "scenario/world.scn", FlavorVanilla},
		} {
			got, err := s.Rename(c.from, c.to)
			if err != nil || got.Path != c.path || got.Flavor != c.flavor {
				t.Errorf("Rename(%s, %s) = %+v, %v; want flavor %q", c.from, c.to, got, err, c.flavor)
			}
		}
	})
}

func TestLatestAutosaveSkipsDesyncDumps(t *testing.T) {
	s, dir := newStore(t, 0)
	base := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)

	// Only dumps: there is no autosave to load.
	writeFile(t, dir, "save/autosave/dmp_cmds_123_20260501.sav", header("OTTS", 0, "d"), base)
	if f, ok, err := s.LatestAutosave(); ok || err != nil {
		t.Fatalf("only dump = %+v, %v, %v", f, ok, err)
	}

	writeFile(t, dir, "save/autosave/autosave0.sav", header("OTTS", 0, "a"), base.Add(-time.Hour))
	writeFile(t, dir, "save/autosave/dmp_cmds_456_20260502.sav", header("OTTS", 0, "d"), base.Add(time.Hour))
	writeFile(t, dir, "save/autosave/DMP_CMDS_789_20260502.sav", header("OTTS", 0, "d"), base.Add(2*time.Hour))
	f, ok, err := s.LatestAutosave()
	if err != nil || !ok || f.Path != "autosave/autosave0.sav" || f.Flavor != FlavorJGRPP {
		t.Fatalf("LatestAutosave = %+v, %v, %v", f, ok, err)
	}

	// A name that merely contains the prefix is a regular autosave.
	writeFile(t, dir, "save/autosave/my_dmp_cmds_1.sav", header("OTTX", 0, "m"), base.Add(3*time.Hour))
	if f, ok, err := s.LatestAutosave(); err != nil || !ok || f.Name != "my_dmp_cmds_1.sav" {
		t.Errorf("LatestAutosave = %+v, %v, %v", f, ok, err)
	}

	// Dumps stay listed so they can be downloaded and deleted.
	files, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	got := paths(files)
	for _, name := range []string{"dmp_cmds_123_20260501.sav", "dmp_cmds_456_20260502.sav", "DMP_CMDS_789_20260502.sav"} {
		if !slices.Contains(got, "autosave/"+name) {
			t.Errorf("List = %v lacks %s", got, name)
		}
	}
	if _, err := s.Stat("autosave/dmp_cmds_456_20260502.sav"); err != nil {
		t.Errorf("Stat(dump) = %v", err)
	}
}
