package newgrf

import (
	"bytes"
	"cmp"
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
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// DefaultMaxUploadBytes is the largest file accepted into the library.
const DefaultMaxUploadBytes int64 = 64 << 20 // 64 MiB

// Errors returned by this package, to be matched with errors.Is.
var (
	ErrNotFound      = errors.New("newgrf not found")
	ErrInvalidName   = errors.New("invalid newgrf filename")
	ErrInvalidFile   = errors.New("invalid newgrf file")
	ErrTooLarge      = errors.New("newgrf too large")
	ErrAlreadyExists = errors.New("newgrf already exists")
)

// Limits of OpenTTD 15.3.
const (
	maxActiveGRFs = 255 // NewGRFs in one game
	maxParams     = 128 // parameters of one NewGRF
	// maxLineLen is the longest configuration line, without its newline, that
	// OpenTTD reads in one piece.
	maxLineLen = 1022
)

const (
	extGRF = ".grf"
	extTar = ".tar"

	// serverSubdir is where OpenTTD looks for NewGRFs below the directory of
	// its configuration file.
	serverSubdir = "newgrf"

	dirPerm  = 0o750
	filePerm = 0o640

	// maxNameBytes is the longest accepted filename, extension included.
	maxNameBytes = 128
)

// forbiddenNameChars cannot appear in a filename: path separators, characters
// Windows does not allow, the quote, which cannot be written to a configuration
// file, and '=', which OpenTTD writes unquoted and then misreads.
const forbiddenNameChars = `/\:*?"<>|;=`

// reservedStems are the Windows device names.
var reservedStems = []string{
	"CON", "PRN", "AUX", "NUL",
	"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
	"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
}

// Item is a NewGRF in the library.
type Item struct {
	ID          string    `json:"id"`                  // lowercase "<grfid>-<md5>"
	Filename    string    `json:"filename"`            // library file: "mygrf.grf" or "pack.tar"
	EntryPath   string    `json:"entryPath,omitempty"` // path inside the archive, else Filename
	GRFID       string    `json:"grfid"`               // 8 uppercase hex characters
	MD5         string    `json:"md5"`                 // 32 uppercase hex characters
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Version     uint8     `json:"version"`
	SizeBytes   int64     `json:"sizeBytes"`  // size of the NewGRF itself, not of its archive
	UploadedAt  time.Time `json:"uploadedAt"` // UTC
}

// ActiveEntry is a NewGRF in use by a server, one line of the [newgrf] section.
type ActiveEntry struct {
	GRFID    string   `json:"grfid"`
	MD5      string   `json:"md5"`
	Filename string   `json:"filename"`
	Params   []uint32 `json:"params"` // never null in JSON
}

// MarshalJSON writes missing parameters as an empty list.
func (e ActiveEntry) MarshalJSON() ([]byte, error) {
	type plain ActiveEntry
	if e.Params == nil {
		e.Params = []uint32{}
	}
	return json.Marshal(plain(e))
}

// Store is the NewGRF library in one directory. It is safe for concurrent use.
// All access to the directory goes through an os.Root, and symbolic links in it
// are ignored.
type Store struct {
	dir       string
	root      *os.Root
	maxUpload int64

	mu    sync.Mutex // serialises changes and guards cache
	cache map[string]cachedFile

	// link creates a hard link; tests replace it to cover filesystems without.
	link func(oldPath, newPath string) error
}

// cachedFile remembers the content of a library file, so that unchanged files
// are not hashed again.
type cachedFile struct {
	info  fs.FileInfo
	items []Item // empty for a file without usable content
}

// NewStore opens the library in dir, creating the directory if needed. Close
// releases it.
func NewStore(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("new newgrf store: directory is empty")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("new newgrf store: resolve %s: %w", dir, err)
	}
	if err := os.MkdirAll(abs, dirPerm); err != nil {
		return nil, fmt.Errorf("new newgrf store: create directory: %w", err)
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, fmt.Errorf("new newgrf store: open directory: %w", err)
	}
	return &Store{
		dir:       abs,
		root:      root,
		maxUpload: DefaultMaxUploadBytes,
		cache:     map[string]cachedFile{},
		link:      os.Link,
	}, nil
}

// Close releases the library directory. The Store cannot be used afterwards.
func (s *Store) Close() error {
	if err := s.root.Close(); err != nil {
		return fmt.Errorf("close newgrf store: %w", err)
	}
	return nil
}

// normalizeName validates a library filename and returns it with a lowercase
// extension, along with that extension.
func normalizeName(name string) (normalized, ext string, err error) {
	invalid := func(reason string) (string, string, error) {
		return "", "", fmt.Errorf("%w: %q %s", ErrInvalidName, name, reason)
	}
	switch {
	case len(name) > maxNameBytes:
		return invalid(fmt.Sprintf("is longer than %d bytes", maxNameBytes))
	case !utf8.ValidString(name):
		return invalid("is not valid UTF-8")
	case strings.ContainsFunc(name, isUnprintable):
		return invalid("contains an unprintable character")
	case strings.ContainsAny(name, forbiddenNameChars):
		return invalid("contains one of " + forbiddenNameChars)
	case strings.TrimSpace(name) != name:
		return invalid("has leading or trailing whitespace")
	case strings.HasPrefix(name, "."):
		return invalid("starts with a dot")
	}
	ext = strings.ToLower(extensionOf(name))
	if ext != extGRF && ext != extTar {
		return invalid("does not end in " + extGRF + " or " + extTar)
	}
	stem := name[:len(name)-len(ext)]
	if stem == "" {
		return invalid("has no name")
	}
	// Windows ignores trailing dots and spaces when matching device names.
	device := strings.TrimRight(stem, " .")
	if slices.ContainsFunc(reservedStems, func(r string) bool { return strings.EqualFold(r, device) }) {
		return invalid("is a reserved device name")
	}
	return stem + ext, ext, nil
}

// extensionOf returns the extension of a slash separated path, dot included.
func extensionOf(name string) string { return path.Ext(name) }

// List returns the NewGRFs of the library, sorted by name and then GRF ID. A
// NewGRF stored more than once is listed once, preferably as a plain file.
// Files without a valid NewGRF are left out. The result is never nil.
func (s *Store) List() ([]Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.scan()
	if err != nil {
		return nil, fmt.Errorf("list newgrfs: %w", err)
	}
	return items, nil
}

// scan reads the library. The caller holds s.mu.
func (s *Store) scan() ([]Item, error) {
	dir, err := s.root.Open(".")
	if err != nil {
		return nil, fmt.Errorf("open library: %w", err)
	}
	defer dir.Close() // read only: a close error cannot lose data
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, fmt.Errorf("read library: %w", err)
	}
	// Plain files first, so that they win over copies inside archives.
	slices.SortFunc(entries, func(a, b fs.DirEntry) int {
		isTar := func(e fs.DirEntry) int {
			if strings.EqualFold(extensionOf(e.Name()), extTar) {
				return 1
			}
			return 0
		}
		return cmp.Or(isTar(a)-isTar(b), strings.Compare(a.Name(), b.Name()))
	})

	items := []Item{}
	listed := map[string]bool{}
	present := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		if _, _, err := normalizeName(name); err != nil || !entry.Type().IsRegular() {
			continue
		}
		found, err := s.load(name)
		if err != nil {
			return nil, err
		}
		present[name] = true
		for _, item := range found {
			if !listed[item.ID] {
				listed[item.ID] = true
				items = append(items, item)
			}
		}
	}
	for name := range s.cache {
		if !present[name] {
			delete(s.cache, name)
		}
	}
	slices.SortFunc(items, func(a, b Item) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.GRFID, b.GRFID), strings.Compare(a.ID, b.ID))
	})
	return items, nil
}

// load returns the NewGRFs in a library file, from the cache if the file is
// unchanged. A file that vanished or has no usable content yields none. The
// caller holds s.mu.
func (s *Store) load(name string) ([]Item, error) {
	info, err := s.root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect %s: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return nil, nil
	}
	if c, ok := s.cache[name]; ok && c.info.Size() == info.Size() &&
		c.info.ModTime().Equal(info.ModTime()) && os.SameFile(c.info, info) {
		return c.items, nil
	}
	items, err := s.inspectFile(name, name)
	switch {
	case errors.Is(err, ErrInvalidFile), errors.Is(err, ErrTooLarge):
		items = nil
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}
	s.cache[name] = cachedFile{info: info, items: items}
	return items, nil
}

// inspectFile parses the library file stored as file, which is or will be
// called name.
func (s *Store) inspectFile(file, name string) ([]Item, error) {
	f, err := s.root.Open(file)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	defer f.Close() // read only: a close error cannot lose data
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrInvalidFile, name)
	}
	if info.Size() > s.maxUpload {
		return nil, fmt.Errorf("%w: limit is %d bytes", ErrTooLarge, s.maxUpload)
	}

	var found []ArchiveEntry
	if strings.EqualFold(extensionOf(name), extTar) {
		found, err = ParseArchive(f, info.Size())
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", name, err)
		}
	} else {
		data, err := io.ReadAll(io.LimitReader(f, info.Size()))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		parsed, err := Parse(data)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", name, err)
		}
		found = []ArchiveEntry{{Path: name, SizeBytes: int64(len(data)), Info: parsed}}
	}

	items := make([]Item, 0, len(found))
	seen := map[string]bool{}
	for _, e := range found {
		item := Item{
			ID:          strings.ToLower(e.Info.GRFID + "-" + e.Info.MD5),
			Filename:    name,
			EntryPath:   e.Path,
			GRFID:       e.Info.GRFID,
			MD5:         e.Info.MD5,
			Name:        cmp.Or(e.Info.Name, path.Base(e.Path)),
			Description: e.Info.Description,
			Version:     e.Info.Version,
			SizeBytes:   e.SizeBytes,
			UploadedAt:  info.ModTime().UTC(),
		}
		if !seen[item.ID] {
			seen[item.ID] = true
			items = append(items, item)
		}
	}
	return items, nil
}

// Upload adds the content of r to the library as a ".grf" file or ".tar"
// archive, depending on the extension of filename, which is lowercased. It
// returns the NewGRFs in the file, in the order they are stored.
//
// Without overwrite an existing file is left alone and ErrAlreadyExists
// returned; a file whose name differs from an existing one only in case is
// refused either way, as OpenTTD could not tell two such archives apart. Errors
// of r are passed on wrapped. On failure nothing is left behind.
func (s *Store) Upload(filename string, r io.Reader, overwrite bool) (items []Item, err error) {
	name, _, err := normalizeName(filename)
	if err != nil {
		return nil, fmt.Errorf("upload newgrf: %w", err)
	}

	// The leading dot and the extension keep the temp file out of every listing.
	tmp := ".upload-" + rand.Text() + ".tmp"
	published := false
	defer func() {
		if published {
			return
		}
		if rerr := s.root.Remove(tmp); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove temp file: %w", rerr))
		}
	}()

	written, err := writeNew(s.root, tmp, io.LimitReader(r, s.maxUpload+1))
	if err != nil {
		return nil, fmt.Errorf("upload %s: %w", name, err)
	}
	if written > s.maxUpload {
		return nil, fmt.Errorf("upload %s: %w: limit is %d bytes", name, ErrTooLarge, s.maxUpload)
	}
	items, err = s.inspectFile(tmp, name)
	if err != nil {
		return nil, fmt.Errorf("upload %s: %w", name, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.commit(tmp, name, overwrite); err != nil {
		return nil, fmt.Errorf("upload %s: %w", name, err)
	}
	published = true
	delete(s.cache, name)
	return items, nil
}

// commit gives the temp file tmp its final name. The caller holds s.mu.
func (s *Store) commit(tmp, name string, overwrite bool) error {
	dir, err := s.root.Open(".")
	if err != nil {
		return fmt.Errorf("open library: %w", err)
	}
	defer dir.Close() // read only: a close error cannot lose data
	existing, err := dir.Readdirnames(-1)
	if err != nil {
		return fmt.Errorf("read library: %w", err)
	}
	for _, other := range existing {
		if other != name && strings.EqualFold(other, name) {
			return fmt.Errorf("%w: %s differs only in case", ErrAlreadyExists, other)
		}
	}

	if overwrite {
		info, err := s.root.Lstat(name)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("inspect destination: %w", err)
		}
		if err == nil && info.IsDir() {
			return fmt.Errorf("%w: %s is a directory", ErrAlreadyExists, name)
		}
		// A link at the destination is itself replaced, not followed.
		if err := s.root.Rename(tmp, name); err != nil {
			return fmt.Errorf("replace destination: %w", err)
		}
		return nil
	}

	// Unlike rename, creating a hard link fails if the destination exists.
	linkErr := s.root.Link(tmp, name)
	if errors.Is(linkErr, fs.ErrExist) {
		return fmt.Errorf("%w: %s", ErrAlreadyExists, name)
	}
	if linkErr == nil {
		if err := s.root.Remove(tmp); err != nil {
			return errors.Join(fmt.Errorf("remove temp file: %w", err), s.root.Remove(name))
		}
		return nil
	}
	// No hard links here: claim the name exclusively, then rename over it.
	placeholder, err := s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, filePerm)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%w: %s", ErrAlreadyExists, name)
	}
	if err != nil {
		return fmt.Errorf("claim destination: %w (after failed link: %w)", err, linkErr)
	}
	err = placeholder.Close()
	if err == nil {
		err = s.root.Rename(tmp, name)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("publish: %w", err), s.root.Remove(name))
	}
	return nil
}

// writeNew creates the file name below root with the content of r and syncs it
// to disk. The caller removes the file if an error is returned.
func writeNew(root *os.Root, name string, r io.Reader) (written int64, err error) {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, fmt.Errorf("create temp file: %w", err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("close temp file: %w", cerr))
		}
	}()
	written, err = io.Copy(f, r)
	if err != nil {
		return written, fmt.Errorf("write temp file: %w", err)
	}
	// Set explicitly: the mode passed to OpenFile is subject to the umask.
	if err := f.Chmod(filePerm); err != nil {
		return written, fmt.Errorf("set permissions: %w", err)
	}
	if err := f.Sync(); err != nil {
		return written, fmt.Errorf("sync temp file: %w", err)
	}
	return written, nil
}

// DeleteFile removes a ".grf" file or ".tar" archive, with all NewGRFs in it,
// from the library. Copies already synced to servers are not affected.
func (s *Store) DeleteFile(filename string) error {
	if _, _, err := normalizeName(filename); err != nil {
		return fmt.Errorf("delete newgrf: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	info, err := s.root.Lstat(filename)
	if err == nil && !info.Mode().IsRegular() {
		err = fs.ErrNotExist
	}
	if err == nil {
		err = s.root.Remove(filename)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("delete newgrf: %w: %s", ErrNotFound, filename)
	}
	if err != nil {
		return fmt.Errorf("delete %s: %w", filename, err)
	}
	delete(s.cache, filename)
	return nil
}

// SyncToServer makes <serverDir>/newgrf/ hold exactly the library files needed
// by entries, as hard links where possible and copies otherwise, and returns
// the lines of the [newgrf] section of openttd.cfg for entries, in order. The
// lines are never nil. Entries are identified by GRFID and MD5 alone; their
// Filename is ignored. Subdirectories of <serverDir>/newgrf/ are left alone.
//
// An entry that is not in the library yields ErrNotFound, a GRF ID used twice
// ErrAlreadyExists, a malformed GRFID or MD5 ErrInvalidName, and more entries or
// parameters than OpenTTD can load ErrTooLarge. Nothing is changed in those
// cases.
func (s *Store) SyncToServer(serverDir string, entries []ActiveEntry) ([]string, error) {
	if serverDir == "" {
		return nil, errors.New("sync newgrfs: server directory is empty")
	}
	if err := validateEntries(entries); err != nil {
		return nil, fmt.Errorf("sync newgrfs: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	lines, files, err := s.plan(entries)
	if err != nil {
		return nil, fmt.Errorf("sync newgrfs: %w", err)
	}
	if err := s.mirror(serverDir, files); err != nil {
		return nil, fmt.Errorf("sync newgrfs to %s: %w", serverDir, err)
	}
	return lines, nil
}

// validateEntries checks what can be checked without the library.
func validateEntries(entries []ActiveEntry) error {
	if len(entries) > maxActiveGRFs {
		return fmt.Errorf("%w: %d NewGRFs, at most %d can be active", ErrTooLarge, len(entries), maxActiveGRFs)
	}
	used := map[string]bool{}
	for _, e := range entries {
		if !isHex(e.GRFID, 8) || !isHex(e.MD5, 32) {
			return fmt.Errorf("%w: GRF ID %q with checksum %q is malformed", ErrInvalidName, e.GRFID, e.MD5)
		}
		if len(e.Params) > maxParams {
			return fmt.Errorf("%w: %s has %d parameters, at most %d are possible", ErrTooLarge, e.GRFID, len(e.Params), maxParams)
		}
		id := strings.ToUpper(e.GRFID)
		if used[id] {
			return fmt.Errorf("%w: GRF ID %s is active twice", ErrAlreadyExists, id)
		}
		used[id] = true
	}
	return nil
}

// plan resolves entries to their configuration lines and the library files they
// need. The caller holds s.mu.
func (s *Store) plan(entries []ActiveEntry) (lines, files []string, err error) {
	items, err := s.scan()
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]Item, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}

	lines = []string{}
	for _, e := range entries {
		item, ok := byID[strings.ToLower(e.GRFID+"-"+e.MD5)]
		if !ok {
			return nil, nil, fmt.Errorf("%w: %s with checksum %s", ErrNotFound, e.GRFID, e.MD5)
		}
		line := configLine(item, e.Params)
		if len(line) > maxLineLen {
			return nil, nil, fmt.Errorf("%w: parameters of %s make a configuration line of %d bytes, OpenTTD reads %d",
				ErrTooLarge, item.GRFID, len(line), maxLineLen)
		}
		lines = append(lines, line)
		if !slices.Contains(files, item.Filename) {
			files = append(files, item.Filename)
		}
	}
	return lines, files, nil
}

// configLine formats a line of the [newgrf] section the way OpenTTD 15.3 writes
// it. A NewGRF in an archive is known as "<archive>/<path>", in lowercase.
func configLine(item Item, params []uint32) string {
	file := item.Filename
	if strings.EqualFold(extensionOf(file), extTar) {
		file = lowerASCII(file + "/" + item.EntryPath)
	}
	key := item.GRFID + "|" + item.MD5 + "|" + file
	// Unquoted, a key ends at the first blank. Names with other separators are
	// not accepted into the library.
	if strings.Contains(key, " ") {
		key = `"` + key + `"`
	}
	var b strings.Builder
	b.WriteString(key)
	b.WriteString(" =")
	for _, p := range params {
		b.WriteByte(' ')
		b.WriteString(strconv.FormatUint(uint64(p), 10))
	}
	return b.String()
}

// mirror makes the NewGRF directory of a server hold exactly the named library
// files. The caller holds s.mu.
func (s *Store) mirror(serverDir string, files []string) (err error) {
	abs, err := filepath.Abs(serverDir)
	if err != nil {
		return fmt.Errorf("resolve server directory: %w", err)
	}
	if err := os.MkdirAll(abs, dirPerm); err != nil {
		return fmt.Errorf("create server directory: %w", err)
	}
	server, err := os.OpenRoot(abs)
	if err != nil {
		return fmt.Errorf("open server directory: %w", err)
	}
	defer server.Close() // read only: a close error cannot lose data

	if err := server.Mkdir(serverSubdir, dirPerm); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("create %s directory: %w", serverSubdir, err)
	}
	info, err := server.Lstat(serverSubdir)
	if err != nil {
		return fmt.Errorf("inspect %s directory: %w", serverSubdir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is a link or not a directory", serverSubdir)
	}
	target, err := server.OpenRoot(serverSubdir)
	if err != nil {
		return fmt.Errorf("open %s directory: %w", serverSubdir, err)
	}
	defer target.Close() // read only: a close error cannot lose data

	// Removing "stale" files from the library itself would destroy it.
	own, err := s.root.Stat(".")
	if err != nil {
		return fmt.Errorf("inspect library: %w", err)
	}
	theirs, err := target.Stat(".")
	if err != nil {
		return fmt.Errorf("inspect %s directory: %w", serverSubdir, err)
	}
	if os.SameFile(own, theirs) {
		return errors.New("the server NewGRF directory is the library itself")
	}

	// Other spellings of a needed name go first: on a case insensitive
	// filesystem they would otherwise be mistaken for it afterwards.
	err = removeFiles(target, func(name string) bool {
		return !slices.Contains(files, name) &&
			slices.ContainsFunc(files, func(f string) bool { return strings.EqualFold(f, name) })
	})
	if err != nil {
		return err
	}
	for _, name := range files {
		if err := s.place(target, filepath.Join(abs, serverSubdir), name); err != nil {
			return fmt.Errorf("provide %s: %w", name, err)
		}
	}
	return removeFiles(target, func(name string) bool { return !slices.Contains(files, name) })
}

// removeFiles removes everything but directories that is stale.
func removeFiles(root *os.Root, stale func(name string) bool) error {
	dir, err := root.Open(".")
	if err != nil {
		return fmt.Errorf("open %s directory: %w", serverSubdir, err)
	}
	defer dir.Close() // read only: a close error cannot lose data
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return fmt.Errorf("read %s directory: %w", serverSubdir, err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !stale(entry.Name()) {
			continue
		}
		if err := root.Remove(entry.Name()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove stale file %s: %w", entry.Name(), err)
		}
	}
	return nil
}

// place atomically puts the library file name into target, whose path is
// targetDir.
func (s *Store) place(target *os.Root, targetDir, name string) (err error) {
	source, err := s.root.Lstat(name)
	if err != nil {
		return fmt.Errorf("inspect library file: %w", err)
	}
	if !source.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is not a regular file", ErrNotFound, name)
	}
	if current, err := target.Lstat(name); err == nil && os.SameFile(source, current) {
		return nil // already linked
	}

	tmp := ".sync-" + rand.Text() + ".tmp"
	placed := false
	defer func() {
		if placed {
			return
		}
		if rerr := target.Remove(tmp); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove temp file: %w", rerr))
		}
	}()

	// A hard link crosses the two roots, so verify that it arrived where
	// expected; copy if it did not or links are not possible.
	linked := false
	if s.link(filepath.Join(s.dir, name), filepath.Join(targetDir, tmp)) == nil {
		info, err := target.Lstat(tmp)
		linked = err == nil && info.Mode().IsRegular() && os.SameFile(source, info)
	}
	if !linked {
		if err := s.copyTo(target, tmp, name); err != nil {
			return err
		}
	}
	if err := target.Rename(tmp, name); err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	placed = true
	return nil
}

// copyTo copies the library file name to the file tmp in target.
func (s *Store) copyTo(target *os.Root, tmp, name string) error {
	if err := target.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove temp file: %w", err)
	}
	f, err := s.root.Open(name)
	if err != nil {
		return fmt.Errorf("open library file: %w", err)
	}
	defer f.Close() // read only: a close error cannot lose data
	if _, err := writeNew(target, tmp, f); err != nil {
		return err
	}
	return nil
}

// ParseConfigLines reads the lines of the [newgrf] section of openttd.cfg the
// way OpenTTD does. GRFID and MD5 are uppercased and left empty if a line does
// not carry them; Filename is the file as configured. Blank and comment lines
// are skipped, and parameters OpenTTD cannot read are dropped. The result is
// never nil.
func (s *Store) ParseConfigLines(lines []string) []ActiveEntry {
	const blank = " \t\r\n\v\f"
	const separators = "= \t"

	entries := []ActiveEntry{}
	for _, line := range lines {
		line = strings.Trim(line, blank)
		if line == "" || strings.ContainsRune("#;[", rune(line[0])) {
			continue
		}
		var key, value string
		if quoted, ok := strings.CutPrefix(line, `"`); ok {
			key, value, _ = strings.Cut(quoted, `"`)
		} else if end := strings.IndexAny(line, separators); end >= 0 {
			key, value = line[:end], line[end:]
		} else {
			key = line
		}
		value = strings.TrimLeft(value, separators)
		if rest, ok := strings.CutPrefix(value, `"`); ok {
			value = strings.TrimSuffix(rest, `"`)
		}

		entry := ActiveEntry{Params: parseParams(value)}
		if id, rest, ok := strings.Cut(key, "|"); ok && isHex(id, 8) {
			entry.GRFID, key = strings.ToUpper(id), rest
			if sum, rest, ok := strings.Cut(key, "|"); ok && isHex(sum, 32) {
				entry.MD5, key = strings.ToUpper(sum), rest
			}
		}
		entry.Filename = key
		if entry.GRFID == "" && entry.Filename == "" {
			continue
		}
		entries = append(entries, entry)
	}
	return entries
}

// parseParams reads numbers separated by blanks and optionally single commas. A
// malformed list yields no parameters, as in OpenTTD.
func parseParams(value string) []uint32 {
	params := []uint32{}
	rest := []byte(value)
	comma := false // whether a comma may come next
	for {
		rest = bytes.TrimLeft(rest, " \t\r\v\f")
		if len(rest) == 0 {
			break
		}
		if comma && rest[0] == ',' {
			comma, rest = false, rest[1:]
			continue
		}
		digits := len(rest) - len(bytes.TrimLeft(rest, "0123456789"))
		n, err := strconv.ParseUint(string(rest[:digits]), 10, 32)
		if err != nil {
			return []uint32{}
		}
		params = append(params, uint32(n))
		comma, rest = true, rest[digits:]
	}
	if len(params) > 0 && !comma {
		return []uint32{} // trailing comma
	}
	return params
}

func isHex(s string, length int) bool {
	return len(s) == length && strings.Trim(s, "0123456789abcdefABCDEF") == ""
}
