package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	manifestName    = "manifest.json"
	manifestVersion = 1
	secretsName     = "secrets.cfg"
	autosaveDir     = "save/autosave"
	tempPrefix      = ".tmp-"
)

// sources are the entries of a server directory that go into an archive.
var sources = []struct {
	name string
	dir  bool
}{
	{name: "openttd.cfg"},
	{name: "private.cfg"},
	{name: "save", dir: true},
	{name: "scenario", dir: true},
	{name: "newgrf", dir: true},
}

// Manifest describes the content of an archive; it is stored in it as
// manifest.json.
type Manifest struct {
	Version          int       `json:"version"`
	ServerID         string    `json:"serverId"`
	ServerName       string    `json:"serverName"`
	CreatedAt        time.Time `json:"createdAt"`
	IncludeAutosaves bool      `json:"includeAutosaves"`
	Files            []string  `json:"files"` // slash separated, without manifest.json
}

// Create archives the server directory serverDir and returns the new backup.
// With a positive keepCount the oldest backups beyond it are removed; the new
// one is never removed, and a failure to prune is only logged. A missing server
// directory yields ErrNotFound. On failure no archive is left behind.
func (s *Store) Create(ctx context.Context, serverID, serverName, serverDir string, includeAutosaves bool, keepCount int) (BackupFile, error) {
	if err := checkServerID(serverID); err != nil {
		return BackupFile{}, fmt.Errorf("create backup: %w", err)
	}
	if serverDir == "" {
		return BackupFile{}, fmt.Errorf("create backup: %w: empty server directory", ErrInvalidInput)
	}
	defer s.lockServer(serverID)()

	source, err := os.OpenRoot(serverDir)
	if errors.Is(err, fs.ErrNotExist) {
		return BackupFile{}, fmt.Errorf("create backup of %s: %w: server directory is missing: %w", serverID, ErrNotFound, err)
	}
	if err != nil {
		return BackupFile{}, fmt.Errorf("create backup of %s: open server directory: %w", serverID, err)
	}
	defer source.Close() // read only: a close error cannot lose data

	root, err := s.serverRoot(serverID, true)
	if err != nil {
		return BackupFile{}, fmt.Errorf("create backup: %w", err)
	}
	defer root.Close() // read only: a close error cannot lose data

	s.removeStaleTemps(ctx, root)

	manifest := Manifest{
		Version:          manifestVersion,
		ServerID:         serverID,
		ServerName:       serverName,
		CreatedAt:        s.now().UTC().Truncate(time.Second),
		IncludeAutosaves: includeAutosaves,
		Files:            []string{},
	}
	file, err := publish(ctx, root, source, manifest)
	if err != nil {
		return BackupFile{}, fmt.Errorf("create backup of %s: %w", serverID, err)
	}

	if keepCount > 0 {
		if err := prune(root, file.Name, keepCount); err != nil {
			s.logger.WarnContext(ctx, "pruning backups failed", "server_id", serverID, "error", err)
		}
	}
	return file, nil
}

// removeStaleTemps removes temp files left behind by an interrupted Create. The
// caller holds the server lock, so none of them is in use.
func (s *Store) removeStaleTemps(ctx context.Context, root *os.Root) {
	entries, err := readDir(root, ".")
	if err != nil {
		s.logger.WarnContext(ctx, "looking for stale backup temp files failed", "error", err)
		return
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), tempPrefix) {
			continue
		}
		if err := root.Remove(entry.Name()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			s.logger.WarnContext(ctx, "removing stale backup temp file failed", "file", entry.Name(), "error", err)
		}
	}
}

// publish writes the archive to a temp file in root and renames it to a name
// that is not taken yet.
func publish(ctx context.Context, root, source *os.Root, manifest Manifest) (file BackupFile, err error) {
	tmp := tempPrefix + rand.Text()
	published := false
	defer func() {
		if published {
			return
		}
		if rerr := root.Remove(tmp); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove temp file: %w", rerr))
		}
	}()

	size, err := writeTemp(ctx, root, tmp, source, manifest)
	if err != nil {
		return BackupFile{}, err
	}
	name, err := freeName(root, manifest.CreatedAt)
	if err != nil {
		return BackupFile{}, err
	}
	if err := root.Rename(tmp, name); err != nil {
		return BackupFile{}, fmt.Errorf("publish %s: %w", name, err)
	}
	published = true
	if err := syncRoot(root); err != nil {
		return BackupFile{}, fmt.Errorf("publish %s: sync directory: %w", name, err)
	}
	return BackupFile{Name: name, SizeBytes: size, CreatedAt: manifest.CreatedAt}, nil
}

// writeTemp writes the archive to the new file tmp, syncs it and returns its
// size.
func writeTemp(ctx context.Context, root *os.Root, tmp string, source *os.Root, manifest Manifest) (size int64, err error) {
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, filePerm)
	if err != nil {
		return 0, fmt.Errorf("create temp file: %w", err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("close temp file: %w", cerr))
		}
	}()

	if err := writeArchive(ctx, f, source, manifest); err != nil {
		return 0, err
	}
	if err := f.Sync(); err != nil {
		return 0, fmt.Errorf("sync temp file: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		return 0, fmt.Errorf("stat temp file: %w", err)
	}
	return info.Size(), nil
}

// archiver adds the files of a server directory to a tar stream.
type archiver struct {
	tw       *tar.Writer
	source   *os.Root
	secrets  fs.FileInfo // secrets.cfg of the server, nil if absent
	manifest Manifest
}

// writeArchive writes a .tar.gz to w. The manifest comes last, so that it lists
// exactly the files that made it in: files can vanish while a server runs.
func writeArchive(ctx context.Context, w io.Writer, source *os.Root, manifest Manifest) error {
	gz := gzip.NewWriter(w)
	a := &archiver{tw: tar.NewWriter(gz), source: source, manifest: manifest}

	secrets, err := source.Lstat(secretsName)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("inspect %s: %w", secretsName, err)
	}
	if err == nil {
		a.secrets = secrets
	}

	for _, src := range sources {
		if err := a.add(ctx, src.name, src.dir); err != nil {
			return err
		}
	}
	if err := a.addManifest(); err != nil {
		return err
	}
	if err := a.tw.Close(); err != nil {
		return fmt.Errorf("finish tar stream: %w", err)
	}
	if err := gz.Close(); err != nil {
		return fmt.Errorf("finish gzip stream: %w", err)
	}
	return nil
}

// excluded reports whether a file or directory of this base name never goes into
// an archive: anything named after secrets.cfg, including copies and the temp
// files written while it is replaced, and temp files in general.
func excluded(base string) bool {
	lower := strings.ToLower(base)
	switch {
	case strings.Contains(lower, secretsName):
		return true
	case strings.HasPrefix(lower, ".") && strings.Contains(lower, ".tmp-"):
		return true
	case strings.HasPrefix(lower, ".upload-") && strings.HasSuffix(lower, ".tmp"):
		return true
	}
	return false
}

// add archives the entry at the slash separated path name. Missing entries,
// links, special files and entries of another type than wanted are skipped.
func (a *archiver) add(ctx context.Context, name string, wantDir bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if excluded(path.Base(name)) {
		return nil
	}
	info, err := a.source.Lstat(filepath.FromSlash(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect %s: %w", name, err)
	}
	switch {
	case wantDir && info.IsDir():
		return a.addDir(ctx, name)
	case !wantDir && info.Mode().IsRegular():
		return a.addFile(ctx, name, info)
	}
	return nil
}

func (a *archiver) addDir(ctx context.Context, dir string) error {
	if !a.manifest.IncludeAutosaves && strings.EqualFold(dir, autosaveDir) {
		return nil
	}
	entries, err := readDir(a.source, filepath.FromSlash(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", dir, err)
	}
	for _, entry := range entries {
		if !entry.IsDir() && !entry.Type().IsRegular() {
			continue
		}
		if err := a.add(ctx, path.Join(dir, entry.Name()), entry.IsDir()); err != nil {
			return err
		}
	}
	return nil
}

// addFile archives one regular file, which was inspected as before.
func (a *archiver) addFile(ctx context.Context, name string, before fs.FileInfo) error {
	f, err := a.source.Open(filepath.FromSlash(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil // removed meanwhile, as autosave rotation does
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", name, err)
	}
	defer f.Close() // read only: a close error cannot lose data

	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat %s: %w", name, err)
	}
	// A link or another file swapped in after the inspection is skipped, and so
	// is secrets.cfg under another name.
	if !info.Mode().IsRegular() || !os.SameFile(before, info) ||
		(a.secrets != nil && os.SameFile(a.secrets, info)) {
		return nil
	}
	if err := a.tw.WriteHeader(header(name, info.Size(), info.ModTime())); err != nil {
		return fmt.Errorf("archive %s: %w", name, err)
	}
	// Exactly the announced size: a file that grows meanwhile is cut off there,
	// one that shrinks fails the backup.
	if _, err := io.CopyN(a.tw, contextReader{ctx: ctx, r: f}, info.Size()); err != nil {
		return fmt.Errorf("archive %s: %w", name, err)
	}
	a.manifest.Files = append(a.manifest.Files, name)
	return nil
}

func (a *archiver) addManifest() error {
	data, err := json.MarshalIndent(a.manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encode manifest: %w", err)
	}
	if err := a.tw.WriteHeader(header(manifestName, int64(len(data)), a.manifest.CreatedAt)); err != nil {
		return fmt.Errorf("archive manifest: %w", err)
	}
	if _, err := a.tw.Write(data); err != nil {
		return fmt.Errorf("archive manifest: %w", err)
	}
	return nil
}

func header(name string, size int64, modTime time.Time) *tar.Header {
	return &tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: 0o640, ModTime: modTime.UTC()}
}

// contextReader stops a long copy when its context is cancelled.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// readDir returns the entries of a directory below root, sorted by name.
func readDir(root *os.Root, dir string) ([]fs.DirEntry, error) {
	d, err := root.Open(dir)
	if err != nil {
		return nil, err
	}
	defer d.Close() // read only: a close error cannot lose data
	entries, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, nil
}
