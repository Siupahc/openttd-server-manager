package backup

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const timestampLayout = "20060102-150405"

var (
	// namePattern is what Open and Delete accept.
	namePattern = regexp.MustCompile(`^backup-[0-9A-Za-z_-]+\.tar\.gz$`)
	// generatedPattern is what Create produces: a timestamp and, for further
	// backups within the same second, a sequence number starting at 2.
	generatedPattern = regexp.MustCompile(`^backup-(\d{8}-\d{6})(?:-(\d{1,9}))?\.tar\.gz$`)
)

// BackupFile describes a backup archive.
type BackupFile struct {
	Name      string    `json:"name"` // e.g. "backup-20261203-190000.tar.gz"
	SizeBytes int64     `json:"sizeBytes"`
	CreatedAt time.Time `json:"createdAt"` // UTC
}

// parseName extracts creation time and sequence number of a generated name.
func parseName(name string) (created time.Time, seq int, ok bool) {
	m := generatedPattern.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, 0, false
	}
	created, err := time.ParseInLocation(timestampLayout, m[1], time.UTC)
	if err != nil {
		return time.Time{}, 0, false
	}
	seq = 1
	if m[2] != "" {
		if seq, err = strconv.Atoi(m[2]); err != nil {
			return time.Time{}, 0, false
		}
	}
	return created, seq, true
}

// describe builds the metadata of an archive. The time comes from the name, which
// survives copying the file around, and else from the modification time.
func describe(name string, info fs.FileInfo) BackupFile {
	created, _, ok := parseName(name)
	if !ok {
		created = info.ModTime().UTC()
	}
	return BackupFile{Name: name, SizeBytes: info.Size(), CreatedAt: created}
}

func newestFirst(a, b BackupFile) int {
	_, seqA, _ := parseName(a.Name)
	_, seqB, _ := parseName(b.Name)
	return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(seqB, seqA), strings.Compare(b.Name, a.Name))
}

// scan returns the backups in a server backup directory, newest first.
func scan(root *os.Root) ([]BackupFile, error) {
	entries, err := readDir(root, ".")
	if err != nil {
		return nil, err
	}
	files := []BackupFile{}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !namePattern.MatchString(entry.Name()) {
			continue
		}
		info, err := root.Lstat(entry.Name())
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed meanwhile
		}
		if err != nil {
			return nil, fmt.Errorf("inspect %s: %w", entry.Name(), err)
		}
		if info.Mode().IsRegular() {
			files = append(files, describe(entry.Name(), info))
		}
	}
	slices.SortFunc(files, newestFirst)
	return files, nil
}

// freeName returns the name for a backup created at the given time. Its sequence
// number is higher than all existing ones of that second, so that names keep
// reflecting the order of creation after older ones have been removed.
func freeName(root *os.Root, created time.Time) (string, error) {
	files, err := scan(root)
	if err != nil {
		return "", fmt.Errorf("choose backup name: %w", err)
	}
	highest := 0
	for _, f := range files {
		if at, seq, ok := parseName(f.Name); ok && at.Equal(created) {
			highest = max(highest, seq)
		}
	}
	stem := "backup-" + created.Format(timestampLayout)
	if highest > 0 {
		stem += "-" + strconv.Itoa(highest+1)
	}
	return stem + ".tar.gz", nil
}

// prune removes the oldest generated backups so that at most keep remain, always
// keeping the one called newest. Archives with other names, put there by hand,
// are neither counted nor removed.
func prune(root *os.Root, newest string, keep int) error {
	files, err := scan(root)
	if err != nil {
		return fmt.Errorf("prune backups: %w", err)
	}
	kept := 1 // newest
	var errs []error
	for _, f := range files {
		if _, _, ok := parseName(f.Name); !ok || f.Name == newest {
			continue
		}
		if kept < keep {
			kept++
			continue
		}
		if err := root.Remove(f.Name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("prune %s: %w", f.Name, err))
		}
	}
	if err := syncRoot(root); err != nil {
		errs = append(errs, fmt.Errorf("prune backups: sync directory: %w", err))
	}
	return errors.Join(errs...)
}

// List returns the backups of a server, newest first. The slice is never nil.
func (s *Store) List(serverID string) ([]BackupFile, error) {
	if err := checkServerID(serverID); err != nil {
		return []BackupFile{}, fmt.Errorf("list backups: %w", err)
	}
	root, err := s.serverRoot(serverID, false)
	if errors.Is(err, fs.ErrNotExist) {
		return []BackupFile{}, nil
	}
	if err != nil {
		return []BackupFile{}, fmt.Errorf("list backups: %w", err)
	}
	defer root.Close() // read only: a close error cannot lose data

	files, err := scan(root)
	if err != nil {
		return []BackupFile{}, fmt.Errorf("list backups of %s: %w", serverID, err)
	}
	return files, nil
}

// existing opens the backup directory of a server and verifies that the named
// backup is a regular file in it. The caller closes the returned root.
func (s *Store) existing(serverID, name string) (*os.Root, fs.FileInfo, error) {
	if err := checkServerID(serverID); err != nil {
		return nil, nil, err
	}
	if !namePattern.MatchString(name) {
		return nil, nil, fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	root, err := s.serverRoot(serverID, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	if err != nil {
		return nil, nil, err
	}
	info, err := root.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		err = fmt.Errorf("%w: %s", ErrNotFound, name)
	case err != nil:
		err = fmt.Errorf("inspect %s: %w", name, err)
	case !info.Mode().IsRegular():
		err = fmt.Errorf("%w: %s is not a regular file", ErrNotFound, name)
	}
	if err != nil {
		root.Close() // read only: a close error cannot lose data
		return nil, nil, err
	}
	return root, info, nil
}

// Open opens a backup for reading. The caller closes the file.
func (s *Store) Open(serverID, name string) (*os.File, BackupFile, error) {
	root, before, err := s.existing(serverID, name)
	if err != nil {
		return nil, BackupFile{}, fmt.Errorf("open backup: %w", err)
	}
	defer root.Close() // read only: a close error cannot lose data

	f, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, BackupFile{}, fmt.Errorf("open backup: %w: %s", ErrNotFound, name)
	}
	if err != nil {
		return nil, BackupFile{}, fmt.Errorf("open backup %s: %w", name, err)
	}
	info, err := f.Stat()
	if err != nil {
		err = fmt.Errorf("stat: %w", err)
	} else if !info.Mode().IsRegular() || !os.SameFile(before, info) {
		err = fmt.Errorf("%w: changed while being opened", ErrNotFound)
	}
	if err != nil {
		f.Close() // read only: a close error cannot lose data
		return nil, BackupFile{}, fmt.Errorf("open backup %s: %w", name, err)
	}
	return f, describe(name, info), nil
}

// Delete removes a backup.
func (s *Store) Delete(serverID, name string) error {
	root, _, err := s.existing(serverID, name)
	if err != nil {
		return fmt.Errorf("delete backup: %w", err)
	}
	defer root.Close() // read only: a close error cannot lose data

	if err := root.Remove(name); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("delete backup: %w: %s", ErrNotFound, name)
		}
		return fmt.Errorf("delete backup %s: %w", name, err)
	}
	if err := syncRoot(root); err != nil {
		return fmt.Errorf("delete backup %s: sync directory: %w", name, err)
	}
	return nil
}
