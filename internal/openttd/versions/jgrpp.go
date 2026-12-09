package versions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// JGRPP releases come from the GitHub Releases API, which is rate limited to 60
// requests per hour for anonymous callers (a "304 Not Modified" counts too).
// The list of releases is therefore fetched at most once an hour, installing a
// release found in it costs no request at all, and a refusal by GitHub is
// remembered until it expires, even if the user asks for a refresh.
const (
	jgrppCacheTTL = 60 * time.Minute
	// jgrppRetryAfter spaces out attempts after a failure, and is the shortest
	// pause after a rate limit.
	jgrppRetryAfter = 2 * time.Minute
	// jgrppMaxRetry caps how long a rate limit is believed.
	jgrppMaxRetry = 60 * time.Minute

	jgrppPerPage = 30
	// jgrppAssetSuffix ends the name of the archive to install: the dedicated
	// server build, which has no graphical dependencies. The generic archive is
	// never used.
	jgrppAssetSuffix = "-linux-dedicated-amd64.tar.xz"

	maxRedirects = 10

	digestPrefix = "sha256:"
)

// jgrppAsset is the archive of a JGRPP release.
type jgrppAsset struct {
	name        string
	downloadURL string
	sha256      string // lowercase hex, from the digest GitHub computed
}

// jgrppReleaseEntry is a JGRPP release that can be installed.
type jgrppReleaseEntry struct {
	version string // the tag, such as "jgrpp-0.74.0"
	channel string // "stable" or "testing"
}

// jgrppCache is what is known about the JGRPP releases on GitHub. Its maps and
// slices are replaced, never modified, so copies can be read without a lock.
type jgrppCache struct {
	etag       string
	retryUntil time.Time // GitHub is not queried before this
	assets     map[string]jgrppAsset
	releases   []jgrppReleaseEntry // newest first

	latestStable  string
	latestTesting string // empty unless newer than latestStable
	checked       time.Time
	attempted     time.Time
	err           string
}

func (c jgrppCache) fresh(now time.Time) bool {
	switch {
	case c.attempted.IsZero():
		return false
	case c.err != "":
		return now.Sub(c.attempted) < jgrppRetryAfter
	}
	return now.Sub(c.attempted) < jgrppCacheTTL
}

// rateLimitError is a refusal by GitHub that matches ErrRateLimited.
type rateLimitError struct {
	msg   string
	until time.Time // when to try again
}

func (e *rateLimitError) Error() string { return e.msg }
func (e *rateLimitError) Unwrap() error { return ErrRateLimited }

// jgrppReleases returns the cached knowledge of the JGRPP releases, refreshing
// it first if it is stale. It only fails when ctx is done.
//
// While GitHub is rate limiting the manager nothing is requested, forceRefresh
// or not: the cache, with the error, is returned, so that clicking "refresh"
// cannot use up the quota any further.
func (m *Manager) jgrppReleases(ctx context.Context, force bool) (jgrppCache, error) {
	select {
	case m.jgrppFetch <- struct{}{}:
	case <-ctx.Done():
		return jgrppCache{}, ctx.Err()
	}
	defer func() { <-m.jgrppFetch }()

	now := m.now()
	if now.Before(m.jgrppCache.retryUntil) || (!force && m.jgrppCache.fresh(now)) {
		return m.jgrppCache, nil
	}
	next := m.jgrppCache
	fetched, err := m.fetchJGRPPReleases(ctx, next.etag)
	// A caller giving up says nothing about GitHub: do not remember it.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return jgrppCache{}, ctxErr
	}
	next.attempted = m.now()
	switch {
	case err != nil:
		next.err = strings.ReplaceAll(err.Error(), "\n", "; ")
		var limited *rateLimitError
		if errors.As(err, &limited) {
			next.retryUntil = limited.until
		}
		m.log.Warn("could not check for jgrpp releases", "error", err)
	case fetched.notModified:
		next.err, next.retryUntil = "", time.Time{}
		next.checked = next.attempted
	default:
		next.err, next.retryUntil = "", time.Time{}
		next.checked = next.attempted
		next.etag = fetched.etag
		next.assets, next.releases = fetched.assets, fetched.releases
		next.latestStable, next.latestTesting = fetched.latestStable, fetched.latestTesting
	}
	m.jgrppCache = next
	return next, nil
}

// jgrppFetched is the outcome of a successful request for the releases.
type jgrppFetched struct {
	notModified                 bool
	etag                        string
	assets                      map[string]jgrppAsset
	releases                    []jgrppReleaseEntry
	latestStable, latestTesting string
}

// githubRelease and githubAsset are the parts of the GitHub API that are used.
type githubRelease struct {
	TagName    string        `json:"tag_name"`
	Draft      bool          `json:"draft"`
	Prerelease bool          `json:"prerelease"`
	Assets     []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Digest             string `json:"digest"` // "sha256:<hex>", null on old assets
}

// githubGet requests a URL of the GitHub API and returns the response whatever
// its status. The caller closes the body.
func (m *Manager) githubGet(ctx context.Context, endpoint, etag string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", userAgent)
	if m.githubToken != "" {
		req.Header.Set("Authorization", "Bearer "+m.githubToken)
	}
	if etag != "" {
		// A "304 Not Modified" still counts against the rate limit, but saves
		// downloading the 500 KB list again.
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	return resp, nil
}

// githubStatusError turns an unexpected status of the GitHub API into an error
// matching ErrNotFound or ErrRateLimited where it applies. The caller still
// closes the body.
func (m *Manager) githubStatusError(endpoint string, resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusNotFound:
		return fmt.Errorf("%w: GET %s: %s", ErrNotFound, endpoint, resp.Status)
	case http.StatusForbidden, http.StatusTooManyRequests:
		if limited := m.rateLimit(resp); limited != nil {
			return limited
		}
	}
	return fmt.Errorf("GET %s: unexpected status %s", endpoint, resp.Status)
}

// rateLimit returns the error for a 403 or 429 response of the GitHub API, or
// nil for a 403 that GitHub did not give as a rate limit.
func (m *Manager) rateLimit(resp *http.Response) *rateLimitError {
	remaining, retryAfter := resp.Header.Get("X-RateLimit-Remaining"), resp.Header.Get("Retry-After")
	if resp.StatusCode == http.StatusForbidden && remaining != "" && remaining != "0" && retryAfter == "" {
		return nil // a permission problem, with quota left
	}

	now := m.now()
	until := now.Add(jgrppRetryAfter)
	if secs, err := strconv.ParseInt(retryAfter, 10, 64); err == nil && secs > 0 {
		until = now.Add(time.Duration(secs) * time.Second)
	} else if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && reset > 0 {
		until = time.Unix(reset, 0)
	}
	if earliest := now.Add(jgrppRetryAfter); until.Before(earliest) {
		until = earliest
	}
	if latest := now.Add(jgrppMaxRetry); until.After(latest) {
		until = latest
	}

	return m.newRateLimitError(until)
}

func (m *Manager) newRateLimitError(until time.Time) *rateLimitError {
	msg := "GitHub API rate limit exceeded; try again later"
	if m.githubToken == "" {
		msg += " or set GITHUB_TOKEN"
	}
	return &rateLimitError{msg: msg, until: until}
}

// fetchJGRPPReleases lists the recent releases of the JGRPP repository.
func (m *Manager) fetchJGRPPReleases(ctx context.Context, etag string) (jgrppFetched, error) {
	ctx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()

	endpoint := m.jgrppBaseURL + "/releases?per_page=" + strconv.Itoa(jgrppPerPage)
	resp, err := m.githubGet(ctx, endpoint, etag)
	if err != nil {
		return jgrppFetched{}, fmt.Errorf("fetch jgrpp releases: %w", err)
	}
	body := resp.Body
	defer func() {
		if closeErr := body.Close(); closeErr != nil {
			m.log.Debug("close jgrpp releases response", "error", closeErr)
		}
	}()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotModified:
		return jgrppFetched{notModified: true}, nil
	default:
		return jgrppFetched{}, fmt.Errorf("fetch jgrpp releases: %w", m.githubStatusError(endpoint, resp))
	}

	var releases []githubRelease
	if err := json.NewDecoder(io.LimitReader(body, maxMetadataBytes)).Decode(&releases); err != nil {
		return jgrppFetched{}, fmt.Errorf("parse jgrpp releases: %w", err)
	}

	assets := map[string]jgrppAsset{}
	candidates := 0
	var list []jgrppReleaseEntry
	for _, rel := range releases {
		if rel.Draft {
			continue
		}
		candidates++
		asset, err := jgrppArchive(rel)
		if err != nil {
			m.log.Debug("skipping jgrpp release", "tag", rel.TagName, "reason", err)
			continue
		}
		if _, dup := assets[rel.TagName]; dup {
			continue
		}
		channel := channelStable
		if rel.Prerelease || channelOf(rel.TagName) == channelTesting {
			channel = channelTesting
		}
		assets[rel.TagName] = asset
		list = append(list, jgrppReleaseEntry{version: rel.TagName, channel: channel})
	}
	if candidates > 0 && len(list) == 0 {
		return jgrppFetched{}, errors.New("parse jgrpp releases: no installable release found")
	}
	slices.SortFunc(list, func(a, b jgrppReleaseEntry) int { return compareVersions(b.version, a.version) })

	fetched := jgrppFetched{etag: resp.Header.Get("ETag"), assets: assets, releases: list}
	var newestTesting string
	for _, r := range list {
		switch {
		case r.channel == channelStable && fetched.latestStable == "":
			fetched.latestStable = r.version
		case r.channel == channelTesting && newestTesting == "":
			newestTesting = r.version
		}
	}
	// As for vanilla, a testing release only matters while it is ahead of the
	// stable one.
	if newestTesting != "" && (fetched.latestStable == "" || compareVersions(newestTesting, fetched.latestStable) > 0) {
		fetched.latestTesting = newestTesting
	}
	return fetched, nil
}

// jgrppArchive picks the archive to install from a GitHub release. The error
// says why the release cannot be offered.
func jgrppArchive(rel githubRelease) (jgrppAsset, error) {
	tag := rel.TagName
	if err := ValidateVersion(tag); err != nil {
		return jgrppAsset{}, err
	}
	if FlavorOf(tag) != FlavorJGRPP {
		return jgrppAsset{}, fmt.Errorf("%q is not a jgrpp release", tag)
	}
	if !supportedRelease(tag) {
		return jgrppAsset{}, fmt.Errorf("%s is older than %s", tag, minJGRPP)
	}
	name := "openttd-" + tag + jgrppAssetSuffix
	for _, a := range rel.Assets {
		if a.Name != name {
			continue
		}
		sum, ok := strings.CutPrefix(a.Digest, digestPrefix)
		if !ok || !sha256Pattern.MatchString(sum) {
			return jgrppAsset{}, fmt.Errorf("%s has no valid sha256 digest", name)
		}
		if a.BrowserDownloadURL == "" {
			return jgrppAsset{}, fmt.Errorf("%s has no download URL", name)
		}
		return jgrppAsset{name: name, downloadURL: a.BrowserDownloadURL, sha256: sum}, nil
	}
	return jgrppAsset{}, fmt.Errorf("%s is not part of the release", name)
}

// jgrppSource finds where to download a JGRPP release from. Releases already
// listed in the catalog are found without any request to GitHub.
func (m *Manager) jgrppSource(ctx context.Context, version string) (source, error) {
	asset, found, blockedUntil, err := m.cachedJGRPPAsset(ctx, version)
	if err != nil {
		return source{}, err
	}
	if !found {
		if blockedUntil.After(m.now()) {
			return source{}, m.newRateLimitError(blockedUntil)
		}
		asset, err = m.fetchJGRPPAsset(ctx, version)
		if err != nil {
			var limited *rateLimitError
			if errors.As(err, &limited) {
				m.rememberRateLimit(ctx, limited)
			}
			return source{}, err
		}
	}

	u, err := url.Parse(asset.downloadURL)
	if err != nil {
		return source{}, fmt.Errorf("invalid download URL of %s: %w", asset.name, err)
	}
	if err := m.checkDownloadURL(u); err != nil {
		return source{}, fmt.Errorf("download of %s: %w", asset.name, err)
	}
	return source{url: asset.downloadURL, sha256: asset.sha256, client: m.downloadClient()}, nil
}

// cachedJGRPPAsset looks a release up in the catalog cache.
func (m *Manager) cachedJGRPPAsset(ctx context.Context, version string) (asset jgrppAsset, found bool, retryUntil time.Time, err error) {
	select {
	case m.jgrppFetch <- struct{}{}:
	case <-ctx.Done():
		return jgrppAsset{}, false, time.Time{}, ctx.Err()
	}
	defer func() { <-m.jgrppFetch }()
	asset, found = m.jgrppCache.assets[version]
	return asset, found, m.jgrppCache.retryUntil, nil
}

// rememberRateLimit makes the catalog, and further installations, leave GitHub
// alone until it stops refusing the manager.
func (m *Manager) rememberRateLimit(ctx context.Context, limited *rateLimitError) {
	select {
	case m.jgrppFetch <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-m.jgrppFetch }()
	if limited.until.After(m.jgrppCache.retryUntil) {
		m.jgrppCache.retryUntil = limited.until
		m.jgrppCache.err = limited.msg
	}
}

// fetchJGRPPAsset looks a single release up on GitHub.
func (m *Manager) fetchJGRPPAsset(ctx context.Context, version string) (jgrppAsset, error) {
	ctx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()

	endpoint := m.jgrppBaseURL + "/releases/tags/" + url.PathEscape(version)
	resp, err := m.githubGet(ctx, endpoint, "")
	if err != nil {
		return jgrppAsset{}, fmt.Errorf("fetch jgrpp release: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			m.log.Debug("close jgrpp release response", "error", closeErr)
		}
	}()
	if resp.StatusCode != http.StatusOK {
		return jgrppAsset{}, fmt.Errorf("fetch jgrpp release: %w", m.githubStatusError(endpoint, resp))
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxMetadataBytes)).Decode(&rel); err != nil {
		return jgrppAsset{}, fmt.Errorf("parse jgrpp release: %w", err)
	}
	if rel.Draft || rel.TagName != version {
		return jgrppAsset{}, fmt.Errorf("%w: %s", ErrNotFound, version)
	}
	asset, err := jgrppArchive(rel)
	if err != nil {
		return jgrppAsset{}, fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return asset, nil
}

// checkDownloadURL accepts https URLs of GitHub and its asset storage, and of
// the custom API host if there is one. Plain http is only allowed for tests.
func (m *Manager) checkDownloadURL(u *url.URL) error {
	switch {
	case u.User != nil:
		return fmt.Errorf("download URL must not contain credentials")
	case !m.downloadHosts[strings.ToLower(u.Host)]:
		return fmt.Errorf("download host %q is not allowed", u.Host)
	case u.Scheme == "https", u.Scheme == "http" && m.insecureDownloads:
		return nil
	}
	return fmt.Errorf("download URL scheme %q is not allowed", u.Scheme)
}

// downloadClient is the HTTP client for downloading JGRPP archives. GitHub
// redirects them to its asset storage; redirects are only followed to hosts
// that checkDownloadURL accepts.
func (m *Manager) downloadClient() *http.Client {
	client := *m.client
	inner := m.client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		if err := m.checkDownloadURL(req.URL); err != nil {
			return fmt.Errorf("redirect to %s: %w", req.URL.Redacted(), err)
		}
		if inner != nil {
			return inner(req, via)
		}
		return nil
	}
	return &client
}
