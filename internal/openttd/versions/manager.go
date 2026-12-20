// Package versions downloads, verifies and removes official OpenTTD releases
// and JGR's Patch Pack (JGRPP) releases, so that servers can run a version
// other than the system one.
//
// Each release lives in <Dir>/<version>/ with its binary at
// <Dir>/<version>/openttd. Vanilla versions look like "15.3", JGRPP ones like
// "jgrpp-0.74.0". All changes to Dir go through an os.Root.
package versions

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Errors returned by this package, to be matched with errors.Is.
var (
	ErrNotFound            = errors.New("openttd version not found")
	ErrInvalidVersion      = errors.New("invalid openttd version")
	ErrUnsupportedPlatform = errors.New("openttd downloads are not supported on this platform")
	ErrAlreadyInstalling   = errors.New("openttd version is already being installed")
	ErrChecksumMismatch    = errors.New("openttd download checksum mismatch")
	ErrRateLimited         = errors.New("release server rate limit exceeded")
)

const (
	// DefaultBaseURL is where official releases are published.
	DefaultBaseURL = "https://cdn.openttd.org/openttd-releases"
	// DefaultJGRPPBaseURL is the GitHub API of the JGRPP repository.
	DefaultJGRPPBaseURL = "https://api.github.com/repos/JGRennison/OpenTTD-patches"
	// DefaultARM64BaseURL is the GitHub API of the repository whose
	// "arm64-builds" release holds the linux/arm64 builds of OpenTTD and JGRPP,
	// which neither project publishes.
	DefaultARM64BaseURL = "https://api.github.com/repos/siupahc/openttd-server-manager"

	// arm64ReleaseTag is the tag of the release holding the arm64 archives.
	arm64ReleaseTag = "arm64-builds"
	// arm64AssetSuffix ends the name of an arm64 archive, which starts with
	// "openttd-" and the version, "jgrpp-" prefix included.
	arm64AssetSuffix = "-linux-dedicated-arm64.tar.xz"
)

// defaultDownloadHosts are the hosts JGRPP archives may be downloaded from:
// GitHub, and the storage it redirects release assets to.
var defaultDownloadHosts = []string{
	"github.com",
	"objects.githubusercontent.com",
	"release-assets.githubusercontent.com",
}

const (
	defaultBasesetDir = "/usr/share/games/openttd/baseset"

	binaryName = "openttd"
	basesetDir = "baseset"

	// Work directories inside Dir. The leading dot keeps them apart from
	// versions, which start with a digit or "jgrpp-".
	tmpPrefix   = ".tmp-"
	trashPrefix = ".del-"

	dirPerm  = 0o755
	filePerm = 0o644
	execPerm = 0o755

	metadataTimeout = 15 * time.Second
	downloadTimeout = 5 * time.Minute

	maxDownloadBytes int64 = 150 << 20
	maxExtractBytes  int64 = 400 << 20
	maxEntries             = 20000
)

// InstalledVersion is a release present on disk.
type InstalledVersion struct {
	Version     string `json:"version"`
	Flavor      Flavor `json:"flavor"`
	BinaryPath  string `json:"-"` // absolute host path, not for API clients
	SizeBytes   int64  `json:"sizeBytes"`
	InstalledAt string `json:"installedAt"` // RFC 3339 UTC
}

// Options configures a Manager. Only Dir is required.
type Options struct {
	// Dir holds the installed releases, normally <DATA_DIR>/shared/openttd.
	Dir string
	// BasesetDirs are searched for basesets (such as OpenGFX) to link into
	// each installed release. Defaults to the system baseset directory.
	BasesetDirs []string
	// DefaultVersion is the version of the system binary, if known.
	DefaultVersion string
	// BundledDir, if set, holds the release DefaultVersion names, as bundled
	// with the manager (its binary at <BundledDir>/openttd). SeedBundled copies
	// it into Dir, and Install copies it instead of downloading it.
	BundledDir string
	// BaseURL of the release server. Defaults to DefaultBaseURL.
	BaseURL string
	// JGRPPBaseURL is the GitHub API URL of the JGRPP repository, without a
	// trailing "/releases". Defaults to DefaultJGRPPBaseURL.
	JGRPPBaseURL string
	// ARM64BaseURL is the GitHub API URL of the repository holding the
	// "arm64-builds" release, without a trailing "/releases". Only used on
	// linux/arm64. Defaults to DefaultARM64BaseURL.
	ARM64BaseURL string
	// GitHubToken, if set, is sent as a Bearer token to the GitHub API (never
	// to the download hosts), which raises the rate limit of 60 requests per
	// hour for anonymous callers.
	GitHubToken string
	// AllowInsecureDownloadHosts lets JGRPP archives be downloaded over plain
	// http. It is meant for tests with a local server. JGRPP and arm64 archives
	// may otherwise only come from https URLs of GitHub and its asset storage,
	// plus the host of a custom JGRPPBaseURL or ARM64BaseURL.
	AllowInsecureDownloadHosts bool
	// HTTPClient used for all requests. Whatever the client, metadata requests
	// are limited to 15 seconds and downloads to 5 minutes.
	HTTPClient *http.Client
	// GOOS and GOARCH default to those of the running program.
	GOOS, GOARCH string
	Logger       *slog.Logger
}

// Manager installs and lists OpenTTD releases. It is safe for concurrent use,
// and expects to be the only user of its directory.
type Manager struct {
	dir            string
	basesetDirs    []string
	defaultVersion string
	bundledDir     string // absolute, or empty
	baseURL        string
	jgrppBaseURL   string
	arm64BaseURL   string
	githubToken    string
	client         *http.Client
	goos, goarch   string
	log            *slog.Logger

	// downloadHosts are the hosts (with port, if any) that JGRPP archives may
	// be downloaded from; insecureDownloads also permits plain http for them.
	downloadHosts     map[string]bool
	insecureDownloads bool

	mu         sync.Mutex // guards installing and serialises deletion
	installing map[string]bool

	// fetch is a one slot semaphore guarding cache; unlike a mutex, waiting
	// for it can be cancelled.
	fetch chan struct{}
	cache releaseCache

	// jgrppFetch likewise guards jgrppCache. It is separate from fetch, so
	// that a failing or rate limited GitHub never delays the official releases.
	jgrppFetch chan struct{}
	jgrppCache jgrppCache

	// arm64Fetch likewise guards arm64Cache, which on linux/arm64 replaces both
	// fetch and jgrppFetch: vanilla and JGRPP builds share one release.
	arm64Fetch chan struct{}
	arm64Cache arm64Cache

	// Limits and clock, replaced by tests.
	maxDownload int64
	maxExtract  int64
	maxEntries  int
	now         func() time.Time
}

// NewManager returns a Manager for opts.Dir, creating the directory if needed
// and removing what interrupted installations left in it.
func NewManager(opts Options) (*Manager, error) {
	if opts.Dir == "" {
		return nil, errors.New("new version manager: directory is empty")
	}
	dir, err := filepath.Abs(opts.Dir)
	if err != nil {
		return nil, fmt.Errorf("new version manager: resolve %s: %w", opts.Dir, err)
	}
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return nil, fmt.Errorf("new version manager: create directory: %w", err)
	}

	basesets := opts.BasesetDirs
	if len(basesets) == 0 {
		basesets = []string{defaultBasesetDir}
	}
	absBasesets := make([]string, 0, len(basesets))
	for _, b := range basesets {
		// A leading slash is already absolute where the releases run; leave
		// it alone so that Windows does not prepend a drive.
		if !strings.HasPrefix(b, "/") {
			if b, err = filepath.Abs(b); err != nil {
				return nil, fmt.Errorf("new version manager: resolve baseset directory: %w", err)
			}
		}
		absBasesets = append(absBasesets, b)
	}

	bundledDir := opts.BundledDir
	if bundledDir != "" {
		if bundledDir, err = filepath.Abs(bundledDir); err != nil {
			return nil, fmt.Errorf("new version manager: resolve bundled directory: %w", err)
		}
	}

	m := &Manager{
		dir:               dir,
		basesetDirs:       absBasesets,
		defaultVersion:    opts.DefaultVersion,
		bundledDir:        bundledDir,
		baseURL:           strings.TrimRight(cmp.Or(opts.BaseURL, DefaultBaseURL), "/"),
		jgrppBaseURL:      strings.TrimRight(cmp.Or(opts.JGRPPBaseURL, DefaultJGRPPBaseURL), "/"),
		arm64BaseURL:      strings.TrimRight(cmp.Or(opts.ARM64BaseURL, DefaultARM64BaseURL), "/"),
		githubToken:       strings.TrimSpace(opts.GitHubToken),
		client:            cmp.Or(opts.HTTPClient, &http.Client{}),
		goos:              cmp.Or(opts.GOOS, runtime.GOOS),
		goarch:            cmp.Or(opts.GOARCH, runtime.GOARCH),
		log:               cmp.Or(opts.Logger, slog.Default()),
		downloadHosts:     map[string]bool{},
		insecureDownloads: opts.AllowInsecureDownloadHosts,
		installing:        map[string]bool{},
		fetch:             make(chan struct{}, 1),
		jgrppFetch:        make(chan struct{}, 1),
		arm64Fetch:        make(chan struct{}, 1),
		maxDownload:       maxDownloadBytes,
		maxExtract:        maxExtractBytes,
		maxEntries:        maxEntries,
		now:               time.Now,
	}
	for _, host := range defaultDownloadHosts {
		m.downloadHosts[host] = true
	}
	if m.jgrppBaseURL != DefaultJGRPPBaseURL {
		// A custom API server, such as a test one, serves its own downloads.
		u, err := url.Parse(m.jgrppBaseURL)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("new version manager: invalid JGRPP base URL %q", m.jgrppBaseURL)
		}
		m.downloadHosts[strings.ToLower(u.Host)] = true
	}
	if m.arm64BaseURL != DefaultARM64BaseURL {
		u, err := url.Parse(m.arm64BaseURL)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("new version manager: invalid arm64 base URL %q", m.arm64BaseURL)
		}
		m.downloadHosts[strings.ToLower(u.Host)] = true
	}
	if err := m.removeLeftovers(); err != nil {
		return nil, fmt.Errorf("new version manager: %w", err)
	}
	return m, nil
}

// ValidateVersion is the method form of the package function.
func (m *Manager) ValidateVersion(v string) error { return ValidateVersion(v) }

func (m *Manager) supportedPlatform() bool {
	return m.goos == "linux" && (m.goarch == "amd64" || m.goarch == "arm64")
}

// isARM64 reports whether releases come from the arm64-builds release instead
// of the official release server and the JGRPP repository.
func (m *Manager) isARM64() bool {
	return m.goos == "linux" && m.goarch == "arm64"
}

func (m *Manager) openRoot() (*os.Root, error) {
	root, err := os.OpenRoot(m.dir)
	if err != nil {
		return nil, fmt.Errorf("open versions directory: %w", err)
	}
	return root, nil
}

func (m *Manager) removeLeftovers() (err error) {
	root, err := m.openRoot()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()

	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return fmt.Errorf("read versions directory: %w", err)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), tmpPrefix) && !strings.HasPrefix(e.Name(), trashPrefix) {
			continue
		}
		if err := root.RemoveAll(e.Name()); err != nil {
			m.log.Warn("could not remove leftover of an interrupted installation", "name", e.Name(), "error", err)
		}
	}
	return nil
}

// Installed returns the releases on disk, newest first. The result is never
// nil.
func (m *Manager) Installed() (list []InstalledVersion, err error) {
	list = []InstalledVersion{}
	root, err := m.openRoot()
	if errors.Is(err, fs.ErrNotExist) {
		return list, nil
	}
	if err != nil {
		return list, fmt.Errorf("list installed versions: %w", err)
	}
	defer func() { err = errors.Join(err, root.Close()) }()

	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return list, fmt.Errorf("list installed versions: %w", err)
	}
	for _, e := range entries {
		if ValidateVersion(e.Name()) != nil {
			continue
		}
		v, err := m.inspect(root, e.Name())
		if errors.Is(err, ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			continue // incomplete, or deleted while listing
		}
		if err != nil {
			return list, fmt.Errorf("list installed versions: %w", err)
		}
		list = append(list, v)
	}
	slices.SortFunc(list, func(a, b InstalledVersion) int { return Compare(b.Version, a.Version) })
	return list, nil
}

// checkInstalled returns the directory information of an installed version,
// or ErrNotFound. Symbolic links do not count as an installation.
func checkInstalled(root *os.Root, version string) (fs.FileInfo, error) {
	dir, err := root.Lstat(version)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !dir.IsDir()) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, version)
	}
	if err != nil {
		return nil, fmt.Errorf("inspect version %s: %w", version, err)
	}
	bin, err := root.Lstat(path.Join(version, binaryName))
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !isExecutable(bin)) {
		return nil, fmt.Errorf("%w: %s has no executable", ErrNotFound, version)
	}
	if err != nil {
		return nil, fmt.Errorf("inspect version %s: %w", version, err)
	}
	return dir, nil
}

func isExecutable(info fs.FileInfo) bool {
	// Windows has no executable bit.
	return info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode().Perm()&0o111 != 0)
}

func (m *Manager) inspect(root *os.Root, version string) (InstalledVersion, error) {
	dir, err := checkInstalled(root, version)
	if err != nil {
		return InstalledVersion{}, err
	}
	var size int64
	// WalkDir does not follow symbolic links, so linked basesets are not
	// counted.
	err = fs.WalkDir(root.FS(), version, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		size += info.Size()
		return nil
	})
	if err != nil {
		return InstalledVersion{}, fmt.Errorf("measure version %s: %w", version, err)
	}
	return InstalledVersion{
		Version:     version,
		Flavor:      FlavorOf(version),
		BinaryPath:  filepath.Join(m.dir, version, binaryName),
		SizeBytes:   size,
		InstalledAt: dir.ModTime().UTC().Format(time.RFC3339),
	}, nil
}

// BinaryPath returns the absolute path of the executable of an installed
// version. The error matches ErrInvalidVersion or ErrNotFound.
func (m *Manager) BinaryPath(version string) (binary string, err error) {
	if err := ValidateVersion(version); err != nil {
		return "", err
	}
	root, err := m.openRoot()
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%w: %s", ErrNotFound, version)
	}
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, root.Close()) }()

	if _, err := checkInstalled(root, version); err != nil {
		return "", err
	}
	return filepath.Join(m.dir, version, binaryName), nil
}

// Delete removes an installed version, complete or not. The caller must make
// sure that no server still depends on it. The error matches
// ErrInvalidVersion, ErrAlreadyInstalling or ErrNotFound.
func (m *Manager) Delete(version string) (err error) {
	if err := ValidateVersion(version); err != nil {
		return err
	}
	root, err := m.openRoot()
	if err != nil {
		return fmt.Errorf("delete version %s: %w", version, err)
	}
	defer func() { err = errors.Join(err, root.Close()) }()

	trash, err := m.discard(root, version)
	if err != nil {
		return fmt.Errorf("delete version %s: %w", version, err)
	}
	if err := root.RemoveAll(trash); err != nil {
		return fmt.Errorf("delete version %s: remove files: %w", version, err)
	}
	m.log.Info("deleted openttd version", "version", version)
	return nil
}

// discard renames an installation out of the way, so that it disappears at
// once even if removing its files fails half way.
func (m *Manager) discard(root *os.Root, version string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.installing[version] {
		return "", ErrAlreadyInstalling
	}
	info, err := root.Lstat(version)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.IsDir()) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("inspect: %w", err)
	}
	trash := trashPrefix + rand.Text()
	if err := root.Rename(version, trash); err != nil {
		return "", fmt.Errorf("move aside: %w", err)
	}
	return trash, nil
}

// beginInstall reserves a version and returns the function releasing it.
func (m *Manager) beginInstall(version string) (func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.installing[version] {
		return nil, fmt.Errorf("%w: %s", ErrAlreadyInstalling, version)
	}
	m.installing[version] = true
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.installing, version)
	}, nil
}

func (m *Manager) isInstalling(version string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.installing[version]
}
