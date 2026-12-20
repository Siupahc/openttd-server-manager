package versions

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cacheTTL = 30 * time.Minute
	// retryAfter spaces out attempts while the release server is failing, so
	// that an offline manager does not wait for a timeout on every call.
	retryAfter = time.Minute

	maxMetadataBytes int64 = 4 << 20

	userAgent = "openttd-server-manager"
)

// ReleaseInfo is a release offered by the release server.
type ReleaseInfo struct {
	Version     string `json:"version"`
	Flavor      Flavor `json:"flavor"`
	Channel     string `json:"channel"` // "stable" or "testing"
	Installed   bool   `json:"installed"`
	Installing  bool   `json:"installing"`
	SizeBytes   int64  `json:"sizeBytes,omitempty"`   // on disk, once installed
	InstalledAt string `json:"installedAt,omitempty"` // RFC 3339 UTC
}

// Catalog describes the installed and available releases.
//
// The fields without a JGRPP in their name only concern vanilla OpenTTD and
// are unaffected by the JGRPP provider: whatever happens to GitHub, they are
// filled and FetchError is set as if JGRPP did not exist.
type Catalog struct {
	LatestStable   string `json:"latestStable"`
	LatestTesting  string `json:"latestTesting"`
	DefaultVersion string `json:"defaultVersion"`
	DefaultFlavor  Flavor `json:"defaultFlavor"`
	// BundledVersion is the release bundled with the manager, which it installs
	// again on every start if it is missing; empty if there is none.
	BundledVersion    string `json:"bundledVersion"`
	SupportedPlatform bool   `json:"supportedPlatform"`
	Platform          string `json:"platform"`
	// LatestJGRPPStable is the newest stable JGRPP release. LatestJGRPPTesting
	// is the newest testing one, empty unless it is newer than the stable one.
	LatestJGRPPStable  string             `json:"latestJgrppStable"`
	LatestJGRPPTesting string             `json:"latestJgrppTesting"`
	Installed          []InstalledVersion `json:"installed"` // never nil
	// Available lists the vanilla releases, newest first, followed by the JGRPP
	// ones, newest first. It is never nil.
	Available []ReleaseInfo `json:"available"`
	CheckedAt string        `json:"checkedAt,omitempty"` // last complete vanilla check, RFC 3339 UTC
	// FetchError is why the vanilla release server could not be queried.
	FetchError string `json:"fetchError,omitempty"`
	// JGRPPCheckedAt and JGRPPFetchError are the same for GitHub.
	JGRPPCheckedAt  string `json:"jgrppCheckedAt,omitempty"`
	JGRPPFetchError string `json:"jgrppFetchError,omitempty"`
}

// releaseCache is what is known about the release server.
type releaseCache struct {
	latestStable  string
	latestTesting string
	index         []string
	checked       time.Time // last complete fetch
	attempted     time.Time // last fetch
	err           string    // failure of the last fetch
}

func (c releaseCache) fresh(now time.Time) bool {
	switch {
	case c.attempted.IsZero():
		return false
	case c.err != "":
		return now.Sub(c.attempted) < retryAfter
	}
	return now.Sub(c.attempted) < cacheTTL
}

// Catalog lists the installed releases and those of the release servers: the
// official one and GitHub, for JGRPP. Each is queried at most every 30 or 60
// minutes unless forceRefresh is set, and both in parallel. Failing to reach
// one is not an error and does not affect the other: FetchError or
// JGRPPFetchError says why, and what is installed or was fetched earlier is
// still returned.
//
// On linux/arm64 neither of them publishes builds: both flavors are listed from
// the "arm64-builds" release of a GitHub repository instead, fetched with one
// request, whose outcome is reported as both FetchError and JGRPPFetchError.
func (m *Manager) Catalog(ctx context.Context, forceRefresh bool) (Catalog, error) {
	if m.isARM64() {
		return m.arm64Catalog(ctx, forceRefresh)
	}
	var (
		wg         sync.WaitGroup
		releases   releaseCache
		jgrpp      jgrppCache
		vanillaErr error
		jgrppErr   error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		releases, vanillaErr = m.releases(ctx, forceRefresh)
	}()
	go func() {
		defer wg.Done()
		jgrpp, jgrppErr = m.jgrppReleases(ctx, forceRefresh)
	}()
	wg.Wait()
	if err := errors.Join(vanillaErr, jgrppErr); err != nil {
		return Catalog{}, fmt.Errorf("version catalog: %w", err)
	}
	// Read the disk after the fetch, which may take a while.
	installed, err := m.Installed()
	if err != nil {
		return Catalog{}, fmt.Errorf("version catalog: %w", err)
	}

	catalog := Catalog{
		LatestStable:       releases.latestStable,
		LatestTesting:      releases.latestTesting,
		DefaultVersion:     m.defaultVersion,
		DefaultFlavor:      FlavorOf(m.defaultVersion),
		BundledVersion:     m.BundledVersion(),
		SupportedPlatform:  m.supportedPlatform(),
		Platform:           m.goos + "/" + m.goarch,
		LatestJGRPPStable:  jgrpp.latestStable,
		LatestJGRPPTesting: jgrpp.latestTesting,
		Installed:          installed,
		Available:          []ReleaseInfo{},
		FetchError:         releases.err,
		JGRPPFetchError:    jgrpp.err,
	}
	if !releases.checked.IsZero() {
		catalog.CheckedAt = releases.checked.UTC().Format(time.RFC3339)
	}
	if !jgrpp.checked.IsZero() {
		catalog.JGRPPCheckedAt = jgrpp.checked.UTC().Format(time.RFC3339)
	}

	onDisk := make(map[string]InstalledVersion, len(installed))
	for _, v := range installed {
		onDisk[v.Version] = v
	}
	release := func(version, channel string) ReleaseInfo {
		local, ok := onDisk[version]
		return ReleaseInfo{
			Version:     version,
			Flavor:      FlavorOf(version),
			Channel:     channel,
			Installed:   ok,
			Installing:  m.isInstalling(version),
			SizeBytes:   local.SizeBytes,
			InstalledAt: local.InstalledAt,
		}
	}

	all := append(slices.Clone(releases.index), releases.latestStable, releases.latestTesting)
	slices.SortFunc(all, func(a, b string) int { return Compare(b, a) })
	for _, version := range slices.Compact(all) {
		// The vanilla server only knows vanilla versions; do not let a JGRPP
		// one slip into its list.
		if ValidateVersion(version) != nil || FlavorOf(version) != FlavorVanilla || CheckSupported(version) != nil {
			continue
		}
		catalog.Available = append(catalog.Available, release(version, channelOf(version)))
	}
	// jgrpp.releases is already sorted, newest first.
	for _, r := range jgrpp.releases {
		catalog.Available = append(catalog.Available, release(r.version, r.channel))
	}
	return catalog, nil
}

// releases returns the cached knowledge of the release server, refreshing it
// first if it is stale. It only fails when ctx is done.
func (m *Manager) releases(ctx context.Context, force bool) (releaseCache, error) {
	select {
	case m.fetch <- struct{}{}:
	case <-ctx.Done():
		return releaseCache{}, ctx.Err()
	}
	defer func() { <-m.fetch }()

	if !force && m.cache.fresh(m.now()) {
		return m.cache, nil
	}
	next := m.cache
	stable, testing, latestErr := m.fetchLatest(ctx)
	if latestErr == nil {
		next.latestStable, next.latestTesting = stable, testing
	}
	index, indexErr := m.fetchIndex(ctx)
	if indexErr == nil {
		next.index = index
	}
	// A caller giving up says nothing about the server: do not remember it.
	if err := ctx.Err(); err != nil {
		return releaseCache{}, err
	}
	next.attempted = m.now()
	next.err = ""
	if err := errors.Join(latestErr, indexErr); err != nil {
		next.err = strings.ReplaceAll(err.Error(), "\n", "; ")
		m.log.Warn("could not check for openttd releases", "error", err)
	} else {
		next.checked = next.attempted
	}
	m.cache = next
	return next, nil
}

// get requests a file of the release server. A missing file is ErrNotFound.
// The caller closes the body.
func (m *Manager) get(ctx context.Context, url string) (*http.Response, error) {
	return m.getVia(ctx, m.client, url)
}

// getVia is get with a given HTTP client. No credentials are ever sent.
func (m *Manager) getVia(ctx context.Context, client *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	statusErr := fmt.Errorf("GET %s: unexpected status %s", url, resp.Status)
	if resp.StatusCode == http.StatusNotFound {
		statusErr = fmt.Errorf("%w: GET %s: %s", ErrNotFound, url, resp.Status)
	}
	return nil, errors.Join(statusErr, resp.Body.Close())
}

// getMetadata returns the content of a small file of the release server.
func (m *Manager) getMetadata(ctx context.Context, url string) (body string, err error) {
	ctx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()
	resp, err := m.get(ctx, url)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, resp.Body.Close()) }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMetadataBytes+1))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", url, err)
	}
	if int64(len(data)) > maxMetadataBytes {
		return "", fmt.Errorf("read %s: larger than %d bytes", url, maxMetadataBytes)
	}
	return string(data), nil
}

func (m *Manager) fetchLatest(ctx context.Context) (stable, testing string, err error) {
	body, err := m.getMetadata(ctx, m.baseURL+"/latest.yaml")
	if err != nil {
		return "", "", fmt.Errorf("fetch latest releases: %w", err)
	}
	items, err := parseList(body, "version")
	if err != nil {
		return "", "", fmt.Errorf("parse latest releases: %w", err)
	}
	for _, item := range items {
		version := item["version"]
		if c := item["category"]; (c != "" && c != "openttd") || ValidateVersion(version) != nil {
			continue
		}
		switch item["name"] {
		case channelStable:
			stable = version
		case channelTesting:
			testing = version
		}
	}
	if stable == "" && testing == "" {
		return "", "", errors.New("parse latest releases: no release found")
	}
	return stable, testing, nil
}

var indexLink = regexp.MustCompile(`href="(?:[^"]*/)?([^"/]+)/"`)

func (m *Manager) fetchIndex(ctx context.Context) ([]string, error) {
	body, err := m.getMetadata(ctx, m.baseURL+"/")
	if err != nil {
		return nil, fmt.Errorf("fetch release index: %w", err)
	}
	var found []string
	for _, match := range indexLink.FindAllStringSubmatch(body, -1) {
		if ValidateVersion(match[1]) == nil {
			found = append(found, match[1])
		}
	}
	if len(found) == 0 {
		return nil, errors.New("parse release index: no release found")
	}
	return found, nil
}

// archive is a downloadable file of a release, as listed in its manifest.
type archive struct {
	id     string
	sha256 string // lowercase hex
}

var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// findArchive returns the entry of a manifest with the given file name.
func findArchive(manifest, id string) (archive, error) {
	items, err := parseList(manifest, "id")
	if err != nil {
		return archive{}, fmt.Errorf("parse manifest: %w", err)
	}
	for _, item := range items {
		if item["id"] != id {
			continue
		}
		sum := strings.ToLower(item["sha256sum"])
		if !sha256Pattern.MatchString(sum) {
			return archive{}, fmt.Errorf("parse manifest: %s has no valid sha256sum", id)
		}
		if size := item["size"]; size != "" {
			if _, err := strconv.ParseUint(size, 10, 63); err != nil {
				return archive{}, fmt.Errorf("parse manifest: size of %s: %w", id, err)
			}
		}
		return archive{id: id, sha256: sum}, nil
	}
	return archive{}, fmt.Errorf("%w: %s is not part of the release", ErrNotFound, id)
}

// parseList reads the lists of flat mappings found in the YAML files of the
// release server. An item starts at a "- <first>:" line and takes the
// indented "key: value" lines that follow it. This is not a YAML parser.
func parseList(document, first string) ([]map[string]string, error) {
	var items []map[string]string
	var current map[string]string
	indent := 0 // column of the keys of the current item

	scanner := bufio.NewScanner(strings.NewReader(document))
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), " \t\r")
		text := strings.TrimLeft(line, " ")
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		column := len(line) - len(text)
		rest, starts := strings.CutPrefix(text, "- ")
		if starts {
			key, value, ok := keyValue(rest)
			if !ok || key != first {
				current = nil
				continue
			}
			current = map[string]string{key: value}
			items = append(items, current)
			indent = column + len(text) - len(strings.TrimLeft(rest, " "))
			continue
		}
		if current == nil || column != indent {
			if column < indent {
				current = nil
			}
			continue
		}
		if key, value, ok := keyValue(text); ok {
			current[key] = value
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}
	return items, nil
}

func keyValue(s string) (key, value string, ok bool) {
	key, value, ok = strings.Cut(s, ":")
	value = strings.TrimSpace(value)
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		value = value[1 : len(value)-1]
	}
	return strings.TrimSpace(key), value, ok
}
