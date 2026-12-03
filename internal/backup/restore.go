package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"openttd-server-manager/internal/openttd/ini"
)

// ErrInvalidArchive reports a backup that is damaged, unsafe or too large to be
// restored.
var ErrInvalidArchive = errors.New("invalid backup archive")

// Limits of an archive that is restored.
const (
	maxRestoreFiles = 2000
	// maxRestoreEntries bounds files and directories together.
	maxRestoreEntries = 2 * maxRestoreFiles
	maxRestoreBytes   = 512 << 20
	// maxConfigBytes bounds a configuration file, which is parsed in memory.
	maxConfigBytes = 4 << 20
	// maxTrailingBytes bounds the padding after the end of the tar stream.
	maxTrailingBytes = 1 << 20
)

const (
	mainConfigName    = "openttd.cfg"
	privateConfigName = "private.cfg"
	// restorePrefix names the staging directory inside a server directory. It
	// matches excluded, so a leftover one never goes into a backup.
	restorePrefix = ".restore.tmp-"
	stagedDir     = "new"
	replacedDir   = "old"

	restoredPerm      = 0o640
	mainConfigPerm    = 0o640
	privateConfigPerm = 0o600

	fallbackINIVersion = "7"
	bindSection        = "server_bind_addresses"
)

// restoredDirs are the directories of a server that a restore replaces as a
// whole.
var restoredDirs = []string{"save", "scenario", "newgrf"}

// managedNetworkKeys are the [network] settings of openttd.cfg that belong to
// the manager and therefore survive a restore.
var managedNetworkKeys = []string{
	"server_port",
	"server_admin_port",
	"server_admin_chat",
	"allow_insecure_admin_login",
}

// RestoreResult describes a completed restore.
type RestoreResult struct {
	BackupName    string   `json:"backupName"`
	RestoredFiles []string `json:"restoredFiles"` // slash separated, never nil
}

// Restore replaces the configuration, savegames, scenarios and NewGRFs in
// serverDir with the content of a backup. The server should not be running.
//
// The save, scenario and newgrf directories end up holding exactly what the
// archive holds. openttd.cfg and private.cfg are replaced if archived, keeping
// the manager-owned network settings of the current files. secrets.cfg is never
// touched.
//
// The whole archive is validated before serverDir is modified; an unacceptable
// one yields ErrInvalidArchive. The new content is prepared in a staging
// directory and then swapped in, and a failing swap is rolled back. A missing
// backup or server directory yields ErrNotFound.
func (s *Store) Restore(ctx context.Context, serverID, name, serverDir string) (result RestoreResult, err error) {
	result = RestoreResult{BackupName: name, RestoredFiles: []string{}}
	fail := func(err error) (RestoreResult, error) {
		return RestoreResult{BackupName: name, RestoredFiles: []string{}},
			fmt.Errorf("restore backup of %s: %w", serverID, err)
	}
	if err := checkServerID(serverID); err != nil {
		return fail(err)
	}
	if !namePattern.MatchString(name) {
		return fail(fmt.Errorf("%w: %q", ErrInvalidName, name))
	}
	if serverDir == "" {
		return fail(fmt.Errorf("%w: empty server directory", ErrInvalidInput))
	}
	defer s.lockServer(serverID)()

	archive, _, err := s.Open(serverID, name)
	if err != nil {
		return fail(err)
	}
	defer archive.Close() // read only: a close error cannot lose data

	// First pass: reject the archive before anything is written.
	files, err := walkArchive(ctx, archive, nil)
	if err != nil {
		return fail(err)
	}

	root, err := os.OpenRoot(serverDir)
	if errors.Is(err, fs.ErrNotExist) {
		return fail(fmt.Errorf("%w: server directory is missing: %w", ErrNotFound, err))
	}
	if err != nil {
		return fail(fmt.Errorf("open server directory: %w", err))
	}
	defer root.Close() // read only: a close error cannot lose data

	staging := restorePrefix + rand.Text()
	if err := root.Mkdir(staging, dirPerm); err != nil {
		return fail(fmt.Errorf("create staging directory: %w", err))
	}
	keepStaging := false
	defer func() {
		if keepStaging {
			return
		}
		if rerr := root.RemoveAll(staging); rerr != nil {
			s.logger.WarnContext(ctx, "removing restore staging directory failed",
				"server_id", serverID, "directory", staging, "error", rerr)
		}
	}()

	if err := stage(ctx, root, staging, archive); err != nil {
		return fail(err)
	}
	if err := mergeConfigs(root, serverDir, staging, files); err != nil {
		return fail(err)
	}
	// Last chance to cancel: the swap is not interrupted.
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if err := swapIn(root, staging, files); err != nil {
		if errors.Is(err, errRollback) {
			keepStaging = true // it may hold the only copy of replaced files
			err = fmt.Errorf("%w (previous files are kept in %s)", err, staging)
		}
		return fail(err)
	}
	if err := syncRoot(root); err != nil {
		return fail(fmt.Errorf("sync server directory: %w", err))
	}
	result.RestoredFiles = files
	return result, nil
}

// walkArchive reads a backup from its start and validates every entry. For each
// file to be restored it calls visit, if not nil, with the slash separated name
// and the content. It returns the names of those files, sorted.
func walkArchive(ctx context.Context, archive io.ReadSeeker, visit func(name string, content io.Reader) error) ([]string, error) {
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("rewind archive: %w", err)
	}
	gz, err := gzip.NewReader(contextReader{ctx: ctx, r: archive})
	if err != nil {
		return nil, archiveError(ctx, "read gzip header", err)
	}
	defer gz.Close() // read only: a close error cannot lose data
	tr := tar.NewReader(gz)

	files := []string{}
	seen := map[string]bool{} // name -> is a directory
	var entries, regular int
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		// With GODEBUG=tarinsecurepath=0 unsafe names come with a header and
		// ErrInsecurePath; either way the archive is rejected.
		if err != nil {
			return nil, archiveError(ctx, "read tar stream", err)
		}
		if entries++; entries > maxRestoreEntries {
			return nil, fmt.Errorf("%w: more than %d entries", ErrInvalidArchive, maxRestoreEntries)
		}

		isDir := hdr.Typeflag == tar.TypeDir
		if !isDir && hdr.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("%w: %q is a link or special file", ErrInvalidArchive, hdr.Name)
		}
		name := hdr.Name
		if isDir {
			name = strings.TrimSuffix(name, "/")
		}
		if err := checkEntryName(name); err != nil {
			return nil, err
		}
		if !isDir {
			if regular++; regular > maxRestoreFiles {
				return nil, fmt.Errorf("%w: more than %d files", ErrInvalidArchive, maxRestoreFiles)
			}
			if hdr.Size < 0 || hdr.Size > maxRestoreBytes-total {
				return nil, fmt.Errorf("%w: more than %d bytes of content", ErrInvalidArchive, int64(maxRestoreBytes))
			}
			total += hdr.Size
		}

		restore, err := classify(name, isDir, hdr.Size)
		if err != nil {
			return nil, err
		}
		if !restore {
			continue
		}
		if err := checkConflict(seen, name, isDir); err != nil {
			return nil, err
		}
		if isDir {
			continue
		}
		files = append(files, name)
		content := &entryReader{r: tr}
		if visit != nil {
			if err := visit(name, content); err != nil {
				if content.err != nil {
					return nil, archiveError(ctx, "read "+name, content.err)
				}
				return nil, err
			}
		}
		// Whatever is left, which is everything on the validation pass.
		if _, err := io.Copy(io.Discard, content); err != nil {
			return nil, archiveError(ctx, "read "+name, err)
		}
	}

	// Reading to the end of the gzip stream verifies its checksum.
	n, err := io.Copy(io.Discard, io.LimitReader(gz, maxTrailingBytes+1))
	if err != nil {
		return nil, archiveError(ctx, "read end of archive", err)
	}
	if n > maxTrailingBytes {
		return nil, fmt.Errorf("%w: too much data after the tar stream", ErrInvalidArchive)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%w: nothing to restore", ErrInvalidArchive)
	}
	slices.Sort(files)
	return files, nil
}

// entryReader remembers a failure to read the archive, to tell it apart from a
// failure to write the extracted file.
type entryReader struct {
	r   io.Reader
	err error
}

func (e *entryReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		e.err = err
	}
	return n, err
}

// archiveError blames the archive for a read failure, unless the context is done.
func archiveError(ctx context.Context, what string, err error) error {
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}
	return fmt.Errorf("%w: %s: %w", ErrInvalidArchive, what, err)
}

// checkEntryName accepts only clean, relative, slash separated paths that are
// harmless on this system.
func checkEntryName(name string) error {
	bad := name == "" || name == "." ||
		strings.ContainsRune(name, '\\') ||
		strings.ContainsFunc(name, unicode.IsControl) ||
		(len(name) >= 2 && name[1] == ':') || // drive letter
		path.Clean(name) != name
	if !bad {
		// Localize rejects absolute paths, ".." elements and, on Windows,
		// colons and reserved names.
		_, err := filepath.Localize(name)
		bad = err != nil
	}
	if bad {
		return fmt.Errorf("%w: unsafe path %q", ErrInvalidArchive, name)
	}
	return nil
}

// classify reports whether a validly named entry gets restored. The manifest and
// anything excluded from backups, such as secrets.cfg, are ignored; any other
// entry outside the expected layout is an error.
func classify(name string, isDir bool, size int64) (bool, error) {
	parts := strings.Split(name, "/")
	if slices.ContainsFunc(parts, excluded) {
		return false, nil
	}
	switch top := parts[0]; {
	case name == manifestName && !isDir:
		return false, nil
	case (name == mainConfigName || name == privateConfigName) && !isDir:
		if size > maxConfigBytes {
			return false, fmt.Errorf("%w: %s exceeds %d bytes", ErrInvalidArchive, name, maxConfigBytes)
		}
		return true, nil
	case slices.Contains(restoredDirs, top) && (len(parts) > 1 || isDir):
		return true, nil
	}
	return false, fmt.Errorf("%w: unexpected entry %q", ErrInvalidArchive, name)
}

// checkConflict records an entry and rejects files that occur twice or that are
// also used as a directory.
func checkConflict(seen map[string]bool, name string, isDir bool) error {
	conflict := fmt.Errorf("%w: conflicting entries for %q", ErrInvalidArchive, name)
	if wasDir, ok := seen[name]; ok && (!wasDir || !isDir) {
		return conflict
	}
	seen[name] = isDir
	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		if wasDir, ok := seen[dir]; ok && !wasDir {
			return conflict
		}
		seen[dir] = true
	}
	return nil
}

// stage extracts the files to be restored below the staging directory.
func stage(ctx context.Context, root *os.Root, staging string, archive io.ReadSeeker) error {
	for _, dir := range []string{stagedDir, replacedDir} {
		if err := root.Mkdir(filepath.Join(staging, dir), dirPerm); err != nil {
			return fmt.Errorf("create staging directory: %w", err)
		}
	}
	_, err := walkArchive(ctx, archive, func(name string, content io.Reader) error {
		target := filepath.Join(staging, stagedDir, filepath.FromSlash(name))
		if err := root.MkdirAll(filepath.Dir(target), dirPerm); err != nil {
			return fmt.Errorf("extract %s: %w", name, err)
		}
		if err := extract(root, target, content); err != nil {
			return fmt.Errorf("extract %s: %w", name, err)
		}
		return nil
	})
	return err
}

// extract writes content to the new file target and syncs it.
func extract(root *os.Root, target string, content io.Reader) (err error) {
	f, err := root.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, restoredPerm)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if _, err := io.Copy(f, content); err != nil {
		return err
	}
	return f.Sync()
}

// mergeConfigs rewrites the staged configuration files so that they keep the
// manager-owned settings of the current ones.
func mergeConfigs(root *os.Root, serverDir, staging string, files []string) error {
	merges := []struct {
		name  string
		perm  os.FileMode
		merge func(restored, current *ini.File) error
	}{
		{name: mainConfigName, perm: mainConfigPerm, merge: mergeMain},
		{name: privateConfigName, perm: privateConfigPerm, merge: mergePrivate},
	}
	for _, m := range merges {
		if !slices.Contains(files, m.name) {
			continue
		}
		staged := filepath.Join(staging, stagedDir, m.name)
		restored, err := loadINI(root, staged)
		if err != nil {
			return fmt.Errorf("read archived %s: %w", m.name, err)
		}
		current, err := loadINI(root, m.name)
		if errors.Is(err, fs.ErrNotExist) {
			current = nil
		} else if err != nil {
			return fmt.Errorf("read current %s: %w", m.name, err)
		}
		if err := m.merge(restored, current); err != nil {
			return fmt.Errorf("merge %s: %w", m.name, err)
		}
		if err := restored.WriteFile(filepath.Join(serverDir, staged), m.perm); err != nil {
			return fmt.Errorf("write %s: %w", m.name, err)
		}
	}
	return nil
}

// loadINI parses a regular file below root.
func loadINI(root *os.Root, name string) (*ini.File, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close() // read only: a close error cannot lose data
	return ini.Parse(f)
}

// mergeMain adjusts a restored openttd.cfg; current is nil if there is none.
func mergeMain(restored, current *ini.File) error {
	version := fallbackINIVersion
	if current != nil {
		for _, key := range managedNetworkKeys {
			value, ok := current.Get("network", key)
			if !ok {
				restored.Delete("network", key)
				continue
			}
			if err := restored.Set("network", key, value); err != nil {
				return err
			}
		}
		if v, ok := current.Get("version", "ini_version"); ok && validINIVersion(v) {
			version = v
		}
	}
	// Without it OpenTTD ignores private.cfg and secrets.cfg.
	if v, ok := restored.Get("version", "ini_version"); ok && validINIVersion(v) {
		return nil
	}
	return restored.Set("version", "ini_version", version)
}

func validINIVersion(v string) bool {
	n, err := strconv.Atoi(ini.Unquote(v))
	return err == nil && n >= 1
}

// mergePrivate adjusts a restored private.cfg; current is nil if there is none.
func mergePrivate(restored, current *ini.File) error {
	if current == nil || !current.HasSection(bindSection) {
		return nil
	}
	return restored.SetRawLines(bindSection, current.RawLines(bindSection))
}

// errRollback marks a failed swap that could not be undone completely.
var errRollback = errors.New("rolling back the restore failed")

// swapIn moves the current directories and configuration files aside and the
// staged ones into their place. On failure the previous state is restored.
func swapIn(root *os.Root, staging string, files []string) (err error) {
	targets := slices.Clone(restoredDirs)
	for _, name := range []string{mainConfigName, privateConfigName} {
		if slices.Contains(files, name) {
			targets = append(targets, name)
		}
	}

	type move struct{ from, to string }
	var done []move
	rename := func(from, to string) error {
		if err := root.Rename(from, to); err != nil {
			return err
		}
		done = append(done, move{from: from, to: to})
		return nil
	}
	defer func() {
		if err == nil {
			return
		}
		for _, m := range slices.Backward(done) {
			if rerr := root.Rename(m.to, m.from); rerr != nil {
				err = errors.Join(err, fmt.Errorf("%w: %w", errRollback, rerr))
			}
		}
	}()

	for _, target := range targets {
		staged := filepath.Join(staging, stagedDir, target)
		_, serr := root.Lstat(staged)
		if serr != nil && !errors.Is(serr, fs.ErrNotExist) {
			return fmt.Errorf("inspect staged %s: %w", target, serr)
		}
		hasStaged := serr == nil

		_, cerr := root.Lstat(target)
		if cerr != nil && !errors.Is(cerr, fs.ErrNotExist) {
			return fmt.Errorf("inspect %s: %w", target, cerr)
		}
		hasCurrent := cerr == nil

		if !hasStaged {
			if !hasCurrent {
				continue
			}
			// Nothing archived for an existing directory: it ends up empty.
			if err := root.Mkdir(staged, dirPerm); err != nil {
				return fmt.Errorf("prepare empty %s: %w", target, err)
			}
		}
		if hasCurrent {
			// Moving a link moves the link itself, never what it points to.
			if err := rename(target, filepath.Join(staging, replacedDir, target)); err != nil {
				return fmt.Errorf("move aside %s: %w", target, err)
			}
		}
		if err := rename(staged, target); err != nil {
			return fmt.Errorf("put %s in place: %w", target, err)
		}
	}
	return nil
}
