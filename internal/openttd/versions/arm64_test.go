package versions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	arm64RepoPath    = "/repos/siupahc/openttd-server-manager"
	arm64ReleasePath = arm64RepoPath + "/releases/tags/" + arm64ReleaseTag
)

// arm64Server fakes the GitHub API of the repository holding the arm64-builds
// release, and the hosts serving its assets.
type arm64Server struct {
	*httptest.Server
	mu       sync.Mutex
	assets   []map[string]any
	archives map[string][]byte // by path
	requests []ghRequest
	etag     string
	missing  bool   // the release does not exist
	draft    bool   // the release is a draft
	tag      string // tag_name of the release
	// intercept, if set, may answer API requests itself; it returns whether it
	// did.
	intercept func(w http.ResponseWriter, r *http.Request) bool
}

func newARM64Server(t *testing.T) *arm64Server {
	t.Helper()
	g := &arm64Server{archives: map[string][]byte{}, etag: `"a1"`, tag: arm64ReleaseTag}
	g.Server = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.Close)
	return g
}

func (g *arm64Server) apiURL() string { return g.URL + arm64RepoPath }

func (g *arm64Server) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.requests = append(g.requests, ghRequest{
		path: r.URL.Path, query: r.URL.RawQuery, auth: r.Header.Get("Authorization"),
		accept: r.Header.Get("Accept"), userAgent: r.Header.Get("User-Agent"), ifNoneMatch: r.Header.Get("If-None-Match"),
	})
	intercept, etag, missing, draft, tag := g.intercept, g.etag, g.missing, g.draft, g.tag
	assets := slices.Clone(g.assets)
	data, isArchive := g.archives[r.URL.Path]
	g.mu.Unlock()

	switch {
	case isArchive:
		_, _ = w.Write(data)
	case strings.HasPrefix(r.URL.Path, "/redirect/"):
		http.Redirect(w, r, "/dl/"+strings.TrimPrefix(r.URL.Path, "/redirect/"), http.StatusFound)
	case strings.HasPrefix(r.URL.Path, "/evil-redirect/"):
		http.Redirect(w, r, "http://evil.invalid/x.tar.xz", http.StatusFound)
	case r.URL.Path != arm64ReleasePath:
		http.NotFound(w, r)
	case intercept != nil && intercept(w, r):
	case missing:
		http.NotFound(w, r)
	case r.Header.Get("If-None-Match") == etag:
		w.WriteHeader(http.StatusNotModified)
	default:
		w.Header().Set("ETag", etag)
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": tag, "draft": draft, "prerelease": false, "assets": assets})
	}
}

func (g *arm64Server) count(match func(path string) bool) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, r := range g.requests {
		if match(r.path) {
			n++
		}
	}
	return n
}

func (g *arm64Server) apiHits() int {
	return g.count(func(p string) bool { return p == arm64ReleasePath })
}

func (g *arm64Server) downloadHits() int {
	return g.count(func(p string) bool { return strings.HasPrefix(p, "/dl/") || strings.HasPrefix(p, "/redirect/") })
}

func (g *arm64Server) seen() []ghRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.requests)
}

func (g *arm64Server) update(f func(g *arm64Server)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f(g)
}

func (g *arm64Server) setIntercept(f func(w http.ResponseWriter, r *http.Request) bool) {
	g.update(func(g *arm64Server) { g.intercept = f })
}

// arm64Opts describes a build in the arm64-builds release of the fake.
type arm64Opts struct {
	digest       string // "" means the right one; "none" omits it
	assetName    string // "" means the dedicated arm64 archive
	downloadURL  string // overrides the whole URL
	noDownloadTo bool   // the asset has no download URL
}

func arm64ArchiveEntries(version string) []entry {
	top := "openttd-" + version + "-linux-dedicated-arm64/"
	return []entry{
		{name: top, typ: '5', mode: 0o755},
		file(top+"openttd", "#!fake arm64 "+version, 0o755),
		{name: top + "baseset/", typ: '5', mode: 0o755},
		file(top+"baseset/openttd.grf", "grf", 0o644),
		file(top+"baseset/extra.grf", "extra", 0o644),
	}
}

// addBuild publishes an archive in the release.
func (g *arm64Server) addBuild(version string, archive []byte, o arm64Opts) {
	g.mu.Lock()
	defer g.mu.Unlock()
	name := o.assetName
	if name == "" {
		name = "openttd-" + version + arm64AssetSuffix
	}
	sum := sha256.Sum256(archive)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	switch o.digest {
	case "":
	case "none":
		digest = ""
	default:
		digest = o.digest
	}
	path := "/dl/" + version + "/" + name
	g.archives[path] = archive
	asset := map[string]any{"name": name, "browser_download_url": g.URL + path, "digest": nil}
	switch {
	case o.noDownloadTo:
		asset["browser_download_url"] = ""
	case o.downloadURL != "":
		asset["browser_download_url"] = o.downloadURL
	}
	if digest != "" {
		asset["digest"] = digest
	}
	g.assets = append(g.assets, asset)
}

// arm64Fixture is a release with a typical selection of builds, good and bad.
func arm64Fixture(t *testing.T) *arm64Server {
	t.Helper()
	g := newARM64Server(t)
	archive := buildArchive(t, arm64ArchiveEntries("x"))
	g.addBuild("15.3", archive, arm64Opts{})
	g.addBuild("16.0-RC2", archive, arm64Opts{})
	g.addBuild("14.0", archive, arm64Opts{})
	g.addBuild("jgrpp-0.74.0", archive, arm64Opts{})
	g.addBuild("jgrpp-0.75-rc1", archive, arm64Opts{})
	g.addBuild("13.4", archive, arm64Opts{})                                                         // too old
	g.addBuild("jgrpp-0.65.3", archive, arm64Opts{})                                                 // too old
	g.addBuild("15.2", archive, arm64Opts{digest: "none"})                                           // no digest
	g.addBuild("15.1", archive, arm64Opts{digest: "sha256:" + strings.Repeat("A", 64)})              // uppercase hex
	g.addBuild("15.0", archive, arm64Opts{digest: "sha1:" + strings.Repeat("a", 40)})                // wrong algorithm
	g.addBuild("14.2", archive, arm64Opts{noDownloadTo: true})                                       // no download URL
	g.addBuild("14.1", archive, arm64Opts{assetName: "openttd-14.1-linux-dedicated-amd64.tar.xz"})   // wrong architecture
	g.addBuild("14.3", archive, arm64Opts{assetName: "openttd-14.3-linux-generic-arm64.tar.xz"})     // not the dedicated build
	g.addBuild("bogus", archive, arm64Opts{assetName: "openttd-bogus-linux-dedicated-arm64.tar.xz"}) // invalid version
	g.addBuild("jgrpp-0.70.0", archive, arm64Opts{assetName: "jgrpp-0.70.0-linux-dedicated-arm64.tar.xz"})
	g.addBuild("15.3", buildArchive(t, arm64ArchiveEntries("dup")), arm64Opts{}) // duplicate, the first one wins
	return g
}

// arm64Servers are what an arm64 manager must leave alone.
type arm64Servers struct {
	arm64 *arm64Server
	cdn   *cdn
	jgrpp *ghServer
}

// newARM64Manager returns a linux/arm64 manager whose official release server
// and JGRPP repository are fakes that must never be asked anything.
func newARM64Manager(t *testing.T, g *arm64Server, modify ...func(*Options)) (*Manager, arm64Servers) {
	t.Helper()
	others := arm64Servers{arm64: g, cdn: newCDN(t), jgrpp: newGitHub(t)}
	m := newTestManager(t, others.cdn, append([]func(*Options){func(o *Options) {
		o.GOARCH = "arm64"
		o.ARM64BaseURL, o.AllowInsecureDownloadHosts = g.apiURL(), true
		o.JGRPPBaseURL = others.jgrpp.apiURL()
	}}, modify...)...)
	return m, others
}

// untouched fails the test if the vanilla server or the JGRPP repository saw
// any request.
func (s arm64Servers) untouched(t *testing.T) {
	t.Helper()
	if n := s.cdn.hits.Load(); n != 0 {
		t.Errorf("the official release server was queried %d times", n)
	}
	if reqs := s.jgrpp.seen(); len(reqs) != 0 {
		t.Errorf("the JGRPP repository was queried: %+v", reqs)
	}
}

func TestARM64SupportedPlatform(t *testing.T) {
	for _, tt := range []struct {
		goos, goarch string
		supported    bool
		arm64        bool
	}{
		{"linux", "amd64", true, false},
		{"linux", "arm64", true, true},
		{"darwin", "arm64", false, false},
		{"windows", "arm64", false, false},
		{"linux", "386", false, false},
		{"linux", "arm", false, false},
		{"darwin", "amd64", false, false},
	} {
		m := newTestManager(t, newCDN(t), func(o *Options) { o.GOOS, o.GOARCH = tt.goos, tt.goarch })
		if m.supportedPlatform() != tt.supported || m.isARM64() != tt.arm64 {
			t.Errorf("%s/%s: supported %v, arm64 %v", tt.goos, tt.goarch, m.supportedPlatform(), m.isARM64())
		}
		c, err := m.Catalog(t.Context(), false)
		if err != nil || c.SupportedPlatform != tt.supported || c.Platform != tt.goos+"/"+tt.goarch {
			t.Errorf("%s/%s catalog: %+v, %v", tt.goos, tt.goarch, c, err)
		}
		if !tt.supported {
			if _, err := m.Install(t.Context(), "15.3"); !errors.Is(err, ErrUnsupportedPlatform) {
				t.Errorf("%s/%s install = %v, want ErrUnsupportedPlatform", tt.goos, tt.goarch, err)
			}
		}
	}
}

func TestARM64Constants(t *testing.T) {
	// The shared rate limit handling uses the JGRPP pauses.
	if arm64CacheTTL != jgrppCacheTTL || arm64RetryAfter != jgrppRetryAfter || arm64MaxRetry != jgrppMaxRetry {
		t.Error("the arm64 and JGRPP pauses differ, but rateLimit applies the JGRPP ones to both")
	}
	if arm64CacheTTL != 60*time.Minute || arm64RetryAfter != 2*time.Minute || arm64MaxRetry != 60*time.Minute {
		t.Error("unexpected pauses")
	}
}

func TestNewManagerARM64BaseURL(t *testing.T) {
	m, err := NewManager(Options{Dir: t.TempDir()})
	if err != nil || m.arm64BaseURL != DefaultARM64BaseURL || len(m.downloadHosts) != 3 {
		t.Errorf("default: %q %v, %v", m.arm64BaseURL, m.downloadHosts, err)
	}
	if _, err := NewManager(Options{Dir: t.TempDir(), ARM64BaseURL: "not a url"}); err == nil {
		t.Error("invalid arm64 base URL accepted")
	}
	m, err = NewManager(Options{Dir: t.TempDir(), ARM64BaseURL: "https://API.Example.org:8443/repos/a/b/"})
	if err != nil {
		t.Fatal(err)
	}
	if m.arm64BaseURL != "https://API.Example.org:8443/repos/a/b" || !m.downloadHosts["api.example.org:8443"] || len(m.downloadHosts) != 4 {
		t.Errorf("custom: %q %v", m.arm64BaseURL, m.downloadHosts)
	}
}

func TestARM64Catalog(t *testing.T) {
	g := arm64Fixture(t)
	m, others := newARM64Manager(t, g, func(o *Options) { o.GitHubToken = "ghp_secret" })
	fakeInstall(t, m, "jgrpp-0.74.0")
	fakeInstall(t, m, "15.3")

	c, err := m.Catalog(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if c.FetchError != "" || c.JGRPPFetchError != "" || c.CheckedAt == "" || c.CheckedAt != c.JGRPPCheckedAt {
		t.Errorf("status = %+v", c)
	}
	if !c.SupportedPlatform || c.Platform != "linux/arm64" || c.DefaultVersion != "15.3" || c.DefaultFlavor != FlavorVanilla {
		t.Errorf("platform fields = %+v", c)
	}
	if c.LatestStable != "15.3" || c.LatestTesting != "16.0-RC2" || c.LatestJGRPPStable != "jgrpp-0.74.0" || c.LatestJGRPPTesting != "jgrpp-0.75-rc1" {
		t.Errorf("latest = %q %q %q %q", c.LatestStable, c.LatestTesting, c.LatestJGRPPStable, c.LatestJGRPPTesting)
	}
	// Vanilla first, then JGRPP, each newest first. Everything invalid is gone.
	want := []string{"16.0-RC2", "15.3", "14.0", "jgrpp-0.75-rc1", "jgrpp-0.74.0"}
	if got := availableVersions(c); !slices.Equal(got, want) {
		t.Fatalf("available = %v\nwant       %v", got, want)
	}
	byVersion := map[string]ReleaseInfo{}
	for _, r := range c.Available {
		byVersion[r.Version] = r
	}
	for version, expect := range map[string]struct {
		flavor    Flavor
		channel   string
		installed bool
	}{
		"15.3": {FlavorVanilla, "stable", true}, "16.0-RC2": {FlavorVanilla, "testing", false}, "14.0": {FlavorVanilla, "stable", false},
		"jgrpp-0.74.0": {FlavorJGRPP, "stable", true}, "jgrpp-0.75-rc1": {FlavorJGRPP, "testing", false},
	} {
		r := byVersion[version]
		if r.Flavor != expect.flavor || r.Channel != expect.channel || r.Installed != expect.installed {
			t.Errorf("%s = %+v, want %+v", version, r, expect)
		}
	}
	if r := byVersion["jgrpp-0.74.0"]; r.SizeBytes != 3 || r.InstalledAt == "" {
		t.Errorf("installed jgrpp = %+v", r)
	}
	if len(c.Installed) != 2 {
		t.Errorf("installed = %+v", c.Installed)
	}

	// One request for both flavors, and nothing for the other servers.
	reqs := g.seen()
	if len(reqs) != 1 || reqs[0].path != arm64ReleasePath || reqs[0].query != "" {
		t.Fatalf("requests = %+v", reqs)
	}
	if r := reqs[0]; r.accept != "application/vnd.github+json" || r.userAgent != "openttd-server-manager" ||
		r.auth != "Bearer ghp_secret" || r.ifNoneMatch != "" {
		t.Errorf("headers = %+v", r)
	}
	others.untouched(t)

	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"latestStable":"15.3"`, `"latestTesting":"16.0-RC2"`, `"latestJgrppStable":"jgrpp-0.74.0"`,
		`"latestJgrppTesting":"jgrpp-0.75-rc1"`, `"checkedAt"`, `"jgrppCheckedAt"`, `"platform":"linux/arm64"`} {
		if !strings.Contains(string(data), key) {
			t.Errorf("JSON lacks %s: %s", key, data)
		}
	}
	if strings.Contains(string(data), "ghp_secret") || strings.Contains(string(data), "fetchError") {
		t.Errorf("JSON = %s", data)
	}
}

func TestARM64CatalogOnlyOneFlavor(t *testing.T) {
	g := newARM64Server(t)
	archive := buildArchive(t, arm64ArchiveEntries("x"))
	g.addBuild("jgrpp-0.74.0", archive, arm64Opts{})
	m, _ := newARM64Manager(t, g)
	c, err := m.Catalog(t.Context(), false)
	if err != nil || c.FetchError != "" || c.LatestStable != "" || c.LatestTesting != "" ||
		c.LatestJGRPPStable != "jgrpp-0.74.0" || !slices.Equal(availableVersions(c), []string{"jgrpp-0.74.0"}) {
		t.Errorf("catalog = %+v, %v", c, err)
	}

	g = newARM64Server(t)
	g.addBuild("15.3", archive, arm64Opts{})
	m, _ = newARM64Manager(t, g)
	c, err = m.Catalog(t.Context(), false)
	if err != nil || c.LatestStable != "15.3" || c.LatestJGRPPStable != "" || !slices.Equal(availableVersions(c), []string{"15.3"}) {
		t.Errorf("catalog = %+v, %v", c, err)
	}

	// A release without any archive is not a failure.
	m, _ = newARM64Manager(t, newARM64Server(t))
	c, err = m.Catalog(t.Context(), false)
	if err != nil || c.FetchError != "" || c.CheckedAt == "" || c.Available == nil || len(c.Available) != 0 {
		t.Errorf("empty release: %+v, %v", c, err)
	}
}

func TestARM64LatestTestingOnlyWhenNewer(t *testing.T) {
	archive := buildArchive(t, arm64ArchiveEntries("x"))
	g := newARM64Server(t)
	g.addBuild("15.3", archive, arm64Opts{})
	g.addBuild("15.0-RC1", archive, arm64Opts{})
	g.addBuild("jgrpp-0.74.0", archive, arm64Opts{})
	g.addBuild("jgrpp-0.70.0-rc1", archive, arm64Opts{})
	m, _ := newARM64Manager(t, g)
	c, err := m.Catalog(t.Context(), false)
	if err != nil || c.LatestStable != "15.3" || c.LatestTesting != "" || c.LatestJGRPPStable != "jgrpp-0.74.0" || c.LatestJGRPPTesting != "" {
		t.Errorf("catalog = %+v, %v", c, err)
	}

	// Without any stable release, the testing one is the latest.
	g = newARM64Server(t)
	g.addBuild("16.0-RC1", archive, arm64Opts{})
	g.addBuild("jgrpp-0.70.0-rc1", archive, arm64Opts{})
	m, _ = newARM64Manager(t, g)
	c, err = m.Catalog(t.Context(), false)
	if err != nil || c.LatestStable != "" || c.LatestTesting != "16.0-RC1" || c.LatestJGRPPStable != "" || c.LatestJGRPPTesting != "jgrpp-0.70.0-rc1" {
		t.Errorf("catalog = %+v, %v", c, err)
	}
}

func TestARM64NoAuthorizationWithoutToken(t *testing.T) {
	g := arm64Fixture(t)
	m, _ := newARM64Manager(t, g)
	if _, err := m.Catalog(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if reqs := g.seen(); len(reqs) != 1 || reqs[0].auth != "" {
		t.Errorf("requests = %+v", reqs)
	}
}

func TestARM64CacheAndETag(t *testing.T) {
	g := arm64Fixture(t)
	m, others := newARM64Manager(t, g)
	clock := newClock()
	m.now = clock.now

	first, err := m.Catalog(t.Context(), false)
	if err != nil || first.FetchError != "" {
		t.Fatalf("catalog = %+v, %v", first, err)
	}
	if _, err := m.Catalog(t.Context(), false); err != nil || g.apiHits() != 1 {
		t.Errorf("cached catalog queried GitHub (hits %d, err %v)", g.apiHits(), err)
	}
	clock.advance(arm64CacheTTL - time.Second)
	if _, err := m.Catalog(t.Context(), false); err != nil || g.apiHits() != 1 {
		t.Errorf("cache expired too early (hits %d)", g.apiHits())
	}

	// A forced refresh asks again, with the ETag, and a 304 keeps the data.
	clock.advance(time.Minute)
	second, err := m.Catalog(t.Context(), true)
	if err != nil || g.apiHits() != 2 {
		t.Fatalf("forced refresh: hits %d, err %v", g.apiHits(), err)
	}
	if reqs := g.seen(); reqs[1].ifNoneMatch != `"a1"` {
		t.Errorf("If-None-Match = %q", reqs[1].ifNoneMatch)
	}
	if !slices.Equal(availableVersions(second), availableVersions(first)) || second.LatestStable != first.LatestStable ||
		second.LatestJGRPPStable != first.LatestJGRPPStable || second.FetchError != "" || second.JGRPPFetchError != "" {
		t.Errorf("after 304: %+v", second)
	}
	if second.CheckedAt == first.CheckedAt || second.JGRPPCheckedAt != second.CheckedAt {
		t.Errorf("a 304 did not renew the check time (%s, %s)", second.CheckedAt, second.JGRPPCheckedAt)
	}

	// An expired cache is refreshed by a plain call as well.
	clock.advance(arm64CacheTTL + time.Second)
	if _, err := m.Catalog(t.Context(), false); err != nil || g.apiHits() != 3 {
		t.Errorf("expired cache: hits %d, err %v", g.apiHits(), err)
	}

	// New data under a new ETag replaces the old.
	g.update(func(g *arm64Server) { g.etag = `"a2"` })
	g.addBuild("15.4", buildArchive(t, arm64ArchiveEntries("x")), arm64Opts{})
	g.addBuild("jgrpp-0.76.0", buildArchive(t, arm64ArchiveEntries("x")), arm64Opts{})
	third, err := m.Catalog(t.Context(), true)
	if err != nil || third.LatestStable != "15.4" || third.LatestJGRPPStable != "jgrpp-0.76.0" {
		t.Errorf("after change: %+v, %v", third, err)
	}
	if _, err := m.Catalog(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if reqs := g.seen(); reqs[len(reqs)-1].ifNoneMatch != `"a2"` {
		t.Errorf("last If-None-Match = %q", reqs[len(reqs)-1].ifNoneMatch)
	}
	others.untouched(t)
}

func TestARM64ReleaseNotPublished(t *testing.T) {
	g := newARM64Server(t)
	g.update(func(g *arm64Server) { g.missing = true })
	m, others := newARM64Manager(t, g)
	clock := newClock()
	m.now = clock.now
	fakeInstall(t, m, "15.3")
	fakeInstall(t, m, "jgrpp-0.74.0")

	c, err := m.Catalog(t.Context(), false)
	if err != nil {
		t.Fatalf("a missing release is an error: %v", err)
	}
	for _, msg := range []string{c.FetchError, c.JGRPPFetchError} {
		if !strings.Contains(msg, "no arm64-builds release published yet") {
			t.Errorf("fetch error = %q", msg)
		}
	}
	if c.Available == nil || len(c.Available) != 0 || c.LatestStable != "" || c.LatestJGRPPStable != "" || c.CheckedAt != "" || c.JGRPPCheckedAt != "" {
		t.Errorf("catalog = %+v", c)
	}
	// What is installed and the default version still work.
	if len(c.Installed) != 2 || c.DefaultVersion != "15.3" || !c.SupportedPlatform || c.Platform != "linux/arm64" {
		t.Errorf("catalog = %+v", c)
	}
	if p, err := m.BinaryPath("jgrpp-0.74.0"); err != nil || p == "" {
		t.Errorf("BinaryPath = %q, %v", p, err)
	}

	// Not asked again at once, but after a short while, and then it recovers.
	if _, err := m.Catalog(t.Context(), false); err != nil || g.apiHits() != 1 {
		t.Errorf("a missing release was retried at once (hits %d)", g.apiHits())
	}
	clock.advance(arm64RetryAfter + time.Second)
	if _, err := m.Catalog(t.Context(), false); err != nil || g.apiHits() != 2 {
		t.Errorf("a missing release was not retried (hits %d)", g.apiHits())
	}
	g.addBuild("15.3", buildArchive(t, arm64ArchiveEntries("x")), arm64Opts{})
	g.update(func(g *arm64Server) { g.missing = false })
	good, err := m.Catalog(t.Context(), true)
	if err != nil || good.FetchError != "" || good.JGRPPFetchError != "" || good.LatestStable != "15.3" || good.CheckedAt == "" {
		t.Fatalf("after publishing: %+v, %v", good, err)
	}

	// The release is deleted again: nothing is offered any longer.
	g.update(func(g *arm64Server) { g.missing = true })
	gone, err := m.Catalog(t.Context(), true)
	if err != nil || !strings.Contains(gone.FetchError, "published yet") || len(gone.Available) != 0 || gone.LatestStable != "" {
		t.Errorf("after deletion: %+v, %v", gone, err)
	}
	// 15.3 is on disk, so installing it needs no release; 14.0 does.
	if _, err := m.Install(t.Context(), "14.0"); !errors.Is(err, ErrNotFound) {
		t.Errorf("install = %v, want ErrNotFound", err)
	}
	others.untouched(t)
}

func TestARM64DraftOrWrongTagIsMissing(t *testing.T) {
	archive := buildArchive(t, arm64ArchiveEntries("x"))
	for name, modify := range map[string]func(g *arm64Server){
		"draft":     func(g *arm64Server) { g.draft = true },
		"wrong tag": func(g *arm64Server) { g.tag = "v1.0" },
	} {
		t.Run(name, func(t *testing.T) {
			g := newARM64Server(t)
			g.addBuild("15.3", archive, arm64Opts{})
			g.update(modify)
			m, _ := newARM64Manager(t, g)
			c, err := m.Catalog(t.Context(), false)
			if err != nil || !strings.Contains(c.FetchError, "published yet") || len(c.Available) != 0 {
				t.Errorf("catalog = %+v, %v", c, err)
			}
		})
	}
}

func TestARM64ErrorsKeepWhatIsKnown(t *testing.T) {
	t.Run("github down", func(t *testing.T) {
		g := arm64Fixture(t)
		g.setIntercept(func(w http.ResponseWriter, _ *http.Request) bool {
			http.Error(w, "down", http.StatusBadGateway)
			return true
		})
		m, _ := newARM64Manager(t, g)
		clock := newClock()
		m.now = clock.now

		c, err := m.Catalog(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(c.FetchError, "502") || c.FetchError != c.JGRPPFetchError || c.CheckedAt != "" || len(c.Available) != 0 {
			t.Errorf("catalog = %+v", c)
		}
		if _, err := m.Catalog(t.Context(), false); err != nil || g.apiHits() != 1 {
			t.Errorf("failure retried at once (hits %d)", g.apiHits())
		}
		clock.advance(arm64RetryAfter + time.Second)
		if _, err := m.Catalog(t.Context(), false); err != nil || g.apiHits() != 2 {
			t.Errorf("failure not retried (hits %d)", g.apiHits())
		}

		// Recovery, then an outage again: the stale list is kept.
		g.setIntercept(nil)
		good, err := m.Catalog(t.Context(), true)
		if err != nil || good.FetchError != "" || good.LatestStable != "15.3" || good.LatestJGRPPStable != "jgrpp-0.74.0" {
			t.Fatalf("recovered: %+v, %v", good, err)
		}
		g.setIntercept(func(w http.ResponseWriter, _ *http.Request) bool {
			http.Error(w, "down", http.StatusBadGateway)
			return true
		})
		stale, err := m.Catalog(t.Context(), true)
		if err != nil || stale.FetchError == "" || stale.JGRPPFetchError == "" || stale.CheckedAt != good.CheckedAt ||
			!slices.Equal(availableVersions(stale), availableVersions(good)) {
			t.Errorf("stale: %+v, %v", stale, err)
		}
	})

	t.Run("garbage", func(t *testing.T) {
		g := newARM64Server(t)
		g.setIntercept(func(w http.ResponseWriter, _ *http.Request) bool {
			_, _ = w.Write([]byte("<html>not json"))
			return true
		})
		m, _ := newARM64Manager(t, g)
		c, err := m.Catalog(t.Context(), false)
		if err != nil || !strings.Contains(c.FetchError, "parse arm64 release") {
			t.Errorf("catalog = %+v, %v", c, err)
		}
	})

	t.Run("nothing installable", func(t *testing.T) {
		g := newARM64Server(t)
		g.addBuild("15.3", buildArchive(t, arm64ArchiveEntries("x")), arm64Opts{digest: "none"})
		m, _ := newARM64Manager(t, g)
		c, err := m.Catalog(t.Context(), false)
		if err != nil || !strings.Contains(c.FetchError, "no installable build") || len(c.Available) != 0 {
			t.Errorf("catalog = %+v, %v", c, err)
		}
	})

	t.Run("cancelled", func(t *testing.T) {
		m, _ := newARM64Manager(t, newARM64Server(t))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := m.Catalog(ctx, true); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v", err)
		}
		if !m.arm64Cache.attempted.IsZero() {
			t.Error("a cancelled caller was remembered as a failure of GitHub")
		}
	})
}

func TestARM64RateLimit(t *testing.T) {
	limited := func(status int, header map[string]string) func(http.ResponseWriter, *http.Request) bool {
		return func(w http.ResponseWriter, _ *http.Request) bool {
			for k, v := range header {
				w.Header().Set(k, v)
			}
			http.Error(w, `{"message":"API rate limit exceeded"}`, status)
			return true
		}
	}

	t.Run("reset header", func(t *testing.T) {
		g := arm64Fixture(t)
		m, others := newARM64Manager(t, g)
		clock := newClock()
		m.now = clock.now

		// A good fetch first, so that stale data exists.
		good, err := m.Catalog(t.Context(), false)
		if err != nil || good.FetchError != "" {
			t.Fatal(err, good.FetchError)
		}
		clock.advance(arm64CacheTTL)
		reset := clock.now().Add(20 * time.Minute)
		g.setIntercept(limited(http.StatusForbidden, map[string]string{
			"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(reset.Unix(), 10),
		}))

		c, err := m.Catalog(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		for _, msg := range []string{c.FetchError, c.JGRPPFetchError} {
			if !strings.Contains(msg, "rate limit") || !strings.Contains(msg, "GITHUB_TOKEN") {
				t.Errorf("fetch error = %q", msg)
			}
		}
		if c.LatestStable != "15.3" || c.LatestJGRPPStable != "jgrpp-0.74.0" || len(c.Available) != len(good.Available) {
			t.Errorf("stale data lost: %+v", c)
		}
		if !m.arm64Cache.retryUntil.Equal(time.Unix(reset.Unix(), 0)) {
			t.Errorf("retryUntil = %v, want %v", m.arm64Cache.retryUntil, reset)
		}

		// Neither a refresh nor a plain call, nor an installation of an unlisted
		// build, reaches GitHub until the limit is over.
		hits := g.apiHits()
		clock.advance(19 * time.Minute)
		for _, force := range []bool{true, false, true} {
			if c, err := m.Catalog(t.Context(), force); err != nil || !strings.Contains(c.FetchError, "rate limit") {
				t.Fatalf("force=%v: %+v, %v", force, c, err)
			}
		}
		for _, v := range []string{"15.0", "jgrpp-0.60.0"} {
			if _, err := m.Install(t.Context(), v); !errors.Is(err, ErrRateLimited) {
				t.Errorf("install of %s during rate limit = %v", v, err)
			}
		}
		if g.apiHits() != hits {
			t.Errorf("GitHub was queried %d times during the rate limit", g.apiHits()-hits)
		}

		// Afterwards things go back to normal.
		g.setIntercept(nil)
		clock.advance(2 * time.Minute)
		back, err := m.Catalog(t.Context(), true)
		if err != nil || back.FetchError != "" || g.apiHits() != hits+1 {
			t.Errorf("after the reset: %+v, %v, hits %d", back, err, g.apiHits()-hits)
		}
		if !m.arm64Cache.retryUntil.IsZero() {
			t.Error("rate limit not forgotten")
		}
		others.untouched(t)
	})

	t.Run("retry after", func(t *testing.T) {
		g := newARM64Server(t)
		g.setIntercept(limited(http.StatusTooManyRequests, map[string]string{"Retry-After": "300"}))
		m, _ := newARM64Manager(t, g)
		clock := newClock()
		m.now = clock.now
		c, err := m.Catalog(t.Context(), true)
		if err != nil || !strings.Contains(c.FetchError, "rate limit") {
			t.Fatalf("catalog = %+v, %v", c, err)
		}
		if want := clock.now().Add(5 * time.Minute); !m.arm64Cache.retryUntil.Equal(want) {
			t.Errorf("retryUntil = %v, want %v", m.arm64Cache.retryUntil, want)
		}
	})

	t.Run("bounds", func(t *testing.T) {
		for name, tt := range map[string]struct {
			header map[string]string
			want   time.Duration
		}{
			"far future":        {map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "99999999999"}, arm64MaxRetry},
			"reset in the past": {map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "1"}, arm64RetryAfter},
			"retry after huge":  {map[string]string{"Retry-After": "86400"}, arm64MaxRetry},
			"no hint":           {map[string]string{"X-RateLimit-Remaining": "0"}, arm64RetryAfter},
		} {
			t.Run(name, func(t *testing.T) {
				g := newARM64Server(t)
				g.setIntercept(limited(http.StatusForbidden, tt.header))
				m, _ := newARM64Manager(t, g)
				clock := newClock()
				m.now = clock.now
				if _, err := m.Catalog(t.Context(), true); err != nil {
					t.Fatal(err)
				}
				if want := clock.now().Add(tt.want); !m.arm64Cache.retryUntil.Equal(want) {
					t.Errorf("retryUntil = %v, want %v", m.arm64Cache.retryUntil, want)
				}
			})
		}
	})

	t.Run("token set", func(t *testing.T) {
		g := newARM64Server(t)
		g.setIntercept(limited(http.StatusTooManyRequests, nil))
		m, _ := newARM64Manager(t, g, func(o *Options) { o.GitHubToken = "ghp_x" })
		c, err := m.Catalog(t.Context(), true)
		if err != nil || !strings.Contains(c.FetchError, "rate limit") || strings.Contains(c.FetchError, "GITHUB_TOKEN") {
			t.Errorf("catalog = %+v, %v", c, err)
		}
	})

	t.Run("forbidden with quota left is not a rate limit", func(t *testing.T) {
		g := newARM64Server(t)
		g.setIntercept(limited(http.StatusForbidden, map[string]string{"X-RateLimit-Remaining": "4999"}))
		m, _ := newARM64Manager(t, g)
		c, err := m.Catalog(t.Context(), true)
		if err != nil || strings.Contains(c.FetchError, "rate limit") || !strings.Contains(c.FetchError, "403") {
			t.Errorf("catalog = %+v, %v", c, err)
		}
		if !m.arm64Cache.retryUntil.IsZero() {
			t.Error("a plain 403 blocks GitHub")
		}
	})
}

// TestARM64CatalogDuringInstall checks that the catalog is not held up by a
// download, and shows it.
func TestARM64CatalogDuringInstall(t *testing.T) {
	g := newARM64Server(t)
	g.addBuild("15.3", buildArchive(t, arm64ArchiveEntries("15.3")), arm64Opts{})
	m, _ := newARM64Manager(t, g)
	if _, err := m.Catalog(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	done, err := m.beginInstall("15.3")
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if _, err := m.Install(t.Context(), "15.3"); !errors.Is(err, ErrAlreadyInstalling) {
		t.Errorf("second install = %v", err)
	}
	c, err := m.Catalog(t.Context(), true)
	if err != nil || len(c.Available) != 1 || !c.Available[0].Installing {
		t.Errorf("available during install = %+v, %v", c.Available, err)
	}
}

func TestARM64Install(t *testing.T) {
	requireSymlinks(t)
	basesets := t.TempDir()
	if err := os.MkdirAll(filepath.Join(basesets, "opengfx-8.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	g := newARM64Server(t)
	versions := []string{"15.3", "jgrpp-0.74.0"}
	for _, v := range versions {
		g.addBuild(v, buildArchive(t, arm64ArchiveEntries(v)), arm64Opts{})
	}
	newManager := func(t *testing.T) (*Manager, arm64Servers) {
		return newARM64Manager(t, g, func(o *Options) {
			o.GitHubToken = "ghp_secret"
			o.BasesetDirs = []string{basesets}
		})
	}

	for _, version := range versions {
		flavor := FlavorOf(version)
		check := func(t *testing.T, m *Manager, got InstalledVersion) {
			t.Helper()
			bin := filepath.Join(m.dir, version, "openttd")
			if got.Version != version || got.Flavor != flavor || got.BinaryPath != bin || got.SizeBytes == 0 {
				t.Errorf("installed = %+v", got)
			}
			if data, err := os.ReadFile(bin); err != nil || string(data) != "#!fake arm64 "+version {
				t.Errorf("binary = %q, %v", data, err)
			}
			// What the build ships is kept, and OpenGFX is linked next to it.
			if data, err := os.ReadFile(filepath.Join(m.dir, version, "baseset", "extra.grf")); err != nil || string(data) != "extra" {
				t.Errorf("bundled baseset = %q, %v", data, err)
			}
			if data, err := os.ReadFile(filepath.Join(m.dir, version, "baseset", "openttd.grf")); err != nil || string(data) != "grf" {
				t.Errorf("bundled grf = %q, %v", data, err)
			}
			if target, err := os.Readlink(filepath.Join(m.dir, version, "baseset", "opengfx-8.0")); err != nil || target != filepath.Join(basesets, "opengfx-8.0") {
				t.Errorf("opengfx link = %q, %v", target, err)
			}
			if names := dirNames(t, m.dir); !slices.Equal(names, []string{version}) {
				t.Errorf("directory holds %v", names)
			}
			if p, err := m.BinaryPath(version); err != nil || p != bin {
				t.Errorf("BinaryPath = %q, %v", p, err)
			}
		}

		t.Run(string(flavor)+" listed build costs no API request", func(t *testing.T) {
			m, others := newManager(t)
			if _, err := m.Catalog(t.Context(), false); err != nil {
				t.Fatal(err)
			}
			listed := g.apiHits()
			got, err := m.Install(t.Context(), version)
			if err != nil {
				t.Fatal(err)
			}
			check(t, m, got)
			if g.apiHits() != listed {
				t.Errorf("install made %d API requests", g.apiHits()-listed)
			}
			reqs := g.seen()
			last := reqs[len(reqs)-1]
			if last.path != "/dl/"+version+"/openttd-"+version+"-linux-dedicated-arm64.tar.xz" {
				t.Errorf("downloaded %q", last.path)
			}
			if last.auth != "" {
				t.Errorf("download carried credentials: %q", last.auth)
			}
			others.untouched(t)

			// Installing again downloads nothing.
			hits := len(g.seen())
			if _, err := m.Install(t.Context(), version); err != nil || len(g.seen()) != hits {
				t.Errorf("reinstall: %v, %d new requests", err, len(g.seen())-hits)
			}
			c, err := m.Catalog(t.Context(), false)
			if err != nil {
				t.Fatal(err)
			}
			if i := slices.Index(availableVersions(c), version); i < 0 || !c.Available[i].Installed {
				t.Errorf("catalog after install: %+v", c.Available)
			}
			if err := m.Delete(version); err != nil {
				t.Error(err)
			}
		})

		t.Run(string(flavor)+" unlisted build is looked up once", func(t *testing.T) {
			m, others := newManager(t)
			before := g.apiHits()
			got, err := m.Install(t.Context(), version)
			if err != nil {
				t.Fatal(err)
			}
			check(t, m, got)
			if g.apiHits() != before+1 {
				t.Errorf("API requests = %d", g.apiHits()-before)
			}
			var lookup ghRequest
			for _, r := range g.seen() {
				if r.path == arm64ReleasePath {
					lookup = r
				}
			}
			if lookup.auth != "Bearer ghp_secret" || lookup.accept != "application/vnd.github+json" || lookup.userAgent != "openttd-server-manager" ||
				lookup.ifNoneMatch != "" {
				t.Errorf("lookup request = %+v", lookup)
			}
			others.untouched(t)
		})
	}

	t.Run("redirect to an allowed host", func(t *testing.T) {
		g := newARM64Server(t)
		g.addBuild("jgrpp-0.74.0", buildArchive(t, arm64ArchiveEntries("jgrpp-0.74.0")),
			arm64Opts{downloadURL: g.URL + "/redirect/jgrpp-0.74.0/openttd-jgrpp-0.74.0" + arm64AssetSuffix})
		m, _ := newARM64Manager(t, g, func(o *Options) { o.GitHubToken = "ghp_secret" })
		if _, err := m.Install(t.Context(), "jgrpp-0.74.0"); err != nil {
			t.Fatal(err)
		}
		redirected := false
		for _, r := range g.seen() {
			redirected = redirected || strings.HasPrefix(r.path, "/redirect/")
			if (strings.HasPrefix(r.path, "/dl/") || strings.HasPrefix(r.path, "/redirect/")) && r.auth != "" {
				t.Errorf("%s carried credentials", r.path)
			}
		}
		if !redirected {
			t.Error("the redirect was not followed")
		}
	})
}

func TestARM64InstallFailures(t *testing.T) {
	for _, version := range []string{"15.3", "jgrpp-0.74.0"} {
		t.Run(version, func(t *testing.T) {
			testARM64InstallFailures(t, version)
		})
	}
}

func testARM64InstallFailures(t *testing.T, version string) {
	archive := buildArchive(t, arm64ArchiveEntries(version))

	t.Run("unknown version", func(t *testing.T) {
		g := newARM64Server(t)
		g.addBuild("14.0", archive, arm64Opts{})
		m, others := newARM64Manager(t, g)
		if _, err := m.Install(t.Context(), version); !errors.Is(err, ErrNotFound) {
			t.Errorf("error = %v, want ErrNotFound", err)
		}
		if g.apiHits() != 1 {
			t.Errorf("API requests = %d", g.apiHits())
		}
		if m.isInstalling(version) {
			t.Error("still installing")
		}
		others.untouched(t)
	})

	t.Run("no release yet", func(t *testing.T) {
		g := newARM64Server(t)
		g.update(func(g *arm64Server) { g.missing = true })
		m, _ := newARM64Manager(t, g)
		if _, err := m.Install(t.Context(), version); !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "published yet") {
			t.Errorf("error = %v, want ErrNotFound", err)
		}
	})

	t.Run("unusable builds", func(t *testing.T) {
		g := newARM64Server(t)
		g.addBuild("15.3", archive, arm64Opts{digest: "none"})
		g.addBuild("jgrpp-0.74.0", archive, arm64Opts{digest: "sha256:abc"})
		g.addBuild("15.2", archive, arm64Opts{assetName: "openttd-15.2-linux-generic-arm64.tar.xz"})
		g.addBuild("13.4", archive, arm64Opts{})
		g.addBuild("jgrpp-0.60.0", archive, arm64Opts{})
		g.addBuild("15.1", archive, arm64Opts{noDownloadTo: true})
		m, _ := newARM64Manager(t, g)
		for _, v := range []string{"15.3", "jgrpp-0.74.0", "15.2", "13.4", "jgrpp-0.60.0", "15.1", "jgrpp-0.99.0"} {
			if _, err := m.Install(t.Context(), v); !errors.Is(err, ErrNotFound) {
				t.Errorf("Install(%s) = %v, want ErrNotFound", v, err)
			}
			if m.isInstalling(v) {
				t.Errorf("%s still installing", v)
			}
		}
		if names := dirNames(t, m.dir); len(names) != 0 {
			t.Errorf("left behind: %v", names)
		}
	})

	t.Run("invalid version", func(t *testing.T) {
		g := newARM64Server(t)
		m, _ := newARM64Manager(t, g)
		for _, v := range []string{"jgrpp-", "jgrpp-../x", "../15.3", "15.3/../x", "JGRPP-0.74.0"} {
			if _, err := m.Install(t.Context(), v); !errors.Is(err, ErrInvalidVersion) {
				t.Errorf("Install(%q) = %v", v, err)
			}
		}
		if g.apiHits() != 0 {
			t.Error("GitHub queried for an invalid version")
		}
	})

	t.Run("checksum", func(t *testing.T) {
		g := newARM64Server(t)
		g.addBuild(version, archive, arm64Opts{digest: "sha256:" + strings.Repeat("a", 64)})
		m, _ := newARM64Manager(t, g)
		if _, err := m.Install(t.Context(), version); !errors.Is(err, ErrChecksumMismatch) {
			t.Fatalf("error = %v, want ErrChecksumMismatch", err)
		}
		if names := dirNames(t, m.dir); len(names) != 0 {
			t.Errorf("left behind: %v", names)
		}
		if m.isInstalling(version) {
			t.Error("still installing")
		}
	})

	t.Run("corrupt archive", func(t *testing.T) {
		g := newARM64Server(t)
		g.addBuild(version, []byte("garbage garbage garbage"), arm64Opts{})
		m, _ := newARM64Manager(t, g)
		if _, err := m.Install(t.Context(), version); err == nil || !strings.Contains(err.Error(), "xz") {
			t.Errorf("error = %v", err)
		}
		if names := dirNames(t, m.dir); len(names) != 0 {
			t.Errorf("left behind: %v", names)
		}
	})

	t.Run("archive without a binary", func(t *testing.T) {
		top := "openttd-" + version + "-linux-dedicated-arm64/"
		g := newARM64Server(t)
		g.addBuild(version, buildArchive(t, []entry{file(top+"readme", "x", 0o644)}), arm64Opts{})
		m, _ := newARM64Manager(t, g)
		if _, err := m.Install(t.Context(), version); err == nil || !strings.Contains(err.Error(), "no openttd binary") {
			t.Errorf("error = %v", err)
		}
	})

	t.Run("download is missing", func(t *testing.T) {
		g := newARM64Server(t)
		g.addBuild(version, archive, arm64Opts{})
		g.update(func(g *arm64Server) { clear(g.archives) })
		m, _ := newARM64Manager(t, g)
		if _, err := m.Install(t.Context(), version); !errors.Is(err, ErrNotFound) {
			t.Errorf("error = %v, want ErrNotFound", err)
		}
	})

	t.Run("download host", func(t *testing.T) {
		for name, tt := range map[string]struct{ url, message string }{
			"foreign host": {"https://evil.example/openttd.tar.xz", "not allowed"},
			"lookalike":    {"https://github.com.evil.example/x.tar.xz", "not allowed"},
			"credentials":  {"https://user:pw@github.com/x.tar.xz", "credentials"},
			"file":         {"file:///etc/passwd", "not allowed"},
			"other port":   {"https://github.com:8443/x.tar.xz", "not allowed"},
		} {
			t.Run(name, func(t *testing.T) {
				g := newARM64Server(t)
				g.addBuild(version, archive, arm64Opts{downloadURL: tt.url})
				m, _ := newARM64Manager(t, g)
				_, err := m.Install(t.Context(), version)
				if err == nil || !strings.Contains(err.Error(), tt.message) {
					t.Errorf("error = %v, want %q", err, tt.message)
				}
				if g.downloadHits() != 0 {
					t.Error("a download was attempted")
				}
				if names := dirNames(t, m.dir); len(names) != 0 {
					t.Errorf("left behind: %v", names)
				}
			})
		}
	})

	t.Run("plain http needs the insecure option", func(t *testing.T) {
		g := newARM64Server(t)
		g.addBuild(version, archive, arm64Opts{})
		m, _ := newARM64Manager(t, g, func(o *Options) { o.AllowInsecureDownloadHosts = false })
		if _, err := m.Install(t.Context(), version); err == nil || !strings.Contains(err.Error(), "scheme") {
			t.Errorf("error = %v", err)
		}
		if g.downloadHits() != 0 {
			t.Error("a download was attempted")
		}
	})

	t.Run("redirect to a foreign host", func(t *testing.T) {
		g := newARM64Server(t)
		g.addBuild(version, archive, arm64Opts{})
		g.update(func(g *arm64Server) { g.assets[0]["browser_download_url"] = g.URL + "/evil-redirect/" + version })
		m, _ := newARM64Manager(t, g)
		_, err := m.Install(t.Context(), version)
		if err == nil || !strings.Contains(err.Error(), "not allowed") {
			t.Errorf("error = %v", err)
		}
		if names := dirNames(t, m.dir); len(names) != 0 {
			t.Errorf("left behind: %v", names)
		}
	})

	t.Run("rate limited lookup", func(t *testing.T) {
		g := newARM64Server(t)
		g.setIntercept(func(w http.ResponseWriter, _ *http.Request) bool {
			w.Header().Set("Retry-After", "600")
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return true
		})
		m, _ := newARM64Manager(t, g)
		clock := newClock()
		m.now = clock.now

		if _, err := m.Install(t.Context(), version); !errors.Is(err, ErrRateLimited) {
			t.Fatalf("error = %v, want ErrRateLimited", err)
		}
		if m.isInstalling(version) {
			t.Error("still installing")
		}
		// The refusal is remembered: neither another installation nor the
		// catalog asks GitHub again.
		hits := g.apiHits()
		if _, err := m.Install(t.Context(), version); !errors.Is(err, ErrRateLimited) {
			t.Errorf("second install = %v", err)
		}
		c, err := m.Catalog(t.Context(), true)
		if err != nil || !strings.Contains(c.FetchError, "rate limit") || !strings.Contains(c.JGRPPFetchError, "rate limit") {
			t.Errorf("catalog = %+v, %v", c, err)
		}
		if g.apiHits() != hits {
			t.Errorf("GitHub queried %d more times", g.apiHits()-hits)
		}
		clock.advance(11 * time.Minute)
		if _, err := m.Install(t.Context(), version); !errors.Is(err, ErrRateLimited) || g.apiHits() != hits+1 {
			t.Errorf("after the pause: %v, hits %d", err, g.apiHits()-hits)
		}
	})
}

// TestAMD64IgnoresARM64Release checks that the amd64 behaviour is untouched
// by the arm64 provider.
func TestAMD64IgnoresARM64Release(t *testing.T) {
	g := arm64Fixture(t)
	server := newCDN(t)
	server.set("/latest.yaml", latestYAML)
	server.set("/", indexHTML)
	m := newTestManager(t, server, func(o *Options) { o.ARM64BaseURL, o.AllowInsecureDownloadHosts = g.apiURL(), true })
	if m.isARM64() || !m.supportedPlatform() {
		t.Fatal("linux/amd64 is not a plain supported platform")
	}
	c, err := m.Catalog(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"16.0-RC2", "15.3", "15.2", "14.0", "14.0-RC1", "14.0-beta1"}; !slices.Equal(availableVersions(c), want) {
		t.Errorf("available = %v", availableVersions(c))
	}
	if _, err := m.Install(t.Context(), "jgrpp-0.60.0"); !errors.Is(err, ErrNotFound) {
		t.Errorf("install = %v", err)
	}
	if reqs := g.seen(); len(reqs) != 0 {
		t.Errorf("the arm64 release was queried on amd64: %+v", reqs)
	}
}
