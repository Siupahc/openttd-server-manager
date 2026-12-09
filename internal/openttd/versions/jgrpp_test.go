package versions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

const ghRepoPath = "/repos/JGRennison/OpenTTD-patches"

// ghRequest is what the fake GitHub saw of a request.
type ghRequest struct {
	path, query, auth, accept, userAgent, ifNoneMatch string
}

// ghServer fakes the GitHub API of the JGRPP repository and the hosts that
// serve its release assets.
type ghServer struct {
	*httptest.Server
	mu       sync.Mutex
	releases []map[string]any
	archives map[string][]byte // by path
	requests []ghRequest
	etag     string
	// intercept, if set, may answer API requests itself; it returns whether it
	// did.
	intercept func(w http.ResponseWriter, r *http.Request) bool
	// gate, when set, holds archive downloads until it is closed; started
	// receives a value as each one begins.
	gate    chan struct{}
	started chan struct{}
}

func newGitHub(t *testing.T) *ghServer {
	t.Helper()
	g := &ghServer{archives: map[string][]byte{}, etag: `"v1"`}
	g.Server = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.Close)
	return g
}

func (g *ghServer) apiURL() string { return g.URL + ghRepoPath }

func (g *ghServer) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.requests = append(g.requests, ghRequest{
		path: r.URL.Path, query: r.URL.RawQuery, auth: r.Header.Get("Authorization"),
		accept: r.Header.Get("Accept"), userAgent: r.Header.Get("User-Agent"), ifNoneMatch: r.Header.Get("If-None-Match"),
	})
	intercept, etag, gate, started := g.intercept, g.etag, g.gate, g.started
	releases := slices.Clone(g.releases)
	data, isArchive := g.archives[r.URL.Path]
	g.mu.Unlock()

	switch {
	case isArchive:
		if gate != nil {
			started <- struct{}{}
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		_, _ = w.Write(data)
	case strings.HasPrefix(r.URL.Path, "/redirect/"):
		http.Redirect(w, r, "/dl/"+strings.TrimPrefix(r.URL.Path, "/redirect/"), http.StatusFound)
	case strings.HasPrefix(r.URL.Path, "/evil-redirect/"):
		http.Redirect(w, r, "http://evil.invalid/x.tar.xz", http.StatusFound)
	case !strings.HasPrefix(r.URL.Path, ghRepoPath+"/"):
		http.NotFound(w, r)
	case intercept != nil && intercept(w, r):
	case r.URL.Path == ghRepoPath+"/releases":
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		_ = json.NewEncoder(w).Encode(releases)
	case strings.HasPrefix(r.URL.Path, ghRepoPath+"/releases/tags/"):
		tag := strings.TrimPrefix(r.URL.Path, ghRepoPath+"/releases/tags/")
		for _, rel := range releases {
			if rel["tag_name"] == tag {
				_ = json.NewEncoder(w).Encode(rel)
				return
			}
		}
		http.NotFound(w, r)
	default:
		http.NotFound(w, r)
	}
}

// count returns the number of requests whose path matches.
func (g *ghServer) count(match func(path string) bool) int {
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

func (g *ghServer) listHits() int {
	return g.count(func(p string) bool { return p == ghRepoPath+"/releases" })
}

func (g *ghServer) tagHits() int {
	return g.count(func(p string) bool { return strings.HasPrefix(p, ghRepoPath+"/releases/tags/") })
}

func (g *ghServer) apiHits() int {
	return g.count(func(p string) bool { return strings.HasPrefix(p, ghRepoPath+"/") })
}

func (g *ghServer) downloadHits() int {
	return g.count(func(p string) bool { return strings.HasPrefix(p, "/dl/") || strings.HasPrefix(p, "/redirect/") })
}

func (g *ghServer) seen() []ghRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.requests)
}

func (g *ghServer) setIntercept(f func(w http.ResponseWriter, r *http.Request) bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.intercept = f
}

// jgrppOpts describes a release of the fake GitHub.
type jgrppOpts struct {
	prerelease, draft bool
	digest            string // "" means the right one; "none" omits it
	assetName         string // "" means the dedicated archive
	downloadPath      string // "" means /dl/<tag>/<asset>
	downloadURL       string // overrides the whole URL
}

func jgrppArchiveEntries(tag string) []entry {
	top := "openttd-" + tag + "-linux-dedicated-amd64/"
	return []entry{
		{name: top, typ: '5', mode: 0o755},
		file(top+"openttd", "#!fake jgrpp "+tag, 0o755),
		{name: top + "baseset/", typ: '5', mode: 0o755},
		file(top+"baseset/openttd.grf", "grf", 0o644),
		file(top+"baseset/extra.grf", "extra", 0o644),
	}
}

// addRelease publishes a release of the repository, and its archive.
func (g *ghServer) addRelease(tag string, archive []byte, o jgrppOpts) {
	g.mu.Lock()
	defer g.mu.Unlock()
	name := o.assetName
	if name == "" {
		name = "openttd-" + tag + "-linux-dedicated-amd64.tar.xz"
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
	path := o.downloadPath
	if path == "" {
		path = "/dl/" + tag + "/" + name
	}
	g.archives[path] = archive
	asset := map[string]any{"name": name, "browser_download_url": g.URL + path, "digest": nil}
	if o.downloadURL != "" {
		asset["browser_download_url"] = o.downloadURL
	}
	if digest != "" {
		asset["digest"] = digest
	}
	generic := map[string]any{
		"name": "openttd-" + tag + "-linux-generic-amd64.tar.xz", "browser_download_url": g.URL + "/dl/generic",
		"digest": "sha256:" + strings.Repeat("0", 64),
	}
	g.releases = append(g.releases, map[string]any{
		"tag_name": tag, "draft": o.draft, "prerelease": o.prerelease,
		"assets": []any{generic, asset},
	})
}

func newJGRPPManager(t *testing.T, gh *ghServer, c *cdn, modify ...func(*Options)) *Manager {
	t.Helper()
	if c == nil {
		c = newCDN(t)
	}
	return newTestManager(t, c, append([]func(*Options){func(o *Options) {
		o.JGRPPBaseURL, o.AllowInsecureDownloadHosts = gh.apiURL(), true
	}}, modify...)...)
}

// fakeClock is a settable clock for Manager.now.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *fakeClock { return &fakeClock{t: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)} }

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func TestFlavorOf(t *testing.T) {
	for v, want := range map[string]Flavor{
		"15.3": FlavorVanilla, "16.0-RC2": FlavorVanilla, "": FlavorVanilla, "OpenTTD 15.3": FlavorVanilla,
		"jgrpp-0.74.0": FlavorJGRPP, "jgrpp-0.66-rc1": FlavorJGRPP, "JGRPP-0.74.0": FlavorJGRPP,
		"OpenTTD jgrpp-0.74.0": FlavorJGRPP, "  jgrpp-0.74.0 ": FlavorJGRPP, "jgrpp": FlavorVanilla,
		"15.3-jgrpp-1": FlavorVanilla,
	} {
		if got := FlavorOf(v); got != want {
			t.Errorf("FlavorOf(%q) = %q, want %q", v, got, want)
		}
	}
	for in, want := range map[string]string{"jgrpp-0.74.0": "0.74.0", "15.3": "15.3", "": "", "jgrpp-": ""} {
		if got := StripFlavor(in); got != want {
			t.Errorf("StripFlavor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateJGRPPVersion(t *testing.T) {
	for _, v := range []string{"jgrpp-0.74.0", "jgrpp-0.65.4", "jgrpp-0.66-rc1", "jgrpp-1.0", "jgrpp-0.10.0-RC1.1",
		"15.3-" + strings.Repeat("a", 35)} {
		if err := ValidateVersion(v); err != nil {
			t.Errorf("%q: %v", v, err)
		}
	}
	for _, v := range []string{"jgrpp-", "jgrpp-0", "jgrpp-0.74.0/", "jgrpp-../x", "jgrpp-0..74", "jgrpp-0.74.0-", "jgrpp-0.74-a/b",
		"JGRPP-0.74.0", "jgrpp_0.74.0", "jgrpp-jgrpp-0.74.0", "xjgrpp-0.74.0", "jgrpp-v0.74.0", "jgrpp-0.74.0 ", "jgrpp-0.74.0\n",
		"jgrpp-0.74.0-" + strings.Repeat("a", 30), strings.Repeat("1.", 20) + "1"} {
		if err := ValidateVersion(v); !errors.Is(err, ErrInvalidVersion) {
			t.Errorf("%q: error = %v, want ErrInvalidVersion", v, err)
		}
	}
	// Exactly the longest accepted version.
	longest := "jgrpp-1.0-" + strings.Repeat("a", maxVersionLen-len("jgrpp-1.0-"))
	if len(longest) != maxVersionLen || ValidateVersion(longest) != nil || ValidateVersion(longest+"a") == nil {
		t.Errorf("length limit: %q", longest)
	}
}

func TestChannelOf(t *testing.T) {
	for v, want := range map[string]string{
		"15.3": "stable", "16.0-RC2": "testing", "14.0-beta1": "testing",
		"jgrpp-0.74.0": "stable", "jgrpp-0.66.0": "stable", "jgrpp-0.66-rc1": "testing", "jgrpp-0.75.0-beta2": "testing",
	} {
		if got := channelOf(v); got != want {
			t.Errorf("channelOf(%q) = %q, want %q", v, got, want)
		}
	}
}

func TestSupportedRelease(t *testing.T) {
	for v, want := range map[string]bool{
		"14.0": true, "15.3": true, "16.0-RC2": true, "100.0": true, "13.4": false, "9.0": false, "1.10.3": false,
		"jgrpp-0.65.4": true, "jgrpp-0.65.5": true, "jgrpp-0.66.0": true, "jgrpp-0.74.0": true, "jgrpp-1.0": true,
		"jgrpp-0.66-rc1": true, "jgrpp-0.65.3": false, "jgrpp-0.65.0": false, "jgrpp-0.64.0": false, "jgrpp-0.10.0": false,
		"jgrpp-0.65.4-rc1": false,
	} {
		if got := supportedRelease(v); got != want {
			t.Errorf("supportedRelease(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestCompareJGRPPVersions(t *testing.T) {
	want := []string{"jgrpp-0.65.4", "jgrpp-0.66-beta1", "jgrpp-0.66-rc1", "jgrpp-0.66-rc2", "jgrpp-0.66-rc10", "jgrpp-0.66.0",
		"jgrpp-0.66.1", "jgrpp-0.67.0", "jgrpp-0.74.0", "jgrpp-0.100.0", "jgrpp-1.0.0"}
	got := slices.Clone(want)
	slices.Reverse(got)
	slices.SortFunc(got, compareVersions)
	if !slices.Equal(got, want) {
		t.Errorf("sorted = %v, want %v", got, want)
	}
	for _, p := range [][2]string{{"jgrpp-0.66-rc1", "jgrpp-0.66.0"}, {"jgrpp-0.66.0", "jgrpp-0.74.0"}} {
		if compareVersions(p[0], p[1]) >= 0 || compareVersions(p[1], p[0]) <= 0 {
			t.Errorf("%s should be older than %s", p[0], p[1])
		}
	}
	if compareVersions("jgrpp-0.74.0", "jgrpp-0.74.0") != 0 || compareVersions("jgrpp-0.74", "jgrpp-0.74.0") == 1 {
		t.Error("equal versions are not equal")
	}
}

func TestCompareAcrossFlavors(t *testing.T) {
	// Every vanilla version is older than every JGRPP version, whatever the
	// numbers say, and the order is a total one.
	for _, vanilla := range []string{"1.0", "9.0", "15.3", "16.0-RC2", "100.0"} {
		for _, jgrpp := range []string{"jgrpp-0.1.0", "jgrpp-0.65.4", "jgrpp-0.74.0", "jgrpp-1.0"} {
			if compareVersions(vanilla, jgrpp) != -1 || compareVersions(jgrpp, vanilla) != 1 {
				t.Errorf("%s vs %s: %d, %d", vanilla, jgrpp, compareVersions(vanilla, jgrpp), compareVersions(jgrpp, vanilla))
			}
		}
	}
	mixed := []string{"jgrpp-0.74.0", "15.3", "jgrpp-0.66-rc1", "14.0", "16.0-RC2"}
	slices.SortFunc(mixed, compareVersions)
	if want := []string{"14.0", "15.3", "16.0-RC2", "jgrpp-0.66-rc1", "jgrpp-0.74.0"}; !slices.Equal(mixed, want) {
		t.Errorf("sorted = %v, want %v", mixed, want)
	}
}

func TestInstalledFlavors(t *testing.T) {
	m := newTestManager(t, newCDN(t))
	fakeInstall(t, m, "15.3")
	fakeInstall(t, m, "jgrpp-0.74.0")
	fakeInstall(t, m, "jgrpp-0.66.0")
	if err := os.MkdirAll(filepath.Join(m.dir, "jgrpp-bogus"), 0o755); err != nil {
		t.Fatal(err)
	}

	list, err := m.Installed()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, v := range list {
		got = append(got, string(v.Flavor)+":"+v.Version)
	}
	if want := []string{"jgrpp:jgrpp-0.74.0", "jgrpp:jgrpp-0.66.0", "vanilla:15.3"}; !slices.Equal(got, want) {
		t.Errorf("installed = %v, want %v", got, want)
	}
	if p, err := m.BinaryPath("jgrpp-0.74.0"); err != nil || p != filepath.Join(m.dir, "jgrpp-0.74.0", "openttd") {
		t.Errorf("BinaryPath = %q, %v", p, err)
	}
	if err := m.Delete("jgrpp-0.66.0"); err != nil {
		t.Error(err)
	}
}

// jgrppFixture is a GitHub with a typical selection of releases.
func jgrppFixture(t *testing.T) *ghServer {
	t.Helper()
	gh := newGitHub(t)
	archive := buildArchive(t, jgrppArchiveEntries("x"))
	gh.addRelease("jgrpp-0.74.0", archive, jgrppOpts{})
	gh.addRelease("jgrpp-0.75.0-rc1", archive, jgrppOpts{prerelease: true})
	gh.addRelease("jgrpp-0.73.0", archive, jgrppOpts{})
	gh.addRelease("jgrpp-0.65.4", archive, jgrppOpts{})
	gh.addRelease("jgrpp-0.65.3", archive, jgrppOpts{})                                                             // too old
	gh.addRelease("jgrpp-0.80.0", archive, jgrppOpts{draft: true})                                                  // draft
	gh.addRelease("jgrpp-0.72.0", archive, jgrppOpts{digest: "none"})                                               // no digest
	gh.addRelease("jgrpp-0.71.0", archive, jgrppOpts{digest: "sha256:" + strings.Repeat("A", 64)})                  // uppercase hex
	gh.addRelease("jgrpp-0.70.0", archive, jgrppOpts{digest: "sha1:" + strings.Repeat("a", 40)})                    // wrong algorithm
	gh.addRelease("jgrpp-0.69.0", archive, jgrppOpts{assetName: "openttd-jgrpp-0.69.0-linux-generic-amd64.tar.xz"}) // wrong flavor of archive
	gh.addRelease("v1.0", archive, jgrppOpts{})                                                                     // not a jgrpp tag
	gh.addRelease("jgrpp-0.68.0-pre", archive, jgrppOpts{})                                                         // dash makes it testing
	return gh
}

func TestJGRPPCatalog(t *testing.T) {
	gh := jgrppFixture(t)
	server := newCDN(t)
	server.set("/latest.yaml", latestYAML)
	server.set("/", indexHTML)
	m := newJGRPPManager(t, gh, server, func(o *Options) { o.GitHubToken = "ghp_secret" })
	fakeInstall(t, m, "jgrpp-0.74.0")
	fakeInstall(t, m, "15.3")

	c, err := m.Catalog(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if c.FetchError != "" || c.JGRPPFetchError != "" || c.CheckedAt == "" || c.JGRPPCheckedAt == "" {
		t.Errorf("catalog = %+v", c)
	}
	if c.LatestStable != "15.3" || c.LatestTesting != "16.0-RC2" || c.DefaultVersion != "15.3" || c.DefaultFlavor != FlavorVanilla {
		t.Errorf("vanilla fields = %+v", c)
	}
	if c.LatestJGRPPStable != "jgrpp-0.74.0" || c.LatestJGRPPTesting != "jgrpp-0.75.0-rc1" {
		t.Errorf("jgrpp latest = %q, %q", c.LatestJGRPPStable, c.LatestJGRPPTesting)
	}
	// Vanilla first, then JGRPP, each newest first.
	want := []string{"16.0-RC2", "15.3", "15.2", "14.0", "14.0-RC1", "14.0-beta1",
		"jgrpp-0.75.0-rc1", "jgrpp-0.74.0", "jgrpp-0.73.0", "jgrpp-0.68.0-pre", "jgrpp-0.65.4"}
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
		"15.3": {FlavorVanilla, "stable", true}, "16.0-RC2": {FlavorVanilla, "testing", false},
		"jgrpp-0.74.0": {FlavorJGRPP, "stable", true}, "jgrpp-0.75.0-rc1": {FlavorJGRPP, "testing", false},
		"jgrpp-0.68.0-pre": {FlavorJGRPP, "testing", false}, "jgrpp-0.73.0": {FlavorJGRPP, "stable", false},
	} {
		r := byVersion[version]
		if r.Flavor != expect.flavor || r.Channel != expect.channel || r.Installed != expect.installed {
			t.Errorf("%s = %+v, want %+v", version, r, expect)
		}
	}
	if r := byVersion["jgrpp-0.74.0"]; r.SizeBytes != 3 || r.InstalledAt == "" {
		t.Errorf("installed jgrpp = %+v", r)
	}
	for _, v := range c.Installed {
		if v.Flavor != FlavorOf(v.Version) {
			t.Errorf("installed %+v has the wrong flavor", v)
		}
	}

	reqs := gh.seen()
	if len(reqs) != 1 || reqs[0].path != ghRepoPath+"/releases" || reqs[0].query != "per_page=30" {
		t.Fatalf("requests = %+v", reqs)
	}
	if r := reqs[0]; r.accept != "application/vnd.github+json" || r.userAgent != "openttd-server-manager" ||
		r.auth != "Bearer ghp_secret" || r.ifNoneMatch != "" {
		t.Errorf("headers = %+v", r)
	}

	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"latestStable"`, `"latestTesting"`, `"defaultVersion"`, `"defaultFlavor":"vanilla"`, `"supportedPlatform"`,
		`"platform"`, `"installed"`, `"available"`, `"checkedAt"`, `"latestJgrppStable":"jgrpp-0.74.0"`,
		`"latestJgrppTesting":"jgrpp-0.75.0-rc1"`, `"jgrppCheckedAt"`, `"flavor":"jgrpp"`, `"flavor":"vanilla"`} {
		if !strings.Contains(string(data), key) {
			t.Errorf("JSON lacks %s: %s", key, data)
		}
	}
	if strings.Contains(string(data), "ghp_secret") || strings.Contains(string(data), "fetchError") {
		t.Errorf("JSON = %s", data)
	}
}

func TestJGRPPDefaultFlavor(t *testing.T) {
	m := newJGRPPManager(t, newGitHub(t), nil, func(o *Options) { o.DefaultVersion = "jgrpp-0.74.0" })
	c, err := m.Catalog(t.Context(), false)
	if err != nil || c.DefaultFlavor != FlavorJGRPP || c.DefaultVersion != "jgrpp-0.74.0" {
		t.Errorf("catalog = %+v, %v", c, err)
	}
}

func TestJGRPPLatestTestingOnlyWhenNewer(t *testing.T) {
	gh := newGitHub(t)
	archive := buildArchive(t, jgrppArchiveEntries("x"))
	gh.addRelease("jgrpp-0.74.0", archive, jgrppOpts{})
	gh.addRelease("jgrpp-0.70.0-rc1", archive, jgrppOpts{})
	m := newJGRPPManager(t, gh, nil)
	c, err := m.Catalog(t.Context(), false)
	if err != nil || c.LatestJGRPPStable != "jgrpp-0.74.0" || c.LatestJGRPPTesting != "" {
		t.Errorf("catalog = %+v, %v", c, err)
	}

	// Without any stable release, the testing one is the latest.
	gh = newGitHub(t)
	gh.addRelease("jgrpp-0.70.0-rc1", archive, jgrppOpts{})
	m = newJGRPPManager(t, gh, nil)
	if c, err := m.Catalog(t.Context(), false); err != nil || c.LatestJGRPPStable != "" || c.LatestJGRPPTesting != "jgrpp-0.70.0-rc1" {
		t.Errorf("catalog = %+v, %v", c, err)
	}

	// The GitHub prerelease flag is honoured even for a plain tag.
	gh = newGitHub(t)
	gh.addRelease("jgrpp-0.74.0", archive, jgrppOpts{})
	gh.addRelease("jgrpp-0.75.0", archive, jgrppOpts{prerelease: true})
	m = newJGRPPManager(t, gh, nil)
	if c, err := m.Catalog(t.Context(), false); err != nil || c.LatestJGRPPStable != "jgrpp-0.74.0" || c.LatestJGRPPTesting != "jgrpp-0.75.0" {
		t.Errorf("catalog = %+v, %v", c, err)
	}
}

func TestJGRPPNoAuthorizationWithoutToken(t *testing.T) {
	gh := jgrppFixture(t)
	m := newJGRPPManager(t, gh, nil)
	if _, err := m.Catalog(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if reqs := gh.seen(); len(reqs) != 1 || reqs[0].auth != "" {
		t.Errorf("requests = %+v", reqs)
	}
}

func TestJGRPPCacheAndETag(t *testing.T) {
	gh := jgrppFixture(t)
	m := newJGRPPManager(t, gh, nil)
	clock := newClock()
	m.now = clock.now

	first, err := m.Catalog(t.Context(), false)
	if err != nil || first.JGRPPFetchError != "" {
		t.Fatalf("catalog = %+v, %v", first, err)
	}
	if _, err := m.Catalog(t.Context(), false); err != nil || gh.listHits() != 1 {
		t.Errorf("cached catalog queried GitHub (hits %d, err %v)", gh.listHits(), err)
	}
	clock.advance(jgrppCacheTTL - time.Second)
	if _, err := m.Catalog(t.Context(), false); err != nil || gh.listHits() != 1 {
		t.Errorf("cache expired too early (hits %d)", gh.listHits())
	}

	// A forced refresh asks again, with the ETag, and a 304 keeps the data.
	clock.advance(time.Minute)
	second, err := m.Catalog(t.Context(), true)
	if err != nil || gh.listHits() != 2 {
		t.Fatalf("forced refresh: hits %d, err %v", gh.listHits(), err)
	}
	if reqs := gh.seen(); reqs[1].ifNoneMatch != `"v1"` {
		t.Errorf("If-None-Match = %q", reqs[1].ifNoneMatch)
	}
	if !slices.Equal(availableVersions(second), availableVersions(first)) || second.LatestJGRPPStable != first.LatestJGRPPStable ||
		second.JGRPPFetchError != "" {
		t.Errorf("after 304: %+v", second)
	}
	if second.JGRPPCheckedAt == first.JGRPPCheckedAt {
		t.Errorf("a 304 did not renew the check time (%s)", second.JGRPPCheckedAt)
	}

	// An expired cache is refreshed by a plain call as well.
	clock.advance(jgrppCacheTTL + time.Second)
	if _, err := m.Catalog(t.Context(), false); err != nil || gh.listHits() != 3 {
		t.Errorf("expired cache: hits %d, err %v", gh.listHits(), err)
	}

	// New data under a new ETag replaces the old.
	gh.mu.Lock()
	gh.etag = `"v2"`
	gh.mu.Unlock()
	gh.addRelease("jgrpp-0.76.0", buildArchive(t, jgrppArchiveEntries("x")), jgrppOpts{})
	third, err := m.Catalog(t.Context(), true)
	if err != nil || third.LatestJGRPPStable != "jgrpp-0.76.0" {
		t.Errorf("after change: %+v, %v", third, err)
	}
	if _, err := m.Catalog(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if reqs := gh.seen(); reqs[len(reqs)-1].ifNoneMatch != `"v2"` {
		t.Errorf("last If-None-Match = %q", reqs[len(reqs)-1].ifNoneMatch)
	}
}

func TestJGRPPErrorsAreIsolated(t *testing.T) {
	t.Run("github down", func(t *testing.T) {
		gh := jgrppFixture(t)
		gh.setIntercept(func(w http.ResponseWriter, _ *http.Request) bool {
			http.Error(w, "down", http.StatusBadGateway)
			return true
		})
		server := newCDN(t)
		server.set("/latest.yaml", latestYAML)
		server.set("/", indexHTML)
		m := newJGRPPManager(t, gh, server)
		clock := newClock()
		m.now = clock.now

		c, err := m.Catalog(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		if c.FetchError != "" || c.CheckedAt == "" || c.LatestStable != "15.3" || c.LatestTesting != "16.0-RC2" {
			t.Errorf("vanilla affected: %+v", c)
		}
		if want := []string{"16.0-RC2", "15.3", "15.2", "14.0", "14.0-RC1", "14.0-beta1"}; !slices.Equal(availableVersions(c), want) {
			t.Errorf("available = %v", availableVersions(c))
		}
		if !strings.Contains(c.JGRPPFetchError, "502") || c.JGRPPCheckedAt != "" || c.LatestJGRPPStable != "" {
			t.Errorf("jgrpp = %+v", c)
		}

		// The failure is not retried at once, but after a short while.
		if _, err := m.Catalog(t.Context(), false); err != nil || gh.listHits() != 1 {
			t.Errorf("failure retried at once (hits %d)", gh.listHits())
		}
		clock.advance(jgrppRetryAfter + time.Second)
		if _, err := m.Catalog(t.Context(), false); err != nil || gh.listHits() != 2 {
			t.Errorf("failure not retried (hits %d)", gh.listHits())
		}

		// Recovery, then an outage again: the stale list is kept.
		gh.setIntercept(nil)
		good, err := m.Catalog(t.Context(), true)
		if err != nil || good.JGRPPFetchError != "" || good.LatestJGRPPStable != "jgrpp-0.74.0" {
			t.Fatalf("recovered: %+v, %v", good, err)
		}
		gh.setIntercept(func(w http.ResponseWriter, _ *http.Request) bool {
			http.Error(w, "down", http.StatusBadGateway)
			return true
		})
		stale, err := m.Catalog(t.Context(), true)
		if err != nil || stale.JGRPPFetchError == "" || stale.JGRPPCheckedAt != good.JGRPPCheckedAt ||
			!slices.Equal(availableVersions(stale), availableVersions(good)) {
			t.Errorf("stale: %+v, %v", stale, err)
		}
	})

	t.Run("vanilla down", func(t *testing.T) {
		gh := jgrppFixture(t)
		server := newCDN(t)
		server.down.Store(true)
		m := newJGRPPManager(t, gh, server)
		c, err := m.Catalog(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		if c.FetchError == "" || c.CheckedAt != "" || c.JGRPPFetchError != "" || c.JGRPPCheckedAt == "" {
			t.Errorf("catalog = %+v", c)
		}
		if got := availableVersions(c); len(got) != 5 || got[0] != "jgrpp-0.75.0-rc1" || c.LatestJGRPPStable != "jgrpp-0.74.0" {
			t.Errorf("available = %v", got)
		}
	})

	t.Run("garbage", func(t *testing.T) {
		gh := newGitHub(t)
		gh.setIntercept(func(w http.ResponseWriter, _ *http.Request) bool {
			_, _ = w.Write([]byte("<html>not json"))
			return true
		})
		m := newJGRPPManager(t, gh, nil)
		c, err := m.Catalog(t.Context(), false)
		if err != nil || !strings.Contains(c.JGRPPFetchError, "parse jgrpp releases") {
			t.Errorf("catalog = %+v, %v", c, err)
		}
	})

	t.Run("nothing installable", func(t *testing.T) {
		gh := newGitHub(t)
		gh.addRelease("jgrpp-0.74.0", buildArchive(t, jgrppArchiveEntries("x")), jgrppOpts{digest: "none"})
		m := newJGRPPManager(t, gh, nil)
		c, err := m.Catalog(t.Context(), false)
		if err != nil || !strings.Contains(c.JGRPPFetchError, "no installable release") || len(c.Available) != 0 {
			t.Errorf("catalog = %+v, %v", c, err)
		}
	})

	t.Run("cancelled", func(t *testing.T) {
		m := newJGRPPManager(t, newGitHub(t), nil)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := m.Catalog(ctx, true); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v", err)
		}
		if !m.jgrppCache.attempted.IsZero() {
			t.Error("a cancelled caller was remembered as a failure of GitHub")
		}
	})
}

func TestJGRPPRateLimit(t *testing.T) {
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
		gh := jgrppFixture(t)
		server := newCDN(t)
		server.set("/latest.yaml", latestYAML)
		server.set("/", indexHTML)
		m := newJGRPPManager(t, gh, server)
		clock := newClock()
		m.now = clock.now

		// A good fetch first, so that stale data exists.
		good, err := m.Catalog(t.Context(), false)
		if err != nil || good.JGRPPFetchError != "" {
			t.Fatal(err, good.JGRPPFetchError)
		}
		clock.advance(jgrppCacheTTL)
		reset := clock.now().Add(20 * time.Minute)
		gh.setIntercept(limited(http.StatusForbidden, map[string]string{
			"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(reset.Unix(), 10),
		}))

		c, err := m.Catalog(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(c.JGRPPFetchError, "rate limit") || !strings.Contains(c.JGRPPFetchError, "GITHUB_TOKEN") {
			t.Errorf("jgrpp error = %q", c.JGRPPFetchError)
		}
		if c.FetchError != "" || c.LatestStable != "15.3" || c.CheckedAt == "" {
			t.Errorf("vanilla affected: %+v", c)
		}
		if c.LatestJGRPPStable != "jgrpp-0.74.0" || len(c.Available) != len(good.Available) {
			t.Errorf("stale data lost: %+v", c)
		}
		if !m.jgrppCache.retryUntil.Equal(time.Unix(reset.Unix(), 0)) {
			t.Errorf("retryUntil = %v, want %v", m.jgrppCache.retryUntil, reset)
		}

		// Neither a refresh nor a plain call, nor an installation of an unlisted
		// release, reaches GitHub until the limit is over.
		hits := gh.apiHits()
		clock.advance(19 * time.Minute)
		for _, force := range []bool{true, false, true} {
			if c, err := m.Catalog(t.Context(), force); err != nil || !strings.Contains(c.JGRPPFetchError, "rate limit") {
				t.Fatalf("force=%v: %+v, %v", force, c, err)
			}
		}
		if _, err := m.Install(t.Context(), "jgrpp-0.60.0"); !errors.Is(err, ErrRateLimited) {
			t.Errorf("install during rate limit = %v", err)
		}
		if gh.apiHits() != hits {
			t.Errorf("GitHub was queried %d times during the rate limit", gh.apiHits()-hits)
		}

		// Afterwards things go back to normal.
		gh.setIntercept(nil)
		clock.advance(2 * time.Minute)
		back, err := m.Catalog(t.Context(), true)
		if err != nil || back.JGRPPFetchError != "" || gh.apiHits() != hits+1 {
			t.Errorf("after the reset: %+v, %v, hits %d", back, err, gh.apiHits()-hits)
		}
		if !m.jgrppCache.retryUntil.IsZero() {
			t.Error("rate limit not forgotten")
		}
	})

	t.Run("retry after", func(t *testing.T) {
		gh := newGitHub(t)
		gh.setIntercept(limited(http.StatusTooManyRequests, map[string]string{"Retry-After": "300"}))
		m := newJGRPPManager(t, gh, nil)
		clock := newClock()
		m.now = clock.now
		c, err := m.Catalog(t.Context(), true)
		if err != nil || !strings.Contains(c.JGRPPFetchError, "rate limit") {
			t.Fatalf("catalog = %+v, %v", c, err)
		}
		if want := clock.now().Add(5 * time.Minute); !m.jgrppCache.retryUntil.Equal(want) {
			t.Errorf("retryUntil = %v, want %v", m.jgrppCache.retryUntil, want)
		}
	})

	t.Run("bounds", func(t *testing.T) {
		for name, tt := range map[string]struct {
			header map[string]string
			want   time.Duration
		}{
			"far future":        {map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "99999999999"}, jgrppMaxRetry},
			"reset in the past": {map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "1"}, jgrppRetryAfter},
			"retry after 1s":    {map[string]string{"Retry-After": "1"}, jgrppRetryAfter},
			"retry after huge":  {map[string]string{"Retry-After": "86400"}, jgrppMaxRetry},
			"no hint":           {map[string]string{"X-RateLimit-Remaining": "0"}, jgrppRetryAfter},
			"garbage hint":      {map[string]string{"Retry-After": "soon", "X-RateLimit-Reset": "later"}, jgrppRetryAfter},
		} {
			t.Run(name, func(t *testing.T) {
				gh := newGitHub(t)
				gh.setIntercept(limited(http.StatusForbidden, tt.header))
				m := newJGRPPManager(t, gh, nil)
				clock := newClock()
				m.now = clock.now
				if _, err := m.Catalog(t.Context(), true); err != nil {
					t.Fatal(err)
				}
				if want := clock.now().Add(tt.want); !m.jgrppCache.retryUntil.Equal(want) {
					t.Errorf("retryUntil = %v, want %v", m.jgrppCache.retryUntil, want)
				}
			})
		}
	})

	t.Run("token set", func(t *testing.T) {
		gh := newGitHub(t)
		gh.setIntercept(limited(http.StatusTooManyRequests, nil))
		m := newJGRPPManager(t, gh, nil, func(o *Options) { o.GitHubToken = "ghp_x" })
		c, err := m.Catalog(t.Context(), true)
		if err != nil || !strings.Contains(c.JGRPPFetchError, "rate limit") || strings.Contains(c.JGRPPFetchError, "GITHUB_TOKEN") {
			t.Errorf("catalog = %+v, %v", c, err)
		}
	})

	t.Run("forbidden with quota left is not a rate limit", func(t *testing.T) {
		gh := newGitHub(t)
		gh.setIntercept(limited(http.StatusForbidden, map[string]string{"X-RateLimit-Remaining": "4999"}))
		m := newJGRPPManager(t, gh, nil)
		c, err := m.Catalog(t.Context(), true)
		if err != nil || strings.Contains(c.JGRPPFetchError, "rate limit") || !strings.Contains(c.JGRPPFetchError, "403") {
			t.Errorf("catalog = %+v, %v", c, err)
		}
		if !m.jgrppCache.retryUntil.IsZero() {
			t.Error("a plain 403 blocks GitHub")
		}
	})

	t.Run("error matches", func(t *testing.T) {
		var err error = &rateLimitError{msg: "x"}
		if !errors.Is(fmt.Errorf("wrapped: %w", err), ErrRateLimited) {
			t.Error("rateLimitError does not match ErrRateLimited")
		}
	})
}

func TestJGRPPInstall(t *testing.T) {
	requireSymlinks(t)
	basesets := t.TempDir()
	if err := os.MkdirAll(filepath.Join(basesets, "opengfx-8.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	tag := "jgrpp-0.74.0"
	gh := newGitHub(t)
	gh.addRelease(tag, buildArchive(t, jgrppArchiveEntries(tag)), jgrppOpts{})
	gh.addRelease("jgrpp-0.73.0", buildArchive(t, jgrppArchiveEntries("jgrpp-0.73.0")), jgrppOpts{})
	newManager := func(t *testing.T) *Manager {
		return newJGRPPManager(t, gh, nil, func(o *Options) {
			o.GitHubToken = "ghp_secret"
			o.BasesetDirs = []string{basesets}
		})
	}

	check := func(t *testing.T, m *Manager, got InstalledVersion) {
		t.Helper()
		bin := filepath.Join(m.dir, tag, "openttd")
		if got.Version != tag || got.Flavor != FlavorJGRPP || got.BinaryPath != bin || got.SizeBytes == 0 {
			t.Errorf("installed = %+v", got)
		}
		if data, err := os.ReadFile(bin); err != nil || string(data) != "#!fake jgrpp "+tag {
			t.Errorf("binary = %q, %v", data, err)
		}
		// JGRPP's own basesets are kept, and OpenGFX is linked next to them.
		if data, err := os.ReadFile(filepath.Join(m.dir, tag, "baseset", "extra.grf")); err != nil || string(data) != "extra" {
			t.Errorf("bundled baseset = %q, %v", data, err)
		}
		if target, err := os.Readlink(filepath.Join(m.dir, tag, "baseset", "opengfx-8.0")); err != nil || target != filepath.Join(basesets, "opengfx-8.0") {
			t.Errorf("opengfx link = %q, %v", target, err)
		}
		if names := dirNames(t, m.dir); !slices.Equal(names, []string{tag}) {
			t.Errorf("directory holds %v", names)
		}
		if p, err := m.BinaryPath(tag); err != nil || p != bin {
			t.Errorf("BinaryPath = %q, %v", p, err)
		}
	}

	t.Run("listed release costs no API request", func(t *testing.T) {
		before := gh.apiHits()
		m := newManager(t)
		if _, err := m.Catalog(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		listed := gh.apiHits()
		if listed != before+1 {
			t.Fatalf("catalog made %d requests", listed-before)
		}
		got, err := m.Install(t.Context(), tag)
		if err != nil {
			t.Fatal(err)
		}
		check(t, m, got)
		if gh.apiHits() != listed {
			t.Errorf("install made %d API requests", gh.apiHits()-listed)
		}
		reqs := gh.seen()
		last := reqs[len(reqs)-1]
		if last.path != "/dl/"+tag+"/openttd-"+tag+"-linux-dedicated-amd64.tar.xz" {
			t.Errorf("downloaded %q", last.path)
		}
		if last.auth != "" {
			t.Errorf("download carried credentials: %q", last.auth)
		}

		// Installing again downloads nothing.
		hits := len(gh.seen())
		if _, err := m.Install(t.Context(), tag); err != nil || len(gh.seen()) != hits {
			t.Errorf("reinstall: %v, %d new requests", err, len(gh.seen())-hits)
		}
		c, err := m.Catalog(t.Context(), false)
		if err != nil || len(c.Available) == 0 || !c.Available[0].Installed {
			t.Errorf("catalog after install: %+v, %v", c, err)
		}
		if err := m.Delete(tag); err != nil {
			t.Error(err)
		}
	})

	t.Run("unlisted release is looked up once", func(t *testing.T) {
		m := newManager(t)
		tags, lists := gh.tagHits(), gh.listHits()
		got, err := m.Install(t.Context(), tag)
		if err != nil {
			t.Fatal(err)
		}
		check(t, m, got)
		if gh.tagHits() != tags+1 || gh.listHits() != lists {
			t.Errorf("tag requests %d, list requests %d", gh.tagHits()-tags, gh.listHits()-lists)
		}
		reqs := gh.seen()
		var tagReq, dlReq ghRequest
		for _, r := range reqs {
			switch {
			case r.path == ghRepoPath+"/releases/tags/"+tag:
				tagReq = r
			case strings.HasPrefix(r.path, "/dl/"+tag):
				dlReq = r
			}
		}
		if tagReq.auth != "Bearer ghp_secret" || tagReq.accept != "application/vnd.github+json" || tagReq.userAgent != "openttd-server-manager" {
			t.Errorf("tag request = %+v", tagReq)
		}
		if dlReq.auth != "" || dlReq.path == "" {
			t.Errorf("download request = %+v", dlReq)
		}
	})

	t.Run("redirect to an allowed host", func(t *testing.T) {
		gh := newGitHub(t)
		archive := buildArchive(t, jgrppArchiveEntries(tag))
		gh.addRelease(tag, archive, jgrppOpts{downloadPath: "/dl/" + tag + "/asset", downloadURL: gh.URL + "/redirect/" + tag + "/asset"})
		m := newJGRPPManager(t, gh, nil, func(o *Options) { o.GitHubToken = "ghp_secret" })
		if _, err := m.Install(t.Context(), tag); err != nil {
			t.Fatal(err)
		}
		redirected := false
		for _, r := range gh.seen() {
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

func TestJGRPPInstallFailures(t *testing.T) {
	tag := "jgrpp-0.74.0"
	archive := buildArchive(t, jgrppArchiveEntries(tag))

	t.Run("unknown tag", func(t *testing.T) {
		gh := newGitHub(t)
		m := newJGRPPManager(t, gh, nil)
		if _, err := m.Install(t.Context(), tag); !errors.Is(err, ErrNotFound) {
			t.Errorf("error = %v, want ErrNotFound", err)
		}
		if gh.tagHits() != 1 {
			t.Errorf("tag requests = %d", gh.tagHits())
		}
	})

	t.Run("unusable releases", func(t *testing.T) {
		gh := newGitHub(t)
		gh.addRelease("jgrpp-0.74.0", archive, jgrppOpts{digest: "none"})
		gh.addRelease("jgrpp-0.73.0", archive, jgrppOpts{digest: "sha256:abc"})
		gh.addRelease("jgrpp-0.72.0", archive, jgrppOpts{assetName: "openttd-jgrpp-0.72.0-linux-generic-amd64.tar.xz"})
		gh.addRelease("jgrpp-0.60.0", archive, jgrppOpts{})
		gh.addRelease("jgrpp-0.80.0", archive, jgrppOpts{draft: true})
		m := newJGRPPManager(t, gh, nil)
		for _, v := range []string{"jgrpp-0.74.0", "jgrpp-0.73.0", "jgrpp-0.72.0", "jgrpp-0.60.0", "jgrpp-0.80.0", "jgrpp-0.99.0"} {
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

	t.Run("tag mismatch", func(t *testing.T) {
		gh := newGitHub(t)
		gh.addRelease("jgrpp-0.73.0", archive, jgrppOpts{})
		gh.setIntercept(func(w http.ResponseWriter, r *http.Request) bool {
			if strings.HasSuffix(r.URL.Path, "/tags/"+tag) {
				http.Redirect(w, r, ghRepoPath+"/releases/tags/jgrpp-0.73.0", http.StatusFound)
				return true
			}
			return false
		})
		m := newJGRPPManager(t, gh, nil)
		if _, err := m.Install(t.Context(), tag); !errors.Is(err, ErrNotFound) {
			t.Errorf("error = %v, want ErrNotFound", err)
		}
	})

	t.Run("invalid version", func(t *testing.T) {
		gh := newGitHub(t)
		m := newJGRPPManager(t, gh, nil)
		for _, v := range []string{"jgrpp-", "jgrpp-../x", "jgrpp-0.74.0/../x", "JGRPP-0.74.0"} {
			if _, err := m.Install(t.Context(), v); !errors.Is(err, ErrInvalidVersion) {
				t.Errorf("Install(%q) = %v", v, err)
			}
		}
		if gh.apiHits() != 0 {
			t.Error("GitHub queried for an invalid version")
		}
	})

	t.Run("checksum", func(t *testing.T) {
		gh := newGitHub(t)
		gh.addRelease(tag, archive, jgrppOpts{digest: "sha256:" + strings.Repeat("a", 64)})
		m := newJGRPPManager(t, gh, nil)
		_, err := m.Install(t.Context(), tag)
		if !errors.Is(err, ErrChecksumMismatch) {
			t.Fatalf("error = %v, want ErrChecksumMismatch", err)
		}
		if names := dirNames(t, m.dir); len(names) != 0 {
			t.Errorf("left behind: %v", names)
		}
	})

	t.Run("corrupt archive", func(t *testing.T) {
		gh := newGitHub(t)
		gh.addRelease(tag, []byte("garbage garbage garbage"), jgrppOpts{})
		m := newJGRPPManager(t, gh, nil)
		if _, err := m.Install(t.Context(), tag); err == nil || !strings.Contains(err.Error(), "xz") {
			t.Errorf("error = %v", err)
		}
		if names := dirNames(t, m.dir); len(names) != 0 {
			t.Errorf("left behind: %v", names)
		}
	})

	t.Run("archive without a binary", func(t *testing.T) {
		top := "openttd-" + tag + "-linux-dedicated-amd64/"
		gh := newGitHub(t)
		gh.addRelease(tag, buildArchive(t, []entry{file(top+"readme", "x", 0o644)}), jgrppOpts{})
		m := newJGRPPManager(t, gh, nil)
		if _, err := m.Install(t.Context(), tag); err == nil || !strings.Contains(err.Error(), "no openttd binary") {
			t.Errorf("error = %v", err)
		}
	})

	t.Run("download is missing", func(t *testing.T) {
		gh := newGitHub(t)
		gh.addRelease(tag, archive, jgrppOpts{})
		gh.mu.Lock()
		clear(gh.archives)
		gh.mu.Unlock()
		m := newJGRPPManager(t, gh, nil)
		if _, err := m.Install(t.Context(), tag); !errors.Is(err, ErrNotFound) {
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
				gh := newGitHub(t)
				gh.addRelease(tag, archive, jgrppOpts{downloadURL: tt.url})
				m := newJGRPPManager(t, gh, nil)
				_, err := m.Install(t.Context(), tag)
				if err == nil || !strings.Contains(err.Error(), tt.message) {
					t.Errorf("error = %v, want %q", err, tt.message)
				}
				if gh.downloadHits() != 0 {
					t.Error("a download was attempted")
				}
				if names := dirNames(t, m.dir); len(names) != 0 {
					t.Errorf("left behind: %v", names)
				}
			})
		}
	})

	t.Run("plain http needs the insecure option", func(t *testing.T) {
		gh := newGitHub(t)
		gh.addRelease(tag, archive, jgrppOpts{})
		m := newJGRPPManager(t, gh, nil, func(o *Options) { o.AllowInsecureDownloadHosts = false })
		if _, err := m.Install(t.Context(), tag); err == nil || !strings.Contains(err.Error(), "scheme") {
			t.Errorf("error = %v", err)
		}
		if gh.downloadHits() != 0 {
			t.Error("a download was attempted")
		}
	})

	t.Run("redirect to a foreign host", func(t *testing.T) {
		gh := newGitHub(t)
		gh.addRelease(tag, archive, jgrppOpts{downloadURL: gh.URL + "/evil-redirect/" + tag})
		m := newJGRPPManager(t, gh, nil)
		_, err := m.Install(t.Context(), tag)
		if err == nil || !strings.Contains(err.Error(), "not allowed") {
			t.Errorf("error = %v", err)
		}
		if names := dirNames(t, m.dir); len(names) != 0 {
			t.Errorf("left behind: %v", names)
		}
	})

	t.Run("rate limited lookup", func(t *testing.T) {
		gh := newGitHub(t)
		gh.setIntercept(func(w http.ResponseWriter, _ *http.Request) bool {
			w.Header().Set("Retry-After", "600")
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return true
		})
		m := newJGRPPManager(t, gh, nil)
		clock := newClock()
		m.now = clock.now

		_, err := m.Install(t.Context(), tag)
		if !errors.Is(err, ErrRateLimited) {
			t.Fatalf("error = %v, want ErrRateLimited", err)
		}
		if m.isInstalling(tag) {
			t.Error("still installing")
		}
		// The refusal is remembered: neither another installation nor the
		// catalog asks GitHub again.
		hits := gh.apiHits()
		if _, err := m.Install(t.Context(), tag); !errors.Is(err, ErrRateLimited) {
			t.Errorf("second install = %v", err)
		}
		c, err := m.Catalog(t.Context(), true)
		if err != nil || !strings.Contains(c.JGRPPFetchError, "rate limit") {
			t.Errorf("catalog = %+v, %v", c, err)
		}
		if gh.apiHits() != hits {
			t.Errorf("GitHub queried %d more times", gh.apiHits()-hits)
		}
		clock.advance(11 * time.Minute)
		if _, err := m.Install(t.Context(), tag); !errors.Is(err, ErrRateLimited) || gh.apiHits() != hits+1 {
			t.Errorf("after the pause: %v, hits %d", err, gh.apiHits()-hits)
		}
	})
}

func TestConcurrentJGRPPInstall(t *testing.T) {
	tag := "jgrpp-0.74.0"
	gh := newGitHub(t)
	gh.addRelease(tag, buildArchive(t, jgrppArchiveEntries(tag)), jgrppOpts{})
	gate, started := make(chan struct{}), make(chan struct{}, 1)
	gh.mu.Lock()
	gh.gate, gh.started = gate, started
	gh.mu.Unlock()
	m := newJGRPPManager(t, gh, nil)

	result := make(chan error, 1)
	go func() {
		_, err := m.Install(t.Context(), tag)
		result <- err
	}()
	<-started

	if _, err := m.Install(t.Context(), tag); !errors.Is(err, ErrAlreadyInstalling) {
		t.Errorf("second install = %v", err)
	}
	if err := m.Delete(tag); !errors.Is(err, ErrAlreadyInstalling) {
		t.Errorf("delete during install = %v", err)
	}
	// The catalog is not held up by a download, and shows it.
	c, err := m.Catalog(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Available) != 1 || !c.Available[0].Installing || c.Available[0].Version != tag {
		t.Errorf("available during install = %+v", c.Available)
	}
	close(gate)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestCatalogFetchesInParallel(t *testing.T) {
	// Both servers hold their answer until each has been asked: a sequential
	// catalog would never get past the first.
	var wg sync.WaitGroup
	wg.Add(2)
	arrive := func() {
		wg.Done()
		wg.Wait()
	}
	gh := newGitHub(t)
	gh.addRelease("jgrpp-0.74.0", buildArchive(t, jgrppArchiveEntries("x")), jgrppOpts{})
	var once sync.Once
	gh.setIntercept(func(http.ResponseWriter, *http.Request) bool {
		once.Do(arrive)
		return false
	})
	var once2 sync.Once
	vanilla := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once2.Do(arrive)
		switch r.URL.Path {
		case "/latest.yaml":
			_, _ = io.WriteString(w, latestYAML)
		case "/":
			_, _ = io.WriteString(w, indexHTML)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(vanilla.Close)
	m := newJGRPPManager(t, gh, nil, func(o *Options) { o.BaseURL = vanilla.URL })

	done := make(chan Catalog, 1)
	go func() {
		c, _ := m.Catalog(t.Context(), false)
		done <- c
	}()
	select {
	case c := <-done:
		if c.FetchError != "" || c.JGRPPFetchError != "" || c.LatestStable == "" || c.LatestJGRPPStable == "" {
			t.Errorf("catalog = %+v", c)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the release servers are not queried in parallel")
	}
}
