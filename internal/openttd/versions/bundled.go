package versions

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// bundledVersion returns the version of the release bundled in BundledDir, the
// default one, if there is such a release that can be installed.
func (m *Manager) bundledVersion() (string, bool) {
	v := m.defaultVersion
	if m.bundledDir == "" || v == "" || ValidateVersion(v) != nil || CheckSupported(v) != nil {
		return "", false
	}
	return v, true
}

// hasBundled reports whether version is the bundled release and its binary is
// present, so that it can be installed without a download.
func (m *Manager) hasBundled(version string) bool {
	v, ok := m.bundledVersion()
	if !ok || v != version {
		return false
	}
	info, err := os.Stat(filepath.Join(m.bundledDir, binaryName))
	return err == nil && info.Mode().IsRegular()
}

// BundledVersion returns the version of the release bundled with the manager
// (BundledDir), or "" if there is none.
func (m *Manager) BundledVersion() string {
	v, _ := m.bundledVersion()
	return v
}

// SeedBundled installs the release bundled in BundledDir as the default
// version, by copying it, unless that version is already installed. It reports
// whether it installed it, and does nothing without a BundledDir or a known,
// supported DefaultVersion. It works offline and on every platform.
//
// The caller must make sure that BundledDir holds the release DefaultVersion
// names: the binary is not run to check.
func (m *Manager) SeedBundled(ctx context.Context) (seeded bool, err error) {
	version, ok := m.bundledVersion()
	if !ok {
		return false, nil
	}
	done, err := m.beginInstall(version)
	if err != nil {
		return false, err
	}
	defer done()

	root, err := m.openRoot()
	if err != nil {
		return false, fmt.Errorf("seed bundled openttd %s: %w", version, err)
	}
	defer func() { err = errors.Join(err, root.Close()) }()

	switch _, err := checkInstalled(root, version); {
	case err == nil:
		return false, nil
	case !errors.Is(err, ErrNotFound):
		return false, fmt.Errorf("seed bundled openttd %s: %w", version, err)
	}
	if err := m.installBundled(ctx, root, version); err != nil {
		return false, fmt.Errorf("seed bundled openttd %s: %w", version, err)
	}
	m.log.Info("installed the bundled openttd release", "version", version, "from", m.bundledDir)
	return true, nil
}

// installBundled copies BundledDir into a staging directory and publishes it as
// version. The caller holds the installation of version.
func (m *Manager) installBundled(ctx context.Context, root *os.Root, version string) error {
	staging := tmpPrefix + rand.Text()
	defer func() {
		if rmErr := root.RemoveAll(staging); rmErr != nil {
			m.log.Warn("could not remove temporary installation files", "name", staging, "error", rmErr)
		}
	}()
	if err := m.copyBundled(ctx, root, staging); err != nil {
		return err
	}
	return m.publish(root, staging, version)
}

// copyBundled fills a new directory named staging with a copy of BundledDir,
// and completes it into a usable installation like unpack does.
func (m *Manager) copyBundled(ctx context.Context, root *os.Root, staging string) (err error) {
	if err := root.Mkdir(staging, dirPerm); err != nil {
		return fmt.Errorf("create staging directory: %w", err)
	}
	target, err := root.OpenRoot(staging)
	if err != nil {
		return fmt.Errorf("open staging directory: %w", err)
	}
	// Closed before the directory is renamed.
	defer func() { err = errors.Join(err, target.Close()) }()

	limits := extractLimits{bytes: m.maxExtract, entries: m.maxEntries}
	if err := m.copyTree(ctx, m.bundledDir, target, limits); err != nil {
		return fmt.Errorf("copy %s: %w", m.bundledDir, err)
	}

	bin, err := target.Lstat(binaryName)
	if err != nil {
		return fmt.Errorf("bundled release has no %s binary: %w", binaryName, err)
	}
	if !bin.Mode().IsRegular() {
		return fmt.Errorf("bundled %s is not a regular file", binaryName)
	}
	if err := target.Chmod(binaryName, execPerm); err != nil {
		return fmt.Errorf("make %s executable: %w", binaryName, err)
	}
	return m.linkBasesets(target, filepath.Join(m.dir, staging))
}

// copyTree copies the directories, regular files and local symbolic links of
// src into root, with the limits of an archive. Only the executable bit of the
// file modes is kept. Symbolic links leaving src, such as the image's link to
// OpenGFX in baseset/, which linkBasesets makes again, are left out, as are
// special files. Symbolic links are never followed.
func (m *Manager) copyTree(ctx context.Context, src string, root *os.Root, limits extractLimits) error {
	var links []archiveLink
	var written int64
	entries := 0
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if entries++; entries > limits.entries {
			return fmt.Errorf("%w: more than %d entries", errArchiveTooLarge, limits.entries)
		}
		name := filepath.ToSlash(rel)
		if !filepath.IsLocal(rel) || strings.ContainsAny(name, "\\\x00") {
			return fmt.Errorf("unsafe path %q", name)
		}

		switch mode := d.Type(); {
		case mode.IsDir():
			if err := root.MkdirAll(name, dirPerm); err != nil {
				return fmt.Errorf("create directory %s: %w", name, err)
			}
		case mode.IsRegular():
			info, err := d.Info()
			if err != nil {
				return err
			}
			if info.Size() > limits.bytes-written {
				return fmt.Errorf("%w: more than %d bytes", errArchiveTooLarge, limits.bytes)
			}
			written += info.Size()
			return copyFile(root, name, p, info)
		case mode&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return fmt.Errorf("read link %s: %w", name, err)
			}
			target = filepath.ToSlash(target)
			if !localLink(name, target) {
				// Expected for the basesets, which are linked again below.
				level := m.log.Warn
				if strings.HasPrefix(name, basesetDir+"/") {
					level = m.log.Debug
				}
				level("skipped a symbolic link leaving the bundled release", "name", name, "target", target)
				return nil
			}
			links = append(links, archiveLink{name: name, target: target})
		default:
			m.log.Warn("skipped a special file of the bundled release", "name", name, "type", mode.String())
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, link := range links {
		if err := makeLink(root, link, func() error { return root.Symlink(filepath.FromSlash(link.target), link.name) }); err != nil {
			return err
		}
	}
	return nil
}

// copyFile copies the regular file at src, described by info, to name inside
// root. A file that grew since is cut to its measured size.
func copyFile(root *os.Root, name, src string, info fs.FileInfo) (err error) {
	f, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open %s: %w", name, err)
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	return writeFile(root, path.Clean(name), io.LimitReader(f, info.Size()), info.Mode())
}
