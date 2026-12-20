package versions

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
)

// Install downloads a release, verifies it against its manifest (vanilla) or
// the digest of its GitHub asset (JGRPP, and every release on linux/arm64) and
// unpacks it into the versions directory. Installing a version that is already
// present returns it without downloading anything, and the bundled release (see
// Options.BundledDir) is copied from there, on any platform.
//
// The error matches ErrUnsupportedPlatform, ErrInvalidVersion,
// ErrAlreadyInstalling, ErrNotFound (no such release), ErrRateLimited (GitHub
// refuses the lookup of a release) or ErrChecksumMismatch.
func (m *Manager) Install(ctx context.Context, version string) (InstalledVersion, error) {
	if !m.supportedPlatform() && !m.hasBundled(version) {
		return InstalledVersion{}, fmt.Errorf("%w: %s/%s", ErrUnsupportedPlatform, m.goos, m.goarch)
	}
	if err := ValidateVersion(version); err != nil {
		return InstalledVersion{}, err
	}
	done, err := m.beginInstall(version)
	if err != nil {
		return InstalledVersion{}, err
	}
	defer done()

	installed, err := m.install(ctx, version)
	if err != nil {
		return InstalledVersion{}, fmt.Errorf("install version %s: %w", version, err)
	}
	return installed, nil
}

func (m *Manager) install(ctx context.Context, version string) (result InstalledVersion, err error) {
	root, err := m.openRoot()
	if err != nil {
		return InstalledVersion{}, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()

	switch existing, err := m.inspect(root, version); {
	case err == nil:
		return existing, nil
	case !errors.Is(err, ErrNotFound):
		return InstalledVersion{}, err
	}
	if err := CheckSupported(version); err != nil {
		return InstalledVersion{}, err
	}
	if m.hasBundled(version) {
		if err := m.installBundled(ctx, root, version); err != nil {
			return InstalledVersion{}, err
		}
		m.log.Info("installed the bundled openttd release", "version", version, "from", m.bundledDir)
		return m.inspect(root, version)
	}
	if !m.supportedPlatform() {
		return InstalledVersion{}, fmt.Errorf("%w: %s/%s", ErrUnsupportedPlatform, m.goos, m.goarch)
	}

	var src source
	switch {
	case m.isARM64():
		// Both flavors come from the arm64-builds release.
		src, err = m.arm64Source(ctx, version)
	case FlavorOf(version) == FlavorJGRPP:
		src, err = m.jgrppSource(ctx, version)
	default:
		src, err = m.vanillaSource(ctx, version)
	}
	if err != nil {
		return InstalledVersion{}, err
	}
	m.log.Info("downloading openttd", "version", version, "flavor", FlavorOf(version))

	// Both work files are removed on every path; after a successful rename the
	// staging directory is already gone.
	work := tmpPrefix + rand.Text()
	download, staging := work+".tar.xz", work
	defer func() {
		for _, name := range []string{download, staging} {
			if rmErr := root.RemoveAll(name); rmErr != nil {
				m.log.Warn("could not remove temporary installation files", "name", name, "error", rmErr)
			}
		}
	}()

	if err := m.download(ctx, src.client, root, download, src.url, src.sha256); err != nil {
		return InstalledVersion{}, err
	}
	if err := m.unpack(ctx, root, download, staging); err != nil {
		return InstalledVersion{}, err
	}
	if err := m.publish(root, staging, version); err != nil {
		return InstalledVersion{}, err
	}
	installed, err := m.inspect(root, version)
	if err != nil {
		return InstalledVersion{}, err
	}
	m.log.Info("installed openttd", "version", version, "bytes", installed.SizeBytes)
	return installed, nil
}

// source is where to download a release from, and the SHA-256 its archive must
// have.
type source struct {
	url    string
	sha256 string // lowercase hex
	client *http.Client
}

// vanillaSource finds the archive of an official release through the manifest
// published next to it.
func (m *Manager) vanillaSource(ctx context.Context, version string) (source, error) {
	releaseURL := m.baseURL + "/" + url.PathEscape(version)
	manifest, err := m.getMetadata(ctx, releaseURL+"/manifest.yaml")
	if err != nil {
		return source{}, fmt.Errorf("fetch manifest: %w", err)
	}
	file, err := findArchive(manifest, "openttd-"+version+"-linux-generic-amd64.tar.xz")
	if err != nil {
		return source{}, err
	}
	return source{url: releaseURL + "/" + url.PathEscape(file.id), sha256: file.sha256, client: m.client}, nil
}

// download stores the file at fileURL as name, and checks its SHA-256. The
// request carries no credentials, whatever the client.
func (m *Manager) download(ctx context.Context, client *http.Client, root *os.Root, name, fileURL, wantSum string) (err error) {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	resp, err := m.getVia(ctx, client, fileURL)
	if err != nil {
		return fmt.Errorf("download archive: %w", err)
	}
	defer func() { err = errors.Join(err, resp.Body.Close()) }()

	if resp.ContentLength > m.maxDownload {
		return fmt.Errorf("download archive: larger than %d bytes", m.maxDownload)
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create download file: %w", err)
	}
	defer func() { err = errors.Join(err, f.Close()) }()

	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(resp.Body, m.maxDownload+1))
	if err != nil {
		return fmt.Errorf("download archive: %w", err)
	}
	if n > m.maxDownload {
		return fmt.Errorf("download archive: larger than %d bytes", m.maxDownload)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != wantSum {
		return fmt.Errorf("%w: got %s, want %s", ErrChecksumMismatch, got, wantSum)
	}
	return nil
}

// unpack extracts the verified archive into a new directory named staging, and
// completes it into a usable installation.
func (m *Manager) unpack(ctx context.Context, root *os.Root, archiveName, staging string) (err error) {
	if err := root.Mkdir(staging, dirPerm); err != nil {
		return fmt.Errorf("create staging directory: %w", err)
	}
	target, err := root.OpenRoot(staging)
	if err != nil {
		return fmt.Errorf("open staging directory: %w", err)
	}
	// Closed before the directory is renamed.
	defer func() { err = errors.Join(err, target.Close()) }()

	f, err := root.Open(archiveName)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer func() { err = errors.Join(err, f.Close()) }()

	limits := extractLimits{bytes: m.maxExtract, entries: m.maxEntries}
	if err := extractTarXz(ctx, f, target, limits); err != nil {
		return fmt.Errorf("extract archive: %w", err)
	}

	bin, err := target.Lstat(binaryName)
	if err != nil {
		return fmt.Errorf("archive has no %s binary: %w", binaryName, err)
	}
	if !bin.Mode().IsRegular() {
		return fmt.Errorf("archive entry %s is not a regular file", binaryName)
	}
	if err := target.Chmod(binaryName, execPerm); err != nil {
		return fmt.Errorf("make %s executable: %w", binaryName, err)
	}
	return m.linkBasesets(target, filepath.Join(m.dir, staging))
}

// linkBasesets links every baseset of the configured directories into the
// installation: OpenTTD looks for them next to its binary. What the release
// ships itself is kept.
func (m *Manager) linkBasesets(target *os.Root, targetDir string) error {
	if err := target.Mkdir(basesetDir, dirPerm); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("create baseset directory: %w", err)
	}
	info, err := target.Lstat(basesetDir)
	if err != nil {
		return fmt.Errorf("inspect baseset directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("archive entry %s is not a directory", basesetDir)
	}

	linked := 0
	for _, dir := range m.basesetDirs {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read baseset directory: %w", err)
		}
		for _, e := range entries {
			source := filepath.Join(dir, e.Name())
			if info, err := os.Stat(source); err != nil || !info.IsDir() {
				continue
			}
			name := path.Join(basesetDir, e.Name())
			if _, err := target.Lstat(name); err == nil {
				continue
			} else if !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("inspect %s: %w", name, err)
			}
			// These links deliberately leave the versions directory, which
			// is why they are not made through the os.Root.
			if err := os.Symlink(source, filepath.Join(targetDir, basesetDir, e.Name())); err != nil {
				return fmt.Errorf("link baseset %s: %w", e.Name(), err)
			}
			linked++
		}
	}
	if linked == 0 {
		m.log.Warn("no baseset linked into the openttd installation", "searched", m.basesetDirs)
	}
	return nil
}

// publish moves a complete staging directory to its final name.
func (m *Manager) publish(root *os.Root, staging, version string) error {
	// The modification time of the directory records the installation date.
	now := m.now()
	if err := root.Chtimes(staging, now, now); err != nil {
		return fmt.Errorf("set installation time: %w", err)
	}
	if err := root.Chmod(staging, dirPerm); err != nil {
		return fmt.Errorf("set directory permissions: %w", err)
	}
	// Anything already there is not a usable installation, or install would
	// have returned it.
	if err := root.RemoveAll(version); err != nil {
		return fmt.Errorf("remove incomplete installation: %w", err)
	}
	if err := root.Rename(staging, version); err != nil {
		return fmt.Errorf("move installation into place: %w", err)
	}
	return nil
}
