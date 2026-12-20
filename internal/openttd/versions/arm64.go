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
	"strings"
	"time"
)

// Neither OpenTTD nor JGRPP publishes linux/arm64 builds, so on that platform
// both flavors come from one place: the "arm64-builds" release of a GitHub
// repository, which holds a dedicated server archive per version, such as
// openttd-15.3-linux-dedicated-arm64.tar.xz and
// openttd-jgrpp-0.74.0-linux-dedicated-arm64.tar.xz.
//
// That release is fetched with a single request, at most once an hour,
// whatever the flavor. Installing a version found in it costs no request at
// all, and, as for JGRPP, a refusal by GitHub is remembered until it expires,
// even if the user asks for a refresh.
//
// The pauses below equal the JGRPP ones, which the shared rate limit handling
// (rateLimit) applies.
const (
	arm64CacheTTL   = 60 * time.Minute
	arm64RetryAfter = 2 * time.Minute
	arm64MaxRetry   = 60 * time.Minute

	arm64AssetPrefix = "openttd-"

	// arm64MissingMessage is what the catalog says while the release does not
	// exist yet.
	arm64MissingMessage = "no " + arm64ReleaseTag + " release published yet"
)

// errNoBuild is why a release whose archives are all unusable is not listed.
var errNoBuild = errors.New("no installable build found")

// arm64Cache is what is known about the arm64-builds release. Its maps and
// slices are replaced, never modified, so copies can be read without a lock.
type arm64Cache struct {
	etag       string
	retryUntil time.Time // GitHub is not queried before this
	assets     map[string]jgrppAsset
	vanilla    []jgrppReleaseEntry // newest first
	jgrpp      []jgrppReleaseEntry // newest first

	latestStable       string
	latestTesting      string // empty unless newer than latestStable
	latestJGRPPStable  string
	latestJGRPPTesting string // empty unless newer than latestJGRPPStable
	checked            time.Time
	attempted          time.Time
	err                string
}

func (c arm64Cache) fresh(now time.Time) bool {
	switch {
	case c.attempted.IsZero():
		return false
	case c.err != "":
		return now.Sub(c.attempted) < arm64RetryAfter
	}
	return now.Sub(c.attempted) < arm64CacheTTL
}

// arm64Fetched is the outcome of a successful request for the release.
type arm64Fetched struct {
	notModified bool
	// missing means that the release does not exist (yet).
	missing bool
	etag    string
	assets  map[string]jgrppAsset
	vanilla []jgrppReleaseEntry
	jgrpp   []jgrppReleaseEntry

	latestStable, latestTesting           string
	latestJGRPPStable, latestJGRPPTesting string
}

// arm64Releases returns the cached knowledge of the arm64-builds release,
// refreshing it first if it is stale. It only fails when ctx is done.
//
// While GitHub is rate limiting the manager nothing is requested, forceRefresh
// or not: the cache, with the error, is returned.
func (m *Manager) arm64Releases(ctx context.Context, force bool) (arm64Cache, error) {
	select {
	case m.arm64Fetch <- struct{}{}:
	case <-ctx.Done():
		return arm64Cache{}, ctx.Err()
	}
	defer func() { <-m.arm64Fetch }()

	now := m.now()
	if now.Before(m.arm64Cache.retryUntil) || (!force && m.arm64Cache.fresh(now)) {
		return m.arm64Cache, nil
	}
	next := m.arm64Cache
	fetched, err := m.fetchARM64Release(ctx, next.etag)
	// A caller giving up says nothing about GitHub: do not remember it.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return arm64Cache{}, ctxErr
	}
	next.attempted = m.now()
	switch {
	case err != nil:
		next.err = strings.ReplaceAll(err.Error(), "\n", "; ")
		var limited *rateLimitError
		if errors.As(err, &limited) {
			next.retryUntil = limited.until
		}
		m.log.Warn("could not check for arm64 releases", "error", err)
	case fetched.notModified:
		next.err, next.retryUntil = "", time.Time{}
		next.checked = next.attempted
	case fetched.missing:
		// Nothing can be downloaded: forget what an earlier release offered.
		next = arm64Cache{checked: next.checked, attempted: next.attempted, err: arm64MissingMessage}
		m.log.Info("the arm64 builds release does not exist yet", "tag", arm64ReleaseTag)
	default:
		next.err, next.retryUntil = "", time.Time{}
		next.checked = next.attempted
		next.etag = fetched.etag
		next.assets, next.vanilla, next.jgrpp = fetched.assets, fetched.vanilla, fetched.jgrpp
		next.latestStable, next.latestTesting = fetched.latestStable, fetched.latestTesting
		next.latestJGRPPStable, next.latestJGRPPTesting = fetched.latestJGRPPStable, fetched.latestJGRPPTesting
	}
	m.arm64Cache = next
	return next, nil
}

// arm64Catalog is Catalog on linux/arm64: both flavors are listed from the
// arm64-builds release, whose status is reported for each of them.
func (m *Manager) arm64Catalog(ctx context.Context, force bool) (Catalog, error) {
	arm64, err := m.arm64Releases(ctx, force)
	if err != nil {
		return Catalog{}, fmt.Errorf("version catalog: %w", err)
	}
	// Read the disk after the fetch, which may take a while.
	installed, err := m.Installed()
	if err != nil {
		return Catalog{}, fmt.Errorf("version catalog: %w", err)
	}

	catalog := Catalog{
		LatestStable:       arm64.latestStable,
		LatestTesting:      arm64.latestTesting,
		DefaultVersion:     m.defaultVersion,
		DefaultFlavor:      FlavorOf(m.defaultVersion),
		BundledVersion:     m.BundledVersion(),
		SupportedPlatform:  m.supportedPlatform(),
		Platform:           m.goos + "/" + m.goarch,
		LatestJGRPPStable:  arm64.latestJGRPPStable,
		LatestJGRPPTesting: arm64.latestJGRPPTesting,
		Installed:          installed,
		Available:          make([]ReleaseInfo, 0, len(arm64.vanilla)+len(arm64.jgrpp)),
		FetchError:         arm64.err,
		JGRPPFetchError:    arm64.err,
	}
	if !arm64.checked.IsZero() {
		checkedAt := arm64.checked.UTC().Format(time.RFC3339)
		catalog.CheckedAt, catalog.JGRPPCheckedAt = checkedAt, checkedAt
	}

	onDisk := make(map[string]InstalledVersion, len(installed))
	for _, v := range installed {
		onDisk[v.Version] = v
	}
	// Both lists are already sorted, newest first.
	for _, list := range [][]jgrppReleaseEntry{arm64.vanilla, arm64.jgrpp} {
		for _, r := range list {
			local, ok := onDisk[r.version]
			catalog.Available = append(catalog.Available, ReleaseInfo{
				Version:     r.version,
				Flavor:      FlavorOf(r.version),
				Channel:     r.channel,
				Installed:   ok,
				Installing:  m.isInstalling(r.version),
				SizeBytes:   local.SizeBytes,
				InstalledAt: local.InstalledAt,
			})
		}
	}
	return catalog, nil
}

// fetchARM64Release requests the arm64-builds release and lists what it
// offers. A release that does not exist is not an error, but reported as
// missing.
func (m *Manager) fetchARM64Release(ctx context.Context, etag string) (arm64Fetched, error) {
	ctx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()

	endpoint := m.arm64BaseURL + "/releases/tags/" + arm64ReleaseTag
	resp, err := m.githubGet(ctx, endpoint, etag)
	if err != nil {
		return arm64Fetched{}, fmt.Errorf("fetch arm64 release: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			m.log.Debug("close arm64 release response", "error", closeErr)
		}
	}()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotModified:
		return arm64Fetched{notModified: true}, nil
	case http.StatusNotFound:
		return arm64Fetched{missing: true}, nil
	default:
		return arm64Fetched{}, fmt.Errorf("fetch arm64 release: %w", m.githubStatusError(endpoint, resp))
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxMetadataBytes)).Decode(&rel); err != nil {
		return arm64Fetched{}, fmt.Errorf("parse arm64 release: %w", err)
	}
	if rel.Draft || rel.TagName != arm64ReleaseTag {
		return arm64Fetched{missing: true}, nil
	}
	fetched, err := m.parseARM64Release(rel)
	if err != nil {
		return arm64Fetched{}, err
	}
	fetched.etag = resp.Header.Get("ETag")
	return fetched, nil
}

// parseARM64Release lists the installable builds among the assets of the
// release: the dedicated arm64 archives of supported versions that have a
// SHA-256 digest and a download URL. Anything else is skipped.
func (m *Manager) parseARM64Release(rel githubRelease) (arm64Fetched, error) {
	fetched := arm64Fetched{assets: map[string]jgrppAsset{}}
	candidates := 0
	for _, a := range rel.Assets {
		if !strings.HasPrefix(a.Name, arm64AssetPrefix) || !strings.HasSuffix(a.Name, arm64AssetSuffix) {
			continue
		}
		candidates++
		version, asset, err := arm64Archive(a)
		if err != nil {
			m.log.Debug("skipping arm64 asset", "asset", a.Name, "reason", err)
			continue
		}
		if _, dup := fetched.assets[version]; dup {
			continue
		}
		fetched.assets[version] = asset
		entry := jgrppReleaseEntry{version: version, channel: channelOf(version)}
		if FlavorOf(version) == FlavorJGRPP {
			fetched.jgrpp = append(fetched.jgrpp, entry)
		} else {
			fetched.vanilla = append(fetched.vanilla, entry)
		}
	}
	if candidates > 0 && len(fetched.assets) == 0 {
		return arm64Fetched{}, fmt.Errorf("parse arm64 release: %w", errNoBuild)
	}

	newestFirst := func(a, b jgrppReleaseEntry) int { return Compare(b.version, a.version) }
	slices.SortFunc(fetched.vanilla, newestFirst)
	slices.SortFunc(fetched.jgrpp, newestFirst)
	fetched.latestStable, fetched.latestTesting = latestOf(fetched.vanilla)
	fetched.latestJGRPPStable, fetched.latestJGRPPTesting = latestOf(fetched.jgrpp)
	return fetched, nil
}

// latestOf returns the newest stable release of a list sorted newest first,
// and the newest testing one, which is empty unless it is newer than the stable
// one.
func latestOf(list []jgrppReleaseEntry) (stable, testing string) {
	var newestTesting string
	for _, r := range list {
		switch {
		case r.channel == channelStable && stable == "":
			stable = r.version
		case r.channel == channelTesting && newestTesting == "":
			newestTesting = r.version
		}
	}
	if newestTesting != "" && (stable == "" || Compare(newestTesting, stable) > 0) {
		testing = newestTesting
	}
	return stable, testing
}

// arm64Archive checks an asset named like an arm64 archive and returns the
// version it holds. The error says why it cannot be offered.
func arm64Archive(a githubAsset) (string, jgrppAsset, error) {
	version := strings.TrimSuffix(strings.TrimPrefix(a.Name, arm64AssetPrefix), arm64AssetSuffix)
	if err := ValidateVersion(version); err != nil {
		return "", jgrppAsset{}, err
	}
	if err := CheckSupported(version); err != nil {
		return "", jgrppAsset{}, err
	}
	sum, ok := strings.CutPrefix(a.Digest, digestPrefix)
	if !ok || !sha256Pattern.MatchString(sum) {
		return "", jgrppAsset{}, fmt.Errorf("%s has no valid sha256 digest", a.Name)
	}
	if a.BrowserDownloadURL == "" {
		return "", jgrppAsset{}, fmt.Errorf("%s has no download URL", a.Name)
	}
	return version, jgrppAsset{name: a.Name, downloadURL: a.BrowserDownloadURL, sha256: sum}, nil
}

// arm64Source finds where to download a version from. Versions already listed
// in the catalog are found without any request to GitHub.
func (m *Manager) arm64Source(ctx context.Context, version string) (source, error) {
	asset, found, blockedUntil, err := m.cachedARM64Asset(ctx, version)
	if err != nil {
		return source{}, err
	}
	if !found {
		if blockedUntil.After(m.now()) {
			return source{}, m.newRateLimitError(blockedUntil)
		}
		asset, err = m.fetchARM64Asset(ctx, version)
		if err != nil {
			var limited *rateLimitError
			if errors.As(err, &limited) {
				m.rememberARM64RateLimit(ctx, limited)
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

// cachedARM64Asset looks a version up in the catalog cache.
func (m *Manager) cachedARM64Asset(ctx context.Context, version string) (asset jgrppAsset, found bool, retryUntil time.Time, err error) {
	select {
	case m.arm64Fetch <- struct{}{}:
	case <-ctx.Done():
		return jgrppAsset{}, false, time.Time{}, ctx.Err()
	}
	defer func() { <-m.arm64Fetch }()
	asset, found = m.arm64Cache.assets[version]
	return asset, found, m.arm64Cache.retryUntil, nil
}

// rememberARM64RateLimit makes the catalog, and further installations, leave
// GitHub alone until it stops refusing the manager.
func (m *Manager) rememberARM64RateLimit(ctx context.Context, limited *rateLimitError) {
	select {
	case m.arm64Fetch <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-m.arm64Fetch }()
	if limited.until.After(m.arm64Cache.retryUntil) {
		m.arm64Cache.retryUntil = limited.until
		m.arm64Cache.err = limited.msg
	}
}

// fetchARM64Asset looks a version up in the arm64-builds release on GitHub.
func (m *Manager) fetchARM64Asset(ctx context.Context, version string) (jgrppAsset, error) {
	fetched, err := m.fetchARM64Release(ctx, "")
	if errors.Is(err, errNoBuild) {
		return jgrppAsset{}, fmt.Errorf("%w: %s has no arm64 build: %w", ErrNotFound, version, err)
	}
	if err != nil {
		return jgrppAsset{}, err
	}
	if fetched.missing {
		return jgrppAsset{}, fmt.Errorf("%w: %s: %s", ErrNotFound, version, arm64MissingMessage)
	}
	asset, ok := fetched.assets[version]
	if !ok {
		return jgrppAsset{}, fmt.Errorf("%w: %s has no arm64 build", ErrNotFound, version)
	}
	return asset, nil
}
