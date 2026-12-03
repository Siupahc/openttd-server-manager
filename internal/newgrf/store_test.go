package newgrf

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "shared", "newgrf")
	s, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return s, dir
}

func upload(t *testing.T, s *Store, name string, data []byte) []Item {
	t.Helper()
	items, err := s.Upload(name, bytes.NewReader(data), false)
	if err != nil {
		t.Fatalf("Upload %s: %v", name, err)
	}
	return items
}

func list(t *testing.T, s *Store) []Item {
	t.Helper()
	items, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return items
}

// names returns the names in a directory, including dotfiles.
func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, e := range entries {
		// Some Windows file system filters briefly leave "NAME.GRF.tmp"
		// behind after a file is deleted. The package's own temporary files
		// start with a dot.
		if runtime.GOOS == "windows" && strings.HasSuffix(e.Name(), ".tmp") && !strings.HasPrefix(e.Name(), ".") {
			continue
		}
		out = append(out, e.Name())
	}
	return out
}

func grf(grfid, name string) []byte {
	return buildV2(spriteSection(), action8(8, grfid, name, "about "+name))
}

func active(item Item, params ...uint32) ActiveEntry {
	return ActiveEntry{GRFID: item.GRFID, MD5: item.MD5, Params: params}
}

func TestNewStore(t *testing.T) {
	if _, err := NewStore(""); err == nil {
		t.Error("NewStore with empty directory succeeded")
	}
	s, dir := newStore(t)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("directory not created: %v", err)
	}
	if items := list(t, s); items == nil || len(items) != 0 {
		t.Errorf("List = %#v, want empty", items)
	}
}

func TestUploadAndList(t *testing.T) {
	s, dir := newStore(t)
	data := grf("BBB2", "Beta")
	items := upload(t, s, "Beta.GRF", data)
	if len(items) != 1 {
		t.Fatalf("Upload = %+v", items)
	}
	got := items[0]
	info, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	want := Item{
		ID:       strings.ToLower("42424232-" + info.MD5),
		Filename: "Beta.grf", EntryPath: "Beta.grf",
		GRFID: "42424232", MD5: info.MD5, Name: "Beta", Description: "about Beta",
		Version: 8, SizeBytes: int64(len(data)), UploadedAt: got.UploadedAt,
	}
	if got != want || got.UploadedAt.IsZero() {
		t.Errorf("item = %+v, want %+v", got, want)
	}

	upload(t, s, "pack.tar", buildTar(t,
		member{name: "p/z.grf", data: grf("ZZZ1", "Zulu")},
		member{name: "p/a.grf", data: grf("AAA1", "Alpha")},
		member{name: "p/unnamed.grf", data: grf("CCC1", "")},
		member{name: "p/copy-of-beta.grf", data: data},
	))
	listed := list(t, s)
	var got2 []string
	for _, i := range listed {
		got2 = append(got2, i.Name+"@"+i.Filename)
	}
	// The plain file wins over the copy in the archive.
	want2 := []string{"Alpha@pack.tar", "Beta@Beta.grf", "Zulu@pack.tar", "unnamed.grf@pack.tar"}
	if !slices.Equal(got2, want2) {
		t.Errorf("List = %q, want %q", got2, want2)
	}
	if listed[0].EntryPath != "p/a.grf" {
		t.Errorf("EntryPath = %q", listed[0].EntryPath)
	}
	if got := names(t, dir); !slices.Equal(got, []string{"Beta.grf", "pack.tar"}) {
		t.Errorf("library holds %q", got)
	}
}

func TestListIgnoresUnusableFiles(t *testing.T) {
	s, dir := newStore(t)
	for name, data := range map[string][]byte{
		"broken.grf":  []byte("nonsense"),
		"notes.txt":   grf("AAA1", "text"),
		".hidden.grf": grf("AAA2", "hidden"),
		"good.GRF":    grf("AAA3", "good"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub.grf"), 0o750); err != nil {
		t.Fatal(err)
	}
	// Needs privileges on Windows; the rest of the test does not depend on it.
	_ = os.Symlink("good.GRF", filepath.Join(dir, "link.grf"))

	items := list(t, s)
	if len(items) != 1 || items[0].Filename != "good.GRF" {
		t.Fatalf("List = %+v", items)
	}
	// A changed file is read again.
	if err := os.WriteFile(filepath.Join(dir, "broken.grf"), grf("AAA4", "repaired"), 0o640); err != nil {
		t.Fatal(err)
	}
	if items := list(t, s); len(items) != 2 {
		t.Errorf("List after repair = %+v", items)
	}
}

func TestUploadRejects(t *testing.T) {
	s, dir := newStore(t)
	valid := grf("AAA1", "a")
	for _, name := range []string{
		"", ".grf", ".tar", "a.zip", "a", "a.grf.exe", "../a.grf", "a/b.grf", `a\b.grf`, ".a.grf",
		" a.grf", "a.grf ", "a\nb.grf", `a"b.grf`, "a|b.grf", "a=b.grf", "c:a.grf", "CON.grf",
		strings.Repeat("a", 125) + ".grf",
	} {
		if _, err := s.Upload(name, bytes.NewReader(valid), false); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Upload(%q) = %v, want ErrInvalidName", name, err)
		}
	}
	for name, data := range map[string][]byte{"a.grf": []byte("junk"), "b.tar": valid, "c.grf": nil} {
		if _, err := s.Upload(name, bytes.NewReader(data), false); !errors.Is(err, ErrInvalidFile) {
			t.Errorf("Upload(%q) = %v, want ErrInvalidFile", name, err)
		}
	}
	broken := errors.New("connection reset")
	if _, err := s.Upload("d.grf", iotest.ErrReader(broken), false); !errors.Is(err, broken) {
		t.Errorf("Upload = %v, want the reader's error", err)
	}
	s.maxUpload = int64(len(valid)) - 1
	if _, err := s.Upload("e.grf", bytes.NewReader(valid), false); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Upload = %v, want ErrTooLarge", err)
	}
	if got := names(t, dir); len(got) != 0 {
		t.Errorf("left behind: %q", got)
	}
	s.maxUpload = int64(len(valid))
	upload(t, s, "e.grf", valid)
}

func TestDefaultUploadLimit(t *testing.T) {
	s, dir := newStore(t)
	endless := io.MultiReader(bytes.NewReader(grf("AAA1", "a")), zeros{})
	if _, err := s.Upload("big.grf", endless, false); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Upload = %v, want ErrTooLarge", err)
	}
	if got := names(t, dir); len(got) != 0 {
		t.Errorf("left behind: %q", got)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestUploadExisting(t *testing.T) {
	s, dir := newStore(t)
	first, second := grf("AAA1", "first"), grf("AAA1", "second")
	upload(t, s, "a.grf", first)
	for _, tc := range []struct {
		name      string
		overwrite bool
	}{{"a.grf", false}, {"A.grf", false}, {"A.grf", true}} {
		if _, err := s.Upload(tc.name, bytes.NewReader(second), tc.overwrite); !errors.Is(err, ErrAlreadyExists) {
			t.Errorf("Upload(%q, %v) = %v, want ErrAlreadyExists", tc.name, tc.overwrite, err)
		}
	}
	if items := list(t, s); items[0].Name != "first" {
		t.Errorf("file was replaced: %+v", items)
	}
	if _, err := s.Upload("a.grf", bytes.NewReader(second), true); err != nil {
		t.Fatal(err)
	}
	if items := list(t, s); len(items) != 1 || items[0].Name != "second" {
		t.Errorf("List = %+v", items)
	}
	if got := names(t, dir); !slices.Equal(got, []string{"a.grf"}) {
		t.Errorf("library holds %q", got)
	}
}

func TestConcurrentUpload(t *testing.T) {
	s, dir := newStore(t)
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range cap(results) {
		wg.Go(func() {
			_, err := s.Upload("a.grf", bytes.NewReader(grf("AAA1", "a")), false)
			results <- err
			if _, err := s.List(); err != nil {
				t.Errorf("List: %v", err)
			}
		})
	}
	wg.Wait()
	close(results)
	succeeded := 0
	for err := range results {
		if err == nil {
			succeeded++
		} else if !errors.Is(err, ErrAlreadyExists) {
			t.Errorf("Upload: %v", err)
		}
	}
	if succeeded != 1 {
		t.Errorf("%d uploads succeeded", succeeded)
	}
	if got := names(t, dir); !slices.Equal(got, []string{"a.grf"}) {
		t.Errorf("library holds %q", got)
	}
}

func TestDeleteFile(t *testing.T) {
	s, dir := newStore(t)
	upload(t, s, "a.grf", grf("AAA1", "a"))
	outside := filepath.Join(filepath.Dir(dir), "outside.grf")
	if err := os.WriteFile(outside, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFile("../outside.grf"); !errors.Is(err, ErrInvalidName) {
		t.Errorf("DeleteFile = %v, want ErrInvalidName", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "d.grf"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"missing.grf", "d.grf"} {
		if err := s.DeleteFile(name); !errors.Is(err, ErrNotFound) {
			t.Errorf("DeleteFile(%q) = %v, want ErrNotFound", name, err)
		}
	}
	if err := s.DeleteFile("a.grf"); err != nil {
		t.Fatal(err)
	}
	if items := list(t, s); len(items) != 0 {
		t.Errorf("List = %+v", items)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error(err)
	}
}

func TestSyncToServer(t *testing.T) {
	for _, hardLinks := range []bool{true, false} {
		t.Run(map[bool]string{true: "link", false: "copy"}[hardLinks], func(t *testing.T) {
			s, dir := newStore(t)
			if !hardLinks {
				s.link = func(string, string) error { return errors.New("unsupported") }
			}
			plain := upload(t, s, "plain.grf", grf("AAA1", "plain"))[0]
			spaced := upload(t, s, "My Set.grf", grf("AAA2", "spaced"))[0]
			packed := upload(t, s, "Big Pack.tar", buildTar(t,
				member{name: "Dir/One.grf", data: grf("AAA3", "one")},
				member{name: "Dir/Two.grf", data: grf("AAA4", "two")},
			))
			unused := upload(t, s, "unused.grf", grf("AAA5", "unused"))[0]

			server := filepath.Join(t.TempDir(), "servers", "srv-1")
			target := filepath.Join(server, "newgrf")

			lines, err := s.SyncToServer(server, []ActiveEntry{active(unused)})
			if err != nil {
				t.Fatal(err)
			}
			if len(lines) != 1 || !slices.Equal(names(t, target), []string{"unused.grf"}) {
				t.Fatalf("lines %q, files %q", lines, names(t, target))
			}
			if err := os.WriteFile(filepath.Join(target, "stray.grf"), nil, 0o640); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(target, "keep"), 0o750); err != nil {
				t.Fatal(err)
			}

			lower := active(plain, 1, 0, 4294967295)
			lower.GRFID, lower.MD5 = strings.ToLower(lower.GRFID), strings.ToLower(lower.MD5)
			entries := []ActiveEntry{active(packed[1]), lower, active(spaced, 7), active(packed[0])}
			want := []string{
				`"41414134|` + packed[1].MD5 + `|big pack.tar/dir/two.grf" =`,
				`41414131|` + plain.MD5 + `|plain.grf = 1 0 4294967295`,
				`"41414132|` + spaced.MD5 + `|My Set.grf" = 7`,
				`"41414133|` + packed[0].MD5 + `|big pack.tar/dir/one.grf" =`,
			}
			// Twice: the second run finds the files in place.
			for range 2 {
				lines, err = s.SyncToServer(server, entries)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(lines, want) {
					t.Errorf("lines = %q, want %q", lines, want)
				}
				wantFiles := []string{"Big Pack.tar", "My Set.grf", "keep", "plain.grf"}
				if got := names(t, target); !slices.Equal(got, wantFiles) {
					t.Errorf("server holds %q, want %q", got, wantFiles)
				}
			}
			source, err := os.Stat(filepath.Join(dir, "plain.grf"))
			if err != nil {
				t.Fatal(err)
			}
			synced, err := os.Stat(filepath.Join(target, "plain.grf"))
			if err != nil {
				t.Fatal(err)
			}
			if os.SameFile(source, synced) != hardLinks {
				t.Errorf("hard linked = %v, want %v", !hardLinks, hardLinks)
			}

			// An updated library file reaches the server.
			updated := grf("AAA1", "plain v2")
			items, err := s.Upload("plain.grf", bytes.NewReader(updated), true)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.SyncToServer(server, []ActiveEntry{active(items[0])}); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(filepath.Join(target, "plain.grf")); err != nil || !bytes.Equal(got, updated) {
				t.Errorf("server file not updated: %v", err)
			}

			lines, err = s.SyncToServer(server, nil)
			if err != nil {
				t.Fatal(err)
			}
			if lines == nil || len(lines) != 0 || !slices.Equal(names(t, target), []string{"keep"}) {
				t.Errorf("lines %#v, files %q", lines, names(t, target))
			}
			if len(list(t, s)) != 5 {
				t.Errorf("library changed: %+v", list(t, s))
			}
		})
	}
}

func TestSyncToServerRejects(t *testing.T) {
	s, dir := newStore(t)
	a := upload(t, s, "a.grf", grf("AAA1", "a"))[0]
	b := upload(t, s, "b.grf", grf("AAA2", "b"))[0]
	newer := upload(t, s, "a2.grf", grf("AAA1", "a2"))[0]
	server := t.TempDir()
	if _, err := s.SyncToServer(server, []ActiveEntry{active(b)}); err != nil {
		t.Fatal(err)
	}

	long := make([]uint32, maxParams)
	for i := range long {
		long[i] = 4294967295
	}
	wrongSum := active(a)
	wrongSum.MD5 = strings.Repeat("0", 32)
	tests := map[string]struct {
		entries []ActiveEntry
		want    error
	}{
		"unknown checksum": {[]ActiveEntry{wrongSum}, ErrNotFound},
		"malformed":        {[]ActiveEntry{{GRFID: "../..", MD5: a.MD5}}, ErrInvalidName},
		"duplicate":        {[]ActiveEntry{active(a), active(newer)}, ErrAlreadyExists},
		"too many params":  {[]ActiveEntry{active(a, make([]uint32, maxParams+1)...)}, ErrTooLarge},
		"line too long":    {[]ActiveEntry{active(a, long...)}, ErrTooLarge},
		"too many entries": {make([]ActiveEntry, maxActiveGRFs+1), ErrTooLarge},
	}
	for name, tc := range tests {
		if _, err := s.SyncToServer(server, tc.entries); !errors.Is(err, tc.want) {
			t.Errorf("%s: SyncToServer = %v, want %v", name, err, tc.want)
		}
	}
	if got := names(t, filepath.Join(server, "newgrf")); !slices.Equal(got, []string{"b.grf"}) {
		t.Errorf("server changed: %q", got)
	}
	if _, err := s.SyncToServer(server, []ActiveEntry{active(a, make([]uint32, maxParams)...)}); err != nil {
		t.Errorf("SyncToServer with %d parameters: %v", maxParams, err)
	}
	if _, err := s.SyncToServer("", nil); err == nil {
		t.Error("SyncToServer without a directory succeeded")
	}
	// The directory above the library must not wipe it.
	if _, err := s.SyncToServer(filepath.Dir(dir), nil); err == nil {
		t.Error("SyncToServer onto the library succeeded")
	}
	if got := names(t, dir); len(got) != 3 {
		t.Errorf("library holds %q", got)
	}
}

func TestParseConfigLines(t *testing.T) {
	s, _ := newStore(t)
	sum := strings.Repeat("ab", 16)
	got := s.ParseConfigLines([]string{
		"41414131|" + sum + "|plain.grf = 1 0 4294967295",
		`"41414132|` + sum + `|my pack.tar/dir/a b.grf" = 1, 2,3`,
		"  41414133|" + sum + "|x.grf =  ",
		"41414134|" + sum + "|y.grf",
		"abcdef01|old.grf = 5",
		"bare.grf = 1 two",
		"trailing.grf = 1,",
		"big.grf = 4294967296",
		"; comment", "", "[newgrf]",
	})
	upperSum := strings.ToUpper(sum)
	none := []uint32{}
	want := []ActiveEntry{
		{GRFID: "41414131", MD5: upperSum, Filename: "plain.grf", Params: []uint32{1, 0, 4294967295}},
		{GRFID: "41414132", MD5: upperSum, Filename: "my pack.tar/dir/a b.grf", Params: []uint32{1, 2, 3}},
		{GRFID: "41414133", MD5: upperSum, Filename: "x.grf", Params: none},
		{GRFID: "41414134", MD5: upperSum, Filename: "y.grf", Params: none},
		{GRFID: "ABCDEF01", Filename: "old.grf", Params: []uint32{5}},
		{Filename: "bare.grf", Params: none},
		{Filename: "trailing.grf", Params: none},
		{Filename: "big.grf", Params: none},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseConfigLines =\n%#v\nwant\n%#v", got, want)
	}
	if empty := s.ParseConfigLines(nil); empty == nil || len(empty) != 0 {
		t.Errorf("ParseConfigLines(nil) = %#v", empty)
	}
}

func TestJSON(t *testing.T) {
	data, err := json.Marshal([]ActiveEntry{{GRFID: "A", MD5: "B", Filename: "c"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"grfid":"A","md5":"B","filename":"c","params":[]}]`; string(data) != want {
		t.Errorf("JSON = %s, want %s", data, want)
	}
	data, err = json.Marshal(Item{})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"id", "filename", "grfid", "md5", "name", "description", "version", "sizeBytes", "uploadedAt"} {
		if _, ok := fields[key]; !ok {
			t.Errorf("JSON lacks %q: %s", key, data)
		}
	}
}
