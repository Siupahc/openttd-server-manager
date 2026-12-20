// Package saves manages the savegames and scenarios of one OpenTTD server
// directory: manual saves in save/, autosaves in save/autosave/ and scenarios
// in scenario/.
//
// Files are identified by a canonical path: "name.sav", "autosave/name.sav" or
// "scenario/name.scn". Symbolic links below the server directory are never
// followed, and all file access goes through an os.Root so that a link swapped
// in concurrently cannot lead outside of it.
package saves

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Kind classifies a savegame file by the directory it lives in.
type Kind string

// The kinds of savegame files.
const (
	KindManual   Kind = "manual"
	KindAutosave Kind = "autosave"
	KindScenario Kind = "scenario"
)

// DefaultMaxUploadBytes is the upload size limit used when none is configured.
// It leaves room for the large maps of JGRPP, which stay big even compressed.
const DefaultMaxUploadBytes int64 = 256 << 20 // 256 MiB

// The savegame flavors, i.e. the OpenTTD variant that wrote a file.
const (
	FlavorVanilla = "vanilla"
	FlavorJGRPP   = "jgrpp"
)

// SaveFile describes a savegame or scenario.
type SaveFile struct {
	Path       string    `json:"path"`             // canonical ID: "foo.sav", "autosave/auto1.sav", "scenario/europe.scn"
	Name       string    `json:"name"`             // base filename: "foo.sav"
	Kind       Kind      `json:"kind"`             // "manual" | "autosave" | "scenario"
	SizeBytes  int64     `json:"sizeBytes"`        // file size
	ModifiedAt time.Time `json:"modifiedAt"`       // UTC
	Flavor     string    `json:"flavor,omitempty"` // "vanilla" | "jgrpp", empty if the header is unreadable
}

// Errors returned by this package, to be matched with errors.Is.
var (
	ErrNotFound      = errors.New("savegame not found")
	ErrInvalidName   = errors.New("invalid savegame name")
	ErrInvalidFile   = errors.New("invalid savegame file")
	ErrTooLarge      = errors.New("savegame file too large")
	ErrAlreadyExists = errors.New("savegame already exists")
)

const (
	dirPerm  = 0o750
	filePerm = 0o640

	// headerLen is the size of the savegame header: the compression magic
	// followed by the format version.
	headerLen = 8
)

// magics are the compression tags a savegame or scenario starts with: zlib,
// lzma, lzo, uncompressed and zstd (JGRPP only).
var magics = [][]byte{[]byte("OTTZ"), []byte("OTTX"), []byte("OTTD"), []byte("OTTN"), []byte("OTTS")}

// zstdMagic is the compression tag only JGRPP writes.
var zstdMagic = []byte("OTTS")

// saveVersionExt is set in the savegame version of every JGRPP savegame
// (SAVEGAME_VERSION_EXT in its saveload code).
const saveVersionExt = 0x8000

// DetectHeaderFlavor tells which OpenTTD variant wrote a savegame from its
// first bytes: the compression magic followed by the big endian savegame
// version. It returns "" if header is too short or no savegame header.
func DetectHeaderFlavor(header []byte) string {
	if len(header) < 6 {
		return ""
	}
	if bytes.HasPrefix(header, zstdMagic) {
		return FlavorJGRPP
	}
	if !slices.ContainsFunc(magics, func(m []byte) bool { return bytes.HasPrefix(header, m) }) {
		return ""
	}
	if binary.BigEndian.Uint16(header[4:6])&saveVersionExt != 0 {
		return FlavorJGRPP
	}
	return FlavorVanilla
}

// kinds lists every kind with its directory, relative to the server directory,
// the prefix of its canonical paths and its file extension.
var kinds = []layout{
	{kind: KindManual, dir: "save", prefix: "", ext: extSave},
	{kind: KindAutosave, dir: "save/autosave", prefix: "autosave/", ext: extSave},
	{kind: KindScenario, dir: "scenario", prefix: "scenario/", ext: extScenario},
}

type layout struct {
	kind   Kind
	dir    string // slash separated
	prefix string
	ext    string
}

func layoutOf(kind Kind) layout {
	return kinds[slices.IndexFunc(kinds, func(l layout) bool { return l.kind == kind })]
}

// location is a parsed and validated canonical path.
type location struct {
	layout
	name string
}

func (l location) path() string { return l.prefix + l.name }

// rel is the file path relative to the server directory.
func (l location) rel() string { return filepath.Join(filepath.FromSlash(l.dir), l.name) }

func (l location) saveFile(info fs.FileInfo, flavor string) SaveFile {
	return SaveFile{
		Path:       l.path(),
		Name:       l.name,
		Kind:       l.kind,
		SizeBytes:  info.Size(),
		ModifiedAt: info.ModTime().UTC(),
		Flavor:     flavor,
	}
}

// fileFlavor detects the flavor of the file at loc from its header. It is best
// effort: a file that is missing, unreadable or too short has no flavor, so
// that a single corrupt file never breaks a listing. The file is closed again
// before returning.
func fileFlavor(root *os.Root, loc location) string {
	f, err := root.Open(loc.rel())
	if err != nil {
		return ""
	}
	defer f.Close() // read only: a close error cannot lose data
	return readFlavor(f)
}

// readFlavor detects the flavor from the header of f without moving its offset.
func readFlavor(f *os.File) string {
	header := make([]byte, headerLen)
	n, err := f.ReadAt(header, 0)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return ""
	}
	return DetectHeaderFlavor(header[:n])
}

// parsePath accepts exactly the three canonical path shapes.
func parsePath(canonicalPath string) (location, error) {
	kind, name := KindManual, canonicalPath
	if dir, rest, found := strings.Cut(canonicalPath, "/"); found {
		switch dir {
		case "autosave":
			kind = KindAutosave
		case "scenario":
			kind = KindScenario
		default:
			return location{}, fmt.Errorf("%w: %q is not a savegame path", ErrInvalidName, canonicalPath)
		}
		name = rest
	}
	loc := location{layout: layoutOf(kind), name: name}
	// Rejects any further separator in name.
	if err := ValidateFilename(name, loc.ext); err != nil {
		return location{}, err
	}
	return loc, nil
}

// Store gives access to the savegames of one server directory. It is safe for
// concurrent use.
type Store struct {
	dir       string
	maxUpload int64

	mu sync.Mutex // serialises changes to existing names

	// link creates a hard link; tests replace it to cover filesystems without.
	link func(root *os.Root, oldName, newName string) error
}

// NewStore returns a Store for serverDir, which does not need to exist yet. A
// maxUploadBytes of zero or less selects DefaultMaxUploadBytes.
func NewStore(serverDir string, maxUploadBytes int64) (*Store, error) {
	if serverDir == "" {
		return nil, errors.New("new save store: server directory is empty")
	}
	abs, err := filepath.Abs(serverDir)
	if err != nil {
		return nil, fmt.Errorf("new save store: resolve %s: %w", serverDir, err)
	}
	if maxUploadBytes <= 0 {
		maxUploadBytes = DefaultMaxUploadBytes
	}
	// Leave room to read one byte past the limit.
	maxUploadBytes = min(maxUploadBytes, math.MaxInt64-1)
	return &Store{dir: abs, maxUpload: maxUploadBytes, link: (*os.Root).Link}, nil
}

// Resolve validates a canonical path and returns the absolute filesystem path,
// kind and filename it stands for. The file does not need to exist, but if it or
// one of its directories does, it must not be a symbolic link or otherwise of
// the wrong type; that is reported as ErrNotFound.
func (s *Store) Resolve(canonicalPath string) (absPath string, kind Kind, name string, err error) {
	loc, err := parsePath(canonicalPath)
	if err != nil {
		return "", "", "", err
	}
	absPath, err = s.absPath(loc)
	if err != nil {
		return "", "", "", err
	}

	root, err := os.OpenRoot(s.dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return absPath, loc.kind, loc.name, nil
	case err != nil:
		return "", "", "", fmt.Errorf("resolve %s: %w", canonicalPath, err)
	}
	defer root.Close() // read only: a close error cannot lose data

	if _, err := inspect(root, loc); err != nil {
		return "", "", "", fmt.Errorf("resolve %s: %w", canonicalPath, err)
	}
	return absPath, loc.kind, loc.name, nil
}

// absPath builds the absolute path of loc and verifies that it is a direct child
// of the directory of its kind.
func (s *Store) absPath(loc location) (string, error) {
	base := filepath.Join(s.dir, filepath.FromSlash(loc.dir))
	abs := filepath.Join(s.dir, loc.rel())
	if rel, err := filepath.Rel(base, abs); err != nil || rel != loc.name {
		return "", fmt.Errorf("%w: %q escapes its directory", ErrInvalidName, loc.path())
	}
	return abs, nil
}

// realDir reports whether the slash separated directory dir exists below root
// with every component being an actual directory rather than a link or file. A
// missing component yields false and no error; a component of the wrong type
// yields an error matching ErrNotFound.
func realDir(root *os.Root, dir string) (bool, error) {
	var current string
	for part := range strings.SplitSeq(dir, "/") {
		current = filepath.Join(current, part)
		info, err := root.Lstat(current)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return false, nil
		case err != nil:
			return false, fmt.Errorf("inspect directory %s: %w", current, err)
		case !info.IsDir():
			return false, fmt.Errorf("%w: %s is a link or not a directory", ErrNotFound, current)
		}
	}
	return true, nil
}

// inspect returns the file information of loc. It is nil, without an error, if
// the file does not exist. Anything but a regular file in real directories
// yields an error matching ErrNotFound.
func inspect(root *os.Root, loc location) (fs.FileInfo, error) {
	ok, err := realDir(root, loc.dir)
	if !ok {
		return nil, err
	}
	info, err := root.Lstat(loc.rel())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("inspect %s: %w", loc.path(), err)
	case !info.Mode().IsRegular():
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrNotFound, loc.path())
	}
	return info, nil
}

// existing opens the server directory and verifies that the savegame behind
// canonicalPath exists. The caller closes the returned root.
func (s *Store) existing(canonicalPath string) (*os.Root, location, fs.FileInfo, error) {
	loc, err := parsePath(canonicalPath)
	if err != nil {
		return nil, location{}, nil, err
	}
	root, err := os.OpenRoot(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, location{}, nil, fmt.Errorf("%w: %s", ErrNotFound, canonicalPath)
	}
	if err != nil {
		return nil, location{}, nil, fmt.Errorf("open server directory: %w", err)
	}
	info, err := inspect(root, loc)
	if err == nil && info == nil {
		err = fmt.Errorf("%w: %s", ErrNotFound, canonicalPath)
	}
	if err != nil {
		root.Close() // read only: a close error cannot lose data
		return nil, location{}, nil, err
	}
	return root, loc, info, nil
}

// List returns all savegames and scenarios, newest first. The result is empty,
// never nil, if there are none.
func (s *Store) List() ([]SaveFile, error) {
	files := []SaveFile{}
	root, err := os.OpenRoot(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return files, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list savegames: %w", err)
	}
	defer root.Close() // read only: a close error cannot lose data

	for _, l := range kinds {
		found, err := scan(root, l)
		if err != nil {
			return nil, fmt.Errorf("list savegames: %w", err)
		}
		files = append(files, found...)
	}
	slices.SortFunc(files, func(a, b SaveFile) int {
		return cmp.Or(b.ModifiedAt.Compare(a.ModifiedAt), strings.Compare(a.Path, b.Path))
	})
	return files, nil
}

// scan returns the valid savegames of one kind, in no particular order. A
// directory that is missing, a link or not a directory has none.
func scan(root *os.Root, l layout) ([]SaveFile, error) {
	ok, err := realDir(root, l.dir)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if !ok {
		return nil, err
	}
	dir, err := root.Open(filepath.FromSlash(l.dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", l.dir, err)
	}
	defer dir.Close() // read only: a close error cannot lose data

	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", l.dir, err)
	}
	var files []SaveFile
	for _, entry := range entries {
		if !entry.Type().IsRegular() || ValidateFilename(entry.Name(), l.ext) != nil {
			continue
		}
		loc := location{layout: l, name: entry.Name()}
		info, err := root.Lstat(loc.rel())
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed meanwhile, as autosave rotation does
		}
		if err != nil {
			return nil, fmt.Errorf("inspect %s: %w", loc.path(), err)
		}
		if info.Mode().IsRegular() {
			files = append(files, loc.saveFile(info, fileFlavor(root, loc)))
		}
	}
	return files, nil
}

// Stat returns the metadata of a savegame.
func (s *Store) Stat(canonicalPath string) (SaveFile, error) {
	root, loc, info, err := s.existing(canonicalPath)
	if err != nil {
		return SaveFile{}, fmt.Errorf("stat savegame: %w", err)
	}
	defer root.Close() // read only: a close error cannot lose data
	return loc.saveFile(info, fileFlavor(root, loc)), nil
}

// desyncDumpPrefix starts the names of the command dumps JGRPP writes into the
// autosave directory when it detects a desync. They are not savegames to resume.
const desyncDumpPrefix = "dmp_cmds_"

// strayExitSave is where the manager up to 1.2.3 had the game saved before a
// stop, although it looked for it among the autosaves.
const strayExitSave = "exit.sav"

// LatestAutosave returns the most recently modified autosave, ignoring JGRPP
// desync dumps. Among autosaves with the same time the highest name wins,
// comparing numbers by value. A strayExitSave newer than all of them counts as
// the latest one. The boolean is false if there is no autosave.
func (s *Store) LatestAutosave() (SaveFile, bool, error) {
	root, err := os.OpenRoot(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return SaveFile{}, false, nil
	}
	if err != nil {
		return SaveFile{}, false, fmt.Errorf("find latest autosave: %w", err)
	}
	defer root.Close() // read only: a close error cannot lose data

	files, err := scan(root, layoutOf(KindAutosave))
	if err != nil {
		return SaveFile{}, false, fmt.Errorf("find latest autosave: %w", err)
	}
	files = slices.DeleteFunc(files, func(f SaveFile) bool {
		return strings.HasPrefix(strings.ToLower(f.Name), desyncDumpPrefix)
	})
	switch stray, err := s.Stat(strayExitSave); {
	case err == nil:
		files = append(files, stray)
	case !errors.Is(err, ErrNotFound):
		return SaveFile{}, false, fmt.Errorf("find latest autosave: %w", err)
	}
	if len(files) == 0 {
		return SaveFile{}, false, nil
	}
	latest := slices.MaxFunc(files, func(a, b SaveFile) int {
		return cmp.Or(a.ModifiedAt.Compare(b.ModifiedAt), compareNatural(a.Name, b.Name))
	})
	return latest, true, nil
}

// Upload stores the content of r as a manual savegame (".sav") or scenario
// (".scn"), depending on the extension of filename, which is lowercased. The
// content must start with an OpenTTD savegame header and not exceed the size
// limit. Without overwrite an existing file is left alone and ErrAlreadyExists
// returned. Errors of r are passed on wrapped. On failure nothing is left
// behind, except that an error while making a completed upload durable leaves
// the new file in place.
func (s *Store) Upload(filename string, r io.Reader, overwrite bool) (file SaveFile, err error) {
	loc, err := uploadLocation(filename)
	if err != nil {
		return SaveFile{}, fmt.Errorf("upload savegame: %w", err)
	}
	if _, err := s.absPath(loc); err != nil {
		return SaveFile{}, fmt.Errorf("upload savegame: %w", err)
	}

	if err := os.MkdirAll(s.dir, dirPerm); err != nil {
		return SaveFile{}, fmt.Errorf("upload %s: create server directory: %w", loc.path(), err)
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return SaveFile{}, fmt.Errorf("upload %s: open server directory: %w", loc.path(), err)
	}
	defer root.Close() // read only: a close error cannot lose data

	if err := makeDir(root, loc.dir); err != nil {
		return SaveFile{}, fmt.Errorf("upload %s: %w", loc.path(), err)
	}

	// The leading dot and the extension keep the temp file out of every listing.
	tmp := filepath.Join(filepath.FromSlash(loc.dir), ".upload-"+rand.Text()+".tmp")
	published := false
	defer func() {
		if published {
			return
		}
		if rerr := root.Remove(tmp); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove temp file: %w", rerr))
		}
	}()

	info, flavor, err := s.receive(root, tmp, r)
	if err != nil {
		return SaveFile{}, fmt.Errorf("upload %s: %w", loc.path(), err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if overwrite {
		err = replace(root, tmp, loc)
	} else {
		err = s.move(root, tmp, loc.rel())
	}
	if err != nil {
		return SaveFile{}, fmt.Errorf("upload %s: %w", loc.path(), err)
	}
	published = true

	if err := syncDir(root, loc.dir); err != nil {
		return SaveFile{}, fmt.Errorf("upload %s: sync directory: %w", loc.path(), err)
	}
	return loc.saveFile(info, flavor), nil
}

// uploadLocation derives the destination of an upload from its filename.
func uploadLocation(filename string) (location, error) {
	for _, kind := range []Kind{KindManual, KindScenario} {
		l := layoutOf(kind)
		stem, ok := cutSuffixFold(filename, l.ext)
		if !ok {
			continue
		}
		loc := location{layout: l, name: stem + l.ext}
		if err := ValidateFilename(loc.name, l.ext); err != nil {
			return location{}, err
		}
		return loc, nil
	}
	return location{}, fmt.Errorf("%w: %q does not end in %s or %s", ErrInvalidName, filename, extSave, extScenario)
}

// makeDir creates the slash separated directory dir below root, refusing to go
// through anything that is not an actual directory.
func makeDir(root *os.Root, dir string) error {
	var current string
	for part := range strings.SplitSeq(dir, "/") {
		current = filepath.Join(current, part)
		if err := root.Mkdir(current, dirPerm); err != nil && !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("create directory %s: %w", current, err)
		}
		info, err := root.Lstat(current)
		if err != nil {
			return fmt.Errorf("inspect directory %s: %w", current, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is a link or not a directory", current)
		}
	}
	return nil
}

// receive writes the upload read from r to the new file tmp, validates it and
// syncs it to disk. It also returns the flavor detected from the header.
func (s *Store) receive(root *os.Root, tmp string, r io.Reader) (info fs.FileInfo, flavor string, err error) {
	limited := io.LimitReader(r, s.maxUpload+1)

	// Check the header before accepting the rest. ReadAll, unlike ReadFull,
	// keeps a short upload apart from a failing reader.
	header, err := io.ReadAll(io.LimitReader(limited, headerLen))
	if err != nil {
		return nil, "", fmt.Errorf("read upload: %w", err)
	}
	if int64(len(header)) > s.maxUpload {
		return nil, "", fmt.Errorf("%w: limit is %d bytes", ErrTooLarge, s.maxUpload)
	}
	if len(header) < headerLen {
		return nil, "", fmt.Errorf("%w: shorter than the %d byte header", ErrInvalidFile, headerLen)
	}
	if !slices.ContainsFunc(magics, func(m []byte) bool { return bytes.HasPrefix(header, m) }) {
		return nil, "", fmt.Errorf("%w: not an OpenTTD savegame or scenario", ErrInvalidFile)
	}

	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, "", fmt.Errorf("create temp file: %w", err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("close temp file: %w", cerr))
		}
	}()

	written, err := io.Copy(f, io.MultiReader(bytes.NewReader(header), limited))
	if err != nil {
		return nil, "", fmt.Errorf("write upload: %w", err)
	}
	if written > s.maxUpload {
		return nil, "", fmt.Errorf("%w: limit is %d bytes", ErrTooLarge, s.maxUpload)
	}
	// Set explicitly: the mode passed to OpenFile is subject to the umask.
	if err := f.Chmod(filePerm); err != nil {
		return nil, "", fmt.Errorf("set permissions: %w", err)
	}
	if err := f.Sync(); err != nil {
		return nil, "", fmt.Errorf("sync temp file: %w", err)
	}
	info, err = f.Stat()
	if err != nil {
		return nil, "", fmt.Errorf("stat temp file: %w", err)
	}
	return info, DetectHeaderFlavor(header), nil
}

// replace atomically renames tmp over the destination. A link at the destination
// is itself replaced, not followed.
func replace(root *os.Root, tmp string, loc location) error {
	info, err := root.Lstat(loc.rel())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("inspect destination: %w", err)
	}
	if err == nil && info.IsDir() {
		return fmt.Errorf("%w: %s is a directory", ErrAlreadyExists, loc.path())
	}
	if err := root.Rename(tmp, loc.rel()); err != nil {
		return fmt.Errorf("replace destination: %w", err)
	}
	return nil
}

// move renames src to dst without ever replacing an existing dst.
func (s *Store) move(root *os.Root, src, dst string) error {
	// Unlike rename, creating a hard link fails if the destination exists.
	err := s.link(root, src, dst)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%w: %s", ErrAlreadyExists, filepath.ToSlash(dst))
	}
	if err != nil {
		return moveWithoutLink(root, src, dst, err)
	}
	if err := root.Remove(src); err != nil {
		if rerr := root.Remove(dst); rerr != nil {
			return errors.Join(fmt.Errorf("remove source: %w", err), fmt.Errorf("undo link: %w", rerr))
		}
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: %s", ErrNotFound, filepath.ToSlash(src))
		}
		return fmt.Errorf("remove source: %w", err)
	}
	return nil
}

// moveWithoutLink is the fallback for filesystems without hard links. It claims
// dst by creating it exclusively and then renames src over that placeholder.
func moveWithoutLink(root *os.Root, src, dst string, linkErr error) (err error) {
	placeholder, err := root.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, filePerm)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%w: %s", ErrAlreadyExists, filepath.ToSlash(dst))
	}
	if err != nil {
		return fmt.Errorf("claim destination: %w (after failed link: %w)", err, linkErr)
	}
	renamed := false
	defer func() {
		if renamed {
			return
		}
		if rerr := root.Remove(dst); rerr != nil {
			err = errors.Join(err, fmt.Errorf("remove placeholder: %w", rerr))
		}
	}()
	if err := placeholder.Close(); err != nil {
		return fmt.Errorf("close placeholder: %w", err)
	}
	if err := root.Rename(src, dst); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: %s", ErrNotFound, filepath.ToSlash(src))
		}
		return fmt.Errorf("rename: %w", err)
	}
	renamed = true
	return nil
}

// Open opens a savegame for reading. The caller closes the file.
func (s *Store) Open(canonicalPath string) (*os.File, SaveFile, error) {
	// An upload may replace the file between inspecting and opening it.
	const attempts = 3
	for attempt := 1; ; attempt++ {
		f, file, replaced, err := s.openOnce(canonicalPath)
		if replaced && attempt < attempts {
			continue
		}
		if err != nil {
			return nil, SaveFile{}, fmt.Errorf("open savegame: %w", err)
		}
		return f, file, nil
	}
}

// openOnce opens a savegame and verifies that the opened file is the regular
// file that was inspected, so that a link swapped in between is not followed.
func (s *Store) openOnce(canonicalPath string) (f *os.File, file SaveFile, replaced bool, err error) {
	root, loc, before, err := s.existing(canonicalPath)
	if err != nil {
		return nil, SaveFile{}, false, err
	}
	defer root.Close() // read only: a close error cannot lose data

	f, err = root.Open(loc.rel())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, SaveFile{}, true, fmt.Errorf("%w: %s", ErrNotFound, canonicalPath)
	}
	if err != nil {
		return nil, SaveFile{}, false, fmt.Errorf("open %s: %w", canonicalPath, err)
	}
	after, err := f.Stat()
	if err != nil {
		err = fmt.Errorf("stat %s: %w", canonicalPath, err)
	} else if !after.Mode().IsRegular() || !os.SameFile(before, after) {
		replaced = true
		err = fmt.Errorf("%w: %s changed while being opened", ErrNotFound, canonicalPath)
	}
	if err != nil {
		f.Close() // read only: a close error cannot lose data
		return nil, SaveFile{}, replaced, err
	}
	return f, loc.saveFile(after, readFlavor(f)), false, nil
}

// Rename gives a savegame a new filename within the directory of its kind. The
// extension may be omitted from newName. An existing file is never replaced.
func (s *Store) Rename(canonicalPath, newName string) (SaveFile, error) {
	loc, err := parsePath(canonicalPath)
	if err != nil {
		return SaveFile{}, fmt.Errorf("rename savegame: %w", err)
	}
	target, err := renameTarget(loc, newName)
	if err != nil {
		return SaveFile{}, fmt.Errorf("rename %s: %w", canonicalPath, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	root, _, info, err := s.existing(canonicalPath)
	if err != nil {
		return SaveFile{}, fmt.Errorf("rename savegame: %w", err)
	}
	defer root.Close() // read only: a close error cannot lose data

	if target.name == loc.name {
		return loc.saveFile(info, fileFlavor(root, loc)), nil
	}
	caseOnly, err := isCaseAlias(root, loc, target, info)
	if err != nil {
		return SaveFile{}, fmt.Errorf("rename %s: %w", canonicalPath, err)
	}
	if caseOnly {
		err = root.Rename(loc.rel(), target.rel())
	} else {
		err = s.move(root, loc.rel(), target.rel())
	}
	if err != nil {
		return SaveFile{}, fmt.Errorf("rename %s to %s: %w", canonicalPath, target.path(), err)
	}
	if err := syncDir(root, loc.dir); err != nil {
		return SaveFile{}, fmt.Errorf("rename %s: sync directory: %w", canonicalPath, err)
	}
	renamed, err := inspect(root, target)
	if err == nil && renamed == nil {
		err = fmt.Errorf("%w: %s", ErrNotFound, target.path())
	}
	if err != nil {
		return SaveFile{}, fmt.Errorf("rename %s: %w", canonicalPath, err)
	}
	return target.saveFile(renamed, fileFlavor(root, target)), nil
}

// renameTarget validates newName as a new filename for loc.
func renameTarget(loc location, newName string) (location, error) {
	if strings.TrimSpace(newName) != newName {
		return location{}, fmt.Errorf("%w: %q has leading or trailing whitespace", ErrInvalidName, newName)
	}
	stem, ok := cutSuffixFold(newName, loc.ext)
	if !ok {
		for _, other := range []string{extSave, extScenario} {
			if _, wrong := cutSuffixFold(newName, other); wrong {
				return location{}, fmt.Errorf("%w: %q must keep the extension %s", ErrInvalidName, newName, loc.ext)
			}
		}
	}
	if stem == "" {
		return location{}, fmt.Errorf("%w: %q has no name", ErrInvalidName, newName)
	}
	target := location{layout: loc.layout, name: stem + loc.ext}
	if err := ValidateFilename(target.name, target.ext); err != nil {
		return location{}, err
	}
	return target, nil
}

// isCaseAlias reports whether target is just another spelling of the file at loc
// on a case insensitive filesystem, where it is not a conflict.
func isCaseAlias(root *os.Root, loc, target location, info fs.FileInfo) (bool, error) {
	if !strings.EqualFold(loc.name, target.name) {
		return false, nil
	}
	other, err := root.Lstat(target.rel())
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect %s: %w", target.path(), err)
	}
	if !os.SameFile(info, other) {
		return false, nil
	}
	// A directory entry of exactly that name would be a second hard link.
	dir, err := root.Open(filepath.FromSlash(loc.dir))
	if err != nil {
		return false, fmt.Errorf("open %s: %w", loc.dir, err)
	}
	defer dir.Close() // read only: a close error cannot lose data
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return false, fmt.Errorf("read %s: %w", loc.dir, err)
	}
	return !slices.Contains(names, target.name), nil
}

// Delete removes a savegame.
func (s *Store) Delete(canonicalPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	root, loc, _, err := s.existing(canonicalPath)
	if err != nil {
		return fmt.Errorf("delete savegame: %w", err)
	}
	defer root.Close() // read only: a close error cannot lose data

	if err := root.Remove(loc.rel()); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("delete savegame: %w: %s", ErrNotFound, canonicalPath)
		}
		return fmt.Errorf("delete %s: %w", canonicalPath, err)
	}
	if err := syncDir(root, loc.dir); err != nil {
		return fmt.Errorf("delete %s: sync directory: %w", canonicalPath, err)
	}
	return nil
}

// AbsPathForLaunch returns the absolute path of an existing savegame, as passed
// to OpenTTD's -g argument.
func (s *Store) AbsPathForLaunch(canonicalPath string) (string, error) {
	root, loc, _, err := s.existing(canonicalPath)
	if err != nil {
		return "", fmt.Errorf("savegame for launch: %w", err)
	}
	defer root.Close() // read only: a close error cannot lose data

	abs, err := s.absPath(loc)
	if err != nil {
		return "", fmt.Errorf("savegame for launch: %w", err)
	}
	return abs, nil
}

// syncDir makes changes to the entries of a directory below root durable.
// Windows cannot sync directories.
func syncDir(root *os.Root, dir string) (err error) {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := root.Open(filepath.FromSlash(dir))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, d.Close()) }()
	return d.Sync()
}
