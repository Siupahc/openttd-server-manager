package versions

import (
	"archive/tar"
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ulikunitz/xz"
)

var errArchiveTooLarge = errors.New("archive is too large once uncompressed")

type extractLimits struct {
	bytes   int64 // uncompressed
	entries int
}

// archiveLink is a link of the archive, made once all files are in place.
type archiveLink struct {
	name, target string
}

// extractTarXz unpacks a .tar.xz into root, removing the top level directory
// of the archive. Entries leaving that directory are rejected, as are special
// files.
func extractTarXz(ctx context.Context, r io.Reader, root *os.Root, limits extractLimits) error {
	decompressed, err := xz.NewReader(bufio.NewReader(r))
	if err != nil {
		return fmt.Errorf("read xz header: %w", err)
	}
	archive := tar.NewReader(&boundedReader{ctx: ctx, r: decompressed, left: limits.bytes})

	var symlinks, hardlinks []archiveLink
	var written int64
	for entries := 1; ; entries++ {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read entry: %w", err)
		}
		if entries > limits.entries {
			return fmt.Errorf("%w: more than %d entries", errArchiveTooLarge, limits.entries)
		}
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name, err := stripTopDir(header.Name)
		if err != nil {
			return err
		}
		if name == "" {
			continue // the top level directory itself
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, dirPerm); err != nil {
				return fmt.Errorf("create directory %s: %w", name, err)
			}
		case tar.TypeReg:
			// Checked before writing: a sparse entry can be far larger than
			// the data read from the archive.
			if header.Size > limits.bytes-written {
				return fmt.Errorf("%w: more than %d bytes", errArchiveTooLarge, limits.bytes)
			}
			written += header.Size
			if err := writeFile(root, name, archive, header.FileInfo().Mode()); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if !localLink(name, header.Linkname) {
				return fmt.Errorf("unsafe symbolic link %q -> %q", header.Name, header.Linkname)
			}
			symlinks = append(symlinks, archiveLink{name, header.Linkname})
		case tar.TypeLink:
			target, err := stripTopDir(header.Linkname)
			if err != nil || target == "" {
				return fmt.Errorf("unsafe hard link %q -> %q", header.Name, header.Linkname)
			}
			hardlinks = append(hardlinks, archiveLink{name, target})
		default:
			return fmt.Errorf("unsupported entry %q of type %q", header.Name, header.Typeflag)
		}
	}

	// Hard links first: no symbolic link exists yet that they could go
	// through.
	for _, link := range hardlinks {
		if err := makeLink(root, link, func() error {
			info, err := root.Lstat(link.target)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("target %s is not a regular file", link.target)
			}
			return root.Link(link.target, link.name)
		}); err != nil {
			return err
		}
	}
	for _, link := range symlinks {
		if err := makeLink(root, link, func() error { return root.Symlink(filepath.FromSlash(link.target), link.name) }); err != nil {
			return err
		}
	}
	return nil
}

// stripTopDir validates the path of an archive entry and removes its first
// element. It returns "" for the top level directory and anything beside it.
func stripTopDir(name string) (string, error) {
	unsafe := func() (string, error) { return "", fmt.Errorf("unsafe path %q in archive", name) }
	if name == "" || path.IsAbs(name) || strings.ContainsAny(name, "\\\x00") {
		return unsafe()
	}
	parts := strings.Split(name, "/")
	if slices.Contains(parts, "..") {
		return unsafe()
	}
	parts = slices.DeleteFunc(parts, func(p string) bool { return p == "" || p == "." })
	if len(parts) < 2 {
		return "", nil
	}
	rest := path.Join(parts[1:]...)
	if !filepath.IsLocal(filepath.FromSlash(rest)) {
		return unsafe()
	}
	return rest, nil
}

// localLink reports whether a symbolic link at name pointing at target stays
// inside the installation. ".." is only accepted at the start of target:
// further in, it could follow another link and climb out of the directory
// while looking harmless.
func localLink(name, target string) bool {
	if target == "" || path.IsAbs(target) || filepath.IsAbs(target) || strings.ContainsAny(target, "\\\x00") {
		return false
	}
	depth := strings.Count(name, "/") // directories above the link
	leading := true
	for part := range strings.SplitSeq(target, "/") {
		switch part {
		case "..":
			depth--
			if !leading || depth < 0 {
				return false
			}
		case "", ".":
		default:
			leading = false
		}
	}
	return true
}

// makeLink prepares the parent directory of a link and creates it. The parent
// must not be reached through a symbolic link, which would move the point its
// relative target starts from.
func makeLink(root *os.Root, link archiveLink, create func() error) error {
	parts := strings.Split(link.name, "/")
	for i := 1; i < len(parts); i++ {
		dir := path.Join(parts[:i]...)
		info, err := root.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			err = root.Mkdir(dir, dirPerm)
		} else if err == nil && !info.IsDir() {
			err = errors.New("not a directory")
		}
		if err != nil {
			return fmt.Errorf("create link %s: parent %s: %w", link.name, dir, err)
		}
	}
	if err := create(); err != nil {
		return fmt.Errorf("create link %s: %w", link.name, err)
	}
	return nil
}

// writeFile creates one regular file of the archive. Only the executable bit
// of the archived mode is kept.
func writeFile(root *os.Root, name string, r io.Reader, mode fs.FileMode) (err error) {
	if err := root.MkdirAll(path.Dir(name), dirPerm); err != nil {
		return fmt.Errorf("create directory of %s: %w", name, err)
	}
	perm := fs.FileMode(filePerm)
	if mode&0o111 != 0 {
		perm = execPerm
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return fmt.Errorf("create %s: %w", name, err)
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if _, err := io.Copy(f, r); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	// The umask must not decide whether the files can be used.
	if err := root.Chmod(name, perm); err != nil {
		return fmt.Errorf("set permissions of %s: %w", name, err)
	}
	return nil
}

// boundedReader fails once more than left bytes have been read, or ctx is
// done.
type boundedReader struct {
	ctx  context.Context
	r    io.Reader
	left int64
}

func (b *boundedReader) Read(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := b.r.Read(p)
	b.left -= int64(n)
	if b.left < 0 {
		return 0, errArchiveTooLarge
	}
	return n, err
}
