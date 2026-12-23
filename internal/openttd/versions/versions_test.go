package versions

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ulikunitz/xz"
)

type entry struct {
	name, body, link string
	typ              byte
	mode             int64
}

func file(name, body string, mode int64) entry {
	return entry{name: name, body: body, typ: tar.TypeReg, mode: mode}
}

func releaseEntries(version string) []entry {
	top := "openttd-" + version + "-linux-generic-amd64/"
	return []entry{
		{name: top, typ: tar.TypeDir, mode: 0o755},
		file(top+"openttd", "#!fake binary "+version, 0o755),
		{name: top + "baseset/", typ: tar.TypeDir, mode: 0o755},
		file(top+"baseset/openttd.grf", "grf", 0o644),
		file(top+"lang/english.lng", "lang", 0o644),
	}
}

func buildArchive(t *testing.T, entries []entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	compressed, err := xz.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	w := tar.NewWriter(compressed)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: e.mode, Linkname: e.link, Size: int64(len(e.body))}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(w.Close(), compressed.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// cdn is a fake release server.
type cdn struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string][]byte
	down  atomic.Bool
	hits  atomic.Int64
	// gate, when set, holds archive downloads until it is closed.
	gate    chan struct{}
	started chan struct{}
}

func newCDN(t *testing.T) *cdn {
	t.Helper()
	c := &cdn{files: map[string][]byte{}}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.hits.Add(1)
		if c.down.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		c.mu.Lock()
		data, ok := c.files[r.URL.Path]
		c.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		if c.gate != nil && strings.HasSuffix(r.URL.Path, ".tar.xz") {
			c.started <- struct{}{}
			select {
			case <-c.gate:
			case <-r.Context().Done():
				return
			}
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(c.Close)
	return c
}

func (c *cdn) set(path, content string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.files[path] = []byte(content)
}

// release publishes an archive; an empty sum means the correct one.
func (c *cdn) release(version string, archive []byte, sum string) {
	if sum == "" {
		h := sha256.Sum256(archive)
		sum = hex.EncodeToString(h[:])
	}
	id := "openttd-" + version + "-linux-generic-amd64.tar.xz"
	c.set("/"+version+"/"+id, string(archive))
	c.set("/"+version+"/manifest.yaml", fmt.Sprintf(`name: openttd
version: %s
files:
- id: openttd-%s-windows-win64.zip
  size: 1
  sha256sum: %s
- id: %s
  size: %d
  md5sum: 00000000000000000000000000000000
  sha256sum: %s
dev_files:
- id: other
  sha256sum: abc
`, version, version, strings.Repeat("0", 64), id, len(archive), sum))
}

func newTestManager(t *testing.T, c *cdn, modify ...func(*Options)) *Manager {
	t.Helper()
	opts := Options{
		Dir:            filepath.Join(t.TempDir(), "openttd"),
		BasesetDirs:    []string{filepath.Join(t.TempDir(), "none")},
		DefaultVersion: "15.3",
		BaseURL:        c.URL + "/",
		GOOS:           "linux",
		GOARCH:         "amd64",
		Logger:         slog.New(slog.DiscardHandler),
	}
	for _, f := range modify {
		f(&opts)
	}
	if opts.JGRPPBaseURL == "" {
		// Never reach the real GitHub: by default it knows no release.
		gh := newGitHub(t)
		opts.JGRPPBaseURL, opts.AllowInsecureDownloadHosts = gh.apiURL(), true
	}
	m, err := NewManager(opts)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func fakeInstall(t *testing.T, m *Manager, version string) {
	t.Helper()
	dir := filepath.Join(m.dir, version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "openttd"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func requireSymlinks(t *testing.T) {
	t.Helper()
	if err := os.Symlink("target", filepath.Join(t.TempDir(), "link")); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
}

func TestValidateVersion(t *testing.T) {
	for _, v := range []string{"15.3", "14.0", "16.0-RC2", "15.0-beta1", "1.10.0-RC1.1"} {
		if err := ValidateVersion(v); err != nil {
			t.Errorf("%q: %v", v, err)
		}
	}
	for _, v := range []string{"", "15", "v15.3", "15.3/", "../15.3", "15..3", "15.3-..", "15.3-a/b", `15.3-a\b`,
		"15.3 ", "15.3\n", "15.3-", ".tmp-x", "15.3-" + strings.Repeat("a", 36)} {
		if err := ValidateVersion(v); !errors.Is(err, ErrInvalidVersion) {
			t.Errorf("%q: error = %v, want ErrInvalidVersion", v, err)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	want := []string{"9.0", "14.0-alpha1", "14.0-beta1", "14.0-beta2", "14.0-RC1", "14.0-RC2", "14.0-RC10",
		"14.0", "14.1", "14.2", "14.10", "15.0-beta1", "15.0", "15.3", "16.0-RC2", "100.0"}
	got := slices.Clone(want)
	slices.Reverse(got)
	slices.SortFunc(got, Compare)
	if !slices.Equal(got, want) {
		t.Errorf("sorted = %v, want %v", got, want)
	}
}

const latestYAML = `latest:
- version: 15.3
  name: stable
  category: openttd
  date: 2026-04-04T19:57:00-00:00
- version: 16.0-RC2
  name: testing
  category: openttd
  date: 2026-11-30T14:03:00-00:00
- version: 99.0
  name: stable
  category: other
`

const latestYAMLUnindented = `latest:
- version: 15.3
  name: stable
  category: openttd
`

const indexHTML = `<html><body><a href="../">../</a>
<a href="1.10.3/">1.10.3/</a>
<a href="13.4/">13.4/</a>
<a href="14.1/">14.1/</a>
<a href="15.0/">15.0/</a>
<a href="15.0-RC1/">15.0-RC1/</a>
<a href="15.0-beta1/">15.0-beta1/</a>
<a href="15.3/">15.3/</a>
<a href="/openttd-releases/15.2/">15.2/</a>
<a href="latest.yaml">latest.yaml</a>
</body></html>`

func availableVersions(c Catalog) []string {
	out := []string{}
	for _, r := range c.Available {
		out = append(out, r.Version)
	}
	return out
}

func TestCatalog(t *testing.T) {
	server := newCDN(t)
	server.set("/latest.yaml", latestYAML)
	server.set("/", indexHTML)
	m := newTestManager(t, server)
	fakeInstall(t, m, "15.3")
	fakeInstall(t, m, "15.0")
	if err := os.MkdirAll(filepath.Join(m.dir, "15.2"), 0o755); err != nil { // incomplete
		t.Fatal(err)
	}

	c, err := m.Catalog(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if c.LatestStable != "15.3" || c.LatestTesting != "16.0-RC2" || c.DefaultVersion != "15.3" ||
		!c.SupportedPlatform || c.Platform != "linux/amd64" || c.FetchError != "" || c.CheckedAt == "" {
		t.Errorf("catalog = %+v", c)
	}
	want := []string{"16.0-RC2", "15.3", "15.2", "15.0", "15.0-RC1", "15.0-beta1"}
	if got := availableVersions(c); !slices.Equal(got, want) {
		t.Fatalf("available = %v, want %v", got, want)
	}
	if r := c.Available[0]; r.Channel != "testing" || r.Installed {
		t.Errorf("RC = %+v", r)
	}
	if r := c.Available[1]; r.Channel != "stable" || !r.Installed || r.SizeBytes != 3 || r.InstalledAt == "" {
		t.Errorf("15.3 = %+v", r)
	}
	if c.Available[2].Installed {
		t.Error("incomplete installation reported as installed")
	}
	if len(c.Installed) != 2 || c.Installed[0].Version != "15.3" || c.Installed[1].Version != "15.0" {
		t.Errorf("installed = %+v", c.Installed)
	}

	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("inaryPath")) || bytes.Contains(data, []byte(filepath.Base(filepath.Dir(m.dir)))) {
		t.Errorf("JSON exposes host paths: %s", data)
	}

	hits := server.hits.Load()
	if _, err := m.Catalog(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if server.hits.Load() != hits {
		t.Error("cached catalog queried the server")
	}
	if _, err := m.Catalog(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if server.hits.Load() != hits+2 {
		t.Error("forced refresh did not query the server")
	}
	m.now = func() time.Time { return time.Now().Add(cacheTTL + time.Second) }
	if _, err := m.Catalog(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if server.hits.Load() != hits+4 {
		t.Error("expired cache was not refreshed")
	}
}

func TestCatalogOffline(t *testing.T) {
	server := newCDN(t)
	server.down.Store(true)
	m := newTestManager(t, server)
	fakeInstall(t, m, "15.3")

	c, err := m.Catalog(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if c.FetchError == "" || c.CheckedAt != "" || c.Available == nil || len(c.Available) != 0 || len(c.Installed) != 1 {
		t.Errorf("offline catalog = %+v", c)
	}
	hits := server.hits.Load()
	if _, err := m.Catalog(t.Context(), false); err != nil || server.hits.Load() != hits {
		t.Errorf("failure was retried at once (err %v)", err)
	}

	server.down.Store(false)
	server.set("/latest.yaml", latestYAMLUnindented)
	server.set("/", indexHTML)
	good, err := m.Catalog(t.Context(), true)
	if err != nil || good.FetchError != "" || good.LatestStable != "15.3" {
		t.Fatalf("recovered catalog = %+v, %v", good, err)
	}
	server.down.Store(true)
	stale, err := m.Catalog(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	if stale.FetchError == "" || stale.CheckedAt != good.CheckedAt ||
		!slices.Equal(availableVersions(stale), availableVersions(good)) {
		t.Errorf("stale catalog = %+v", stale)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.Catalog(ctx, true); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled catalog error = %v", err)
	}
}

// TestMetadataFieldOrder checks that the metadata files are read whatever the
// order of their keys, and that versions keep their trailing zeros.
func TestMetadataFieldOrder(t *testing.T) {
	server := newCDN(t)
	server.set("/latest.yaml", `latest:
- name: stable
  category: openttd
  version: 16.0
- category: openttd
  name: testing
  version: "17.0-beta1"
`)
	server.set("/", indexHTML)
	m := newTestManager(t, server)
	c, err := m.Catalog(t.Context(), false)
	if err != nil || c.FetchError != "" || c.LatestStable != "16.0" || c.LatestTesting != "17.0-beta1" {
		t.Errorf("catalog = %+v, %v", c, err)
	}

	sum := strings.Repeat("0123456789abcdef", 4)
	got, err := findArchive("files:\n- sha256sum: "+strings.ToUpper(sum)+"\n  size: 12\n  id: a.tar.xz\n", "a.tar.xz")
	if err != nil || got != (archive{id: "a.tar.xz", sha256: sum}) {
		t.Errorf("findArchive = %+v, %v", got, err)
	}
	for _, size := range []string{"-1", "1.5", "big", "9223372036854775808"} {
		_, err := findArchive("files:\n- size: "+size+"\n  sha256sum: "+sum+"\n  id: a.tar.xz\n", "a.tar.xz")
		if err == nil || !strings.Contains(err.Error(), "size of a.tar.xz") {
			t.Errorf("size %s: error = %v", size, err)
		}
	}
}

func TestEmptyListsAreNotNil(t *testing.T) {
	m := newTestManager(t, newCDN(t))
	c, err := m.Catalog(t.Context(), false)
	if err != nil || c.Installed == nil || c.Available == nil {
		t.Errorf("catalog = %+v, %v", c, err)
	}
}

func TestInstallAndDelete(t *testing.T) {
	server := newCDN(t)
	server.release("15.3", buildArchive(t, releaseEntries("15.3")), "")
	m := newTestManager(t, server)

	if _, err := m.BinaryPath("15.3"); !errors.Is(err, ErrNotFound) {
		t.Errorf("BinaryPath before install = %v", err)
	}
	got, err := m.Install(t.Context(), "15.3")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(m.dir, "15.3", "openttd")
	if got.Version != "15.3" || got.BinaryPath != bin || got.SizeBytes == 0 {
		t.Errorf("installed = %+v", got)
	}
	if _, err := time.Parse(time.RFC3339, got.InstalledAt); err != nil {
		t.Errorf("installedAt: %v", err)
	}
	if p, err := m.BinaryPath("15.3"); err != nil || p != bin {
		t.Errorf("BinaryPath = %q, %v", p, err)
	}
	if data, err := os.ReadFile(filepath.Join(m.dir, "15.3", "lang", "english.lng")); err != nil || string(data) != "lang" {
		t.Errorf("lang file = %q, %v", data, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(bin)
		if err != nil || info.Mode().Perm() != 0o755 {
			t.Errorf("binary mode: %v, %v", info, err)
		}
	}
	if names := dirNames(t, m.dir); !slices.Equal(names, []string{"15.3"}) {
		t.Errorf("directory holds %v", names)
	}

	hits := server.hits.Load()
	if _, err := m.Install(t.Context(), "15.3"); err != nil || server.hits.Load() != hits {
		t.Errorf("reinstall: err %v, hits %d -> %d", err, hits, server.hits.Load())
	}

	if err := m.Delete("15.3"); err != nil {
		t.Fatal(err)
	}
	if names := dirNames(t, m.dir); len(names) != 0 {
		t.Errorf("after delete: %v", names)
	}
	if err := m.Delete("15.3"); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete = %v", err)
	}
	for _, bad := range []string{"..", "../x", ".", ""} {
		if err := m.Delete(bad); !errors.Is(err, ErrInvalidVersion) {
			t.Errorf("Delete(%q) = %v", bad, err)
		}
		if _, err := m.BinaryPath(bad); !errors.Is(err, ErrInvalidVersion) {
			t.Errorf("BinaryPath(%q) = %v", bad, err)
		}
	}
}

func TestInstallReplacesIncomplete(t *testing.T) {
	server := newCDN(t)
	server.release("15.3", buildArchive(t, releaseEntries("15.3")), "")
	m := newTestManager(t, server)
	if err := os.MkdirAll(filepath.Join(m.dir, "15.3", "junk"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Install(t.Context(), "15.3"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.dir, "15.3", "junk")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("junk survived: %v", err)
	}
}

func TestInstallFailures(t *testing.T) {
	good := buildArchive(t, releaseEntries("15.3"))
	top := "openttd-15.3-linux-generic-amd64/"
	withEntry := func(e entry) []byte { return buildArchive(t, append(releaseEntries("15.3"), e)) }

	tests := []struct {
		name    string
		archive []byte
		sum     string
		limit   func(*Manager)
		want    error
		message string
	}{
		{name: "checksum", archive: good, sum: strings.Repeat("a", 64), want: ErrChecksumMismatch},
		{name: "bad checksum field", archive: good, sum: "nothex", message: "sha256sum"},
		{name: "dotdot", archive: withEntry(file(top+"../../evil", "x", 0o644)), message: "unsafe path"},
		{name: "leading dotdot", archive: withEntry(file("../evil", "x", 0o644)), message: "unsafe path"},
		{name: "absolute", archive: withEntry(file("/tmp/evil", "x", 0o644)), message: "unsafe path"},
		{name: "backslash", archive: withEntry(file(top+`..\evil`, "x", 0o644)), message: "unsafe path"},
		{name: "absolute symlink", archive: withEntry(entry{name: top + "l", typ: tar.TypeSymlink, link: "/etc/passwd"}), message: "unsafe symbolic link"},
		{name: "escaping symlink", archive: withEntry(entry{name: top + "lib/l", typ: tar.TypeSymlink, link: "../../x"}), message: "unsafe symbolic link"},
		{name: "chained symlink", archive: withEntry(entry{name: top + "l", typ: tar.TypeSymlink, link: "lang/../.."}), message: "unsafe symbolic link"},
		{name: "escaping hard link", archive: withEntry(entry{name: top + "h", typ: tar.TypeLink, link: top + "../../x"}), message: "unsafe hard link"},
		{name: "device", archive: withEntry(entry{name: top + "dev", typ: tar.TypeChar}), message: "unsupported entry"},
		{name: "duplicate", archive: withEntry(file(top+"openttd", "other", 0o755)), message: "create openttd"},
		{name: "no binary", archive: buildArchive(t, []entry{file(top+"readme", "x", 0o644)}), message: "no openttd binary"},
		{name: "not xz", archive: []byte("garbage garbage garbage"), message: "xz"},
		{name: "download cap", archive: good, limit: func(m *Manager) { m.maxDownload = 10 }, message: "larger than"},
		{name: "extract cap", archive: good, limit: func(m *Manager) { m.maxExtract = 100 }, want: errArchiveTooLarge},
		{name: "entry cap", archive: good, limit: func(m *Manager) { m.maxEntries = 2 }, want: errArchiveTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newCDN(t)
			server.release("15.3", tt.archive, tt.sum)
			m := newTestManager(t, server)
			if tt.limit != nil {
				tt.limit(m)
			}
			_, err := m.Install(t.Context(), "15.3")
			if err == nil {
				t.Fatal("install succeeded")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
			if !strings.Contains(err.Error(), tt.message) {
				t.Errorf("error = %v, want it to mention %q", err, tt.message)
			}
			if names := dirNames(t, m.dir); len(names) != 0 {
				t.Errorf("left behind: %v", names)
			}
			if names := dirNames(t, filepath.Dir(m.dir)); !slices.Equal(names, []string{"openttd"}) {
				t.Errorf("wrote outside the directory: %v", names)
			}
			if m.isInstalling("15.3") {
				t.Error("version still marked as installing")
			}
		})
	}
}

// TestInstallTooOld checks that nothing is asked about a release the manager
// cannot handle, wherever it would come from.
func TestInstallTooOld(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		server, gh, arm := newCDN(t), newGitHub(t), newARM64Server(t)
		m := newTestManager(t, server, func(o *Options) {
			o.GOARCH = arch
			o.JGRPPBaseURL, o.ARM64BaseURL, o.AllowInsecureDownloadHosts = gh.apiURL(), arm.apiURL(), true
		})
		for _, v := range []string{"14.1", "jgrpp-0.65.3"} {
			if _, err := m.Install(t.Context(), v); !errors.Is(err, ErrInvalidVersion) || !strings.Contains(err.Error(), "too old") {
				t.Errorf("%s on %s: %v, want ErrInvalidVersion", v, arch, err)
			}
		}
		if n := int(server.hits.Load()) + len(gh.seen()) + len(arm.seen()); n != 0 {
			t.Errorf("%s: %d requests", arch, n)
		}
	}
}

func TestReleaseOf(t *testing.T) {
	for v, want := range map[string]string{
		"16.0": "16.0", "16.0-m": "16.0", "16.0-1": "16.0", "15.3-gabcdef0": "15.3",
		"16.0-beta1": "16.0-beta1", "16.0-RC2": "16.0-RC2",
		"jgrpp-0.72.0": "jgrpp-0.72.0", "jgrpp-0.72.0-m": "jgrpp-0.72.0", "jgrpp-0.66-rc1": "jgrpp-0.66-rc1",
	} {
		if got := ReleaseOf(v); got != want {
			t.Errorf("ReleaseOf(%q) = %q, want %q", v, got, want)
		}
	}
}

func TestInstallUnknownRelease(t *testing.T) {
	server := newCDN(t)
	server.set("/15.1/manifest.yaml", "files:\n- id: something-else\n  sha256sum: x\n")
	m := newTestManager(t, server)
	for _, v := range []string{"15.0", "15.1"} {
		if _, err := m.Install(t.Context(), v); !errors.Is(err, ErrNotFound) {
			t.Errorf("Install(%s) = %v, want ErrNotFound", v, err)
		}
	}
	if _, err := m.Install(t.Context(), "../15.3"); !errors.Is(err, ErrInvalidVersion) {
		t.Errorf("invalid version = %v", err)
	}
}

func TestUnsupportedPlatform(t *testing.T) {
	server := newCDN(t)
	for _, p := range [][2]string{{"linux", "386"}, {"windows", "amd64"}, {"darwin", "arm64"}} {
		m := newTestManager(t, server, func(o *Options) { o.GOOS, o.GOARCH = p[0], p[1] })
		if _, err := m.Install(t.Context(), "15.3"); !errors.Is(err, ErrUnsupportedPlatform) {
			t.Errorf("%v: %v", p, err)
		}
		c, err := m.Catalog(t.Context(), false)
		if err != nil || c.SupportedPlatform || c.Platform != p[0]+"/"+p[1] {
			t.Errorf("catalog = %+v, %v", c, err)
		}
	}
}

func TestConcurrentInstall(t *testing.T) {
	server := newCDN(t)
	server.gate, server.started = make(chan struct{}), make(chan struct{}, 1)
	server.release("15.3", buildArchive(t, releaseEntries("15.3")), "")
	server.set("/latest.yaml", latestYAML)
	server.set("/", indexHTML)
	m := newTestManager(t, server)

	result := make(chan error, 1)
	go func() {
		_, err := m.Install(t.Context(), "15.3")
		result <- err
	}()
	<-server.started

	if _, err := m.Install(t.Context(), "15.3"); !errors.Is(err, ErrAlreadyInstalling) {
		t.Errorf("second install = %v", err)
	}
	if err := m.Delete("15.3"); !errors.Is(err, ErrAlreadyInstalling) {
		t.Errorf("delete during install = %v", err)
	}
	c, err := m.Catalog(t.Context(), false)
	if err != nil || len(c.Installed) != 0 || !c.Available[1].Installing || c.Available[0].Installing {
		t.Errorf("catalog during install = %+v, %v", c, err)
	}

	close(server.gate)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if m.isInstalling("15.3") {
		t.Error("still installing")
	}
}

func TestInstallCancelled(t *testing.T) {
	server := newCDN(t)
	server.gate, server.started = make(chan struct{}), make(chan struct{}, 1)
	server.release("15.3", buildArchive(t, releaseEntries("15.3")), "")
	m := newTestManager(t, server)

	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		<-server.started
		cancel()
	}()
	if _, err := m.Install(ctx, "15.3"); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
	if names := dirNames(t, m.dir); len(names) != 0 {
		t.Errorf("left behind: %v", names)
	}
}

func TestBasesetLinks(t *testing.T) {
	requireSymlinks(t)
	basesets := t.TempDir()
	for _, name := range []string{"opengfx-8.0", "openttd.grf"} {
		if err := os.MkdirAll(filepath.Join(basesets, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	obg := filepath.Join(basesets, "opengfx-8.0", "opengfx.obg")
	if err := os.WriteFile(obg, []byte("obg"), 0o644); err != nil {
		t.Fatal(err)
	}
	server := newCDN(t)
	server.release("15.3", buildArchive(t, releaseEntries("15.3")), "")
	m := newTestManager(t, server, func(o *Options) {
		o.BasesetDirs = []string{filepath.Join(basesets, "missing"), basesets}
	})
	installed, err := m.Install(t.Context(), "15.3")
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(m.dir, "15.3", "baseset", "opengfx-8.0")
	if target, err := os.Readlink(link); err != nil || target != filepath.Join(basesets, "opengfx-8.0") {
		t.Errorf("link target = %q, %v", target, err)
	}
	if data, err := os.ReadFile(filepath.Join(link, "opengfx.obg")); err != nil || string(data) != "obg" {
		t.Errorf("through link = %q, %v", data, err)
	}
	// What the release ships wins over a baseset of the same name.
	if data, err := os.ReadFile(filepath.Join(m.dir, "15.3", "baseset", "openttd.grf")); err != nil || string(data) != "grf" {
		t.Errorf("shipped file = %q, %v", data, err)
	}
	var want int64
	for _, e := range releaseEntries("15.3") {
		want += int64(len(e.body))
	}
	if installed.SizeBytes != want {
		t.Errorf("size = %d, want %d (linked basesets excluded)", installed.SizeBytes, want)
	}
	if err := m.Delete("15.3"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(obg); err != nil {
		t.Errorf("delete followed a baseset link: %v", err)
	}
}

func TestArchiveLinks(t *testing.T) {
	requireSymlinks(t)
	top := "openttd-15.3-linux-generic-amd64/"
	server := newCDN(t)
	server.release("15.3", buildArchive(t, append(releaseEntries("15.3"),
		entry{name: top + "lib/libx.so.1", typ: tar.TypeSymlink, link: "libx.so.1.0"},
		file(top+"lib/libx.so.1.0", "elf", 0o644),
		entry{name: top + "share/up", typ: tar.TypeSymlink, link: "../lib/libx.so.1"},
		entry{name: top + "lib/hard", typ: tar.TypeLink, link: top + "lib/libx.so.1.0"},
	)), "")
	m := newTestManager(t, server)
	if _, err := m.Install(t.Context(), "15.3"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lib/libx.so.1", "share/up", "lib/hard"} {
		if data, err := os.ReadFile(filepath.Join(m.dir, "15.3", filepath.FromSlash(name))); err != nil || string(data) != "elf" {
			t.Errorf("%s = %q, %v", name, data, err)
		}
	}
}

func TestLocalLink(t *testing.T) {
	for _, tt := range []struct {
		name, target string
		want         bool
	}{
		{"lib/a", "b", true},
		{"lib/a", "../b", true},
		{"a/b/c", "../../d", true},
		{"a", "b/c", true},
		{"a", "..", false},
		{"lib/a", "../..", false},
		{"lib/a", "b/../../..", false},
		{"lib/a", "b/..", false},
		{"lib/a", "/etc", false},
		{"lib/a", "", false},
	} {
		if got := localLink(tt.name, tt.target); got != tt.want {
			t.Errorf("localLink(%q, %q) = %v", tt.name, tt.target, got)
		}
	}
}

func TestNewManager(t *testing.T) {
	if _, err := NewManager(Options{}); err == nil {
		t.Error("empty directory accepted")
	}
	dir := t.TempDir()
	for _, name := range []string{".tmp-abc", ".del-abc", "15.3", "keep"} {
		if err := os.MkdirAll(filepath.Join(dir, name, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m, err := NewManager(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if names := dirNames(t, dir); !slices.Equal(names, []string{"15.3", "keep"}) {
		t.Errorf("after start: %v", names)
	}
	if !slices.Equal(m.basesetDirs, []string{defaultBasesetDir}) || m.baseURL != DefaultBaseURL ||
		m.jgrppBaseURL != DefaultJGRPPBaseURL || m.githubToken != "" || m.insecureDownloads ||
		m.goos != runtime.GOOS || m.goarch != runtime.GOARCH {
		t.Errorf("defaults = %v %q %q %s/%s", m.basesetDirs, m.baseURL, m.jgrppBaseURL, m.goos, m.goarch)
	}
	for _, host := range []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"} {
		if !m.downloadHosts[host] {
			t.Errorf("download host %s not allowed by default", host)
		}
	}
	if len(m.downloadHosts) != 3 {
		t.Errorf("download hosts = %v", m.downloadHosts)
	}
	if _, err := NewManager(Options{Dir: t.TempDir(), JGRPPBaseURL: "not a url"}); err == nil {
		t.Error("invalid JGRPP base URL accepted")
	}
}

// TestLiveCDN checks the real release server; it is skipped unless asked for.
func TestLiveCDN(t *testing.T) {
	if os.Getenv("OPENTTD_LIVE_TEST") == "" {
		t.Skip("set OPENTTD_LIVE_TEST=1 to download from cdn.openttd.org")
	}
	m := newTestManager(t, newCDN(t), func(o *Options) { o.BaseURL = "" })
	c, err := m.Catalog(t.Context(), false)
	if err != nil || c.FetchError != "" {
		t.Fatalf("catalog: %v %s", err, c.FetchError)
	}
	t.Logf("stable %s, testing %s, available %v", c.LatestStable, c.LatestTesting, availableVersions(c))
	v, err := m.Install(t.Context(), c.LatestStable)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("installed %s: %d bytes, top level %v", v.Version, v.SizeBytes, dirNames(t, filepath.Dir(v.BinaryPath)))
}
