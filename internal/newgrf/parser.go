// Package newgrf reads the metadata of OpenTTD NewGRF files and manages the
// library of NewGRFs shared by all servers.
//
// The parser and the generated configuration mirror OpenTTD 15.3: what its
// NewGRF scan would not accept is rejected here, and the checksum and file name
// of a NewGRF are exactly those it writes to the [newgrf] section of
// openttd.cfg.
package newgrf

import (
	"archive/tar"
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Info is the metadata of one NewGRF.
type Info struct {
	GRFID            string // 8 uppercase hex characters, in file order
	MD5              string // 32 uppercase hex characters, as OpenTTD computes it
	Name             string // empty if the NewGRF has none
	Description      string // may be empty or span several lines
	Version          uint8  // GRF specification version of Action 8
	ContainerVersion int    // 1 or 2
}

// ArchiveEntry is a NewGRF found inside a tar archive.
type ArchiveEntry struct {
	Path      string // slash separated path inside the archive, as stored
	SizeBytes int64
	Info      Info
}

const (
	// containerHeaderLen is the length of the container version 2 header: the
	// magic followed by the offset of the sprite section.
	containerHeaderLen = len(containerMagic) + 4

	// maxPseudoSpriteLen is the longest pseudo sprite OpenTTD reads.
	maxPseudoSpriteLen = 1 << 20

	// pseudoSprite is the type byte of a pseudo sprite.
	pseudoSprite = 0xFF
	actionInfo   = 0x08

	// The GRF specification versions OpenTTD 15.3 is compatible with.
	minGRFVersion = 2
	maxGRFVersion = 8

	// maxArchiveEntries bounds the number of members read from an archive.
	maxArchiveEntries = 4096

	tarBlockSize = 512
)

// containerMagic starts every container version 2 file.
const containerMagic = "\x00\x00GRF\x82\r\n\x1a\n"

// Parse reads the metadata of the NewGRF file in data. Errors match
// ErrInvalidFile.
func Parse(data []byte) (Info, error) {
	info, err := parse(data)
	if err != nil {
		return Info{}, fmt.Errorf("%w: %w", ErrInvalidFile, err)
	}
	return info, nil
}

func parse(data []byte) (Info, error) {
	container, sizeLen, offset, hashed := 1, 2, 0, len(data)
	if bytes.HasPrefix(data, []byte(containerMagic)) {
		// Header and compression byte.
		if len(data) <= containerHeaderLen {
			return Info{}, errors.New("truncated container header")
		}
		sprites := binary.LittleEndian.Uint32(data[len(containerMagic):])
		if uint64(sprites) > uint64(len(data)-containerHeaderLen) {
			return Info{}, errors.New("sprite section starts beyond the end of the file")
		}
		if data[containerHeaderLen] != 0 {
			return Info{}, fmt.Errorf("unsupported compression %d", data[containerHeaderLen])
		}
		container, sizeLen, offset = 2, 4, containerHeaderLen+1
		// The checksum covers the header and the data section, but not the
		// sprite section that follows them.
		hashed = containerHeaderLen + int(sprites)
	} else if len(data) >= 2 && data[0] == 0 && data[1] == 0 {
		return Info{}, errors.New("unknown container format")
	}

	// next returns the type and content of the sprite at offset. It reports a
	// size of zero, which ends the list of sprites, as io.EOF.
	next := func() (byte, []byte, error) {
		rest := data[offset:]
		if len(rest) < sizeLen {
			return 0, nil, errors.New("truncated file")
		}
		var size uint32
		if sizeLen == 4 {
			size = binary.LittleEndian.Uint32(rest)
		} else {
			size = uint32(binary.LittleEndian.Uint16(rest))
		}
		if size == 0 {
			return 0, nil, io.EOF
		}
		if len(rest) == sizeLen {
			return 0, nil, errors.New("truncated sprite")
		}
		kind := rest[sizeLen]
		if kind != pseudoSprite {
			return kind, nil, nil // a real sprite: its content is of no interest
		}
		if size > maxPseudoSpriteLen {
			return 0, nil, fmt.Errorf("pseudo sprite of %d bytes is too large", size)
		}
		start := sizeLen + 1
		if uint64(size) > uint64(len(rest)-start) {
			return 0, nil, errors.New("truncated pseudo sprite")
		}
		offset += start + int(size)
		return kind, rest[start : start+int(size)], nil
	}

	// The first sprite holds the number of sprites.
	kind, content, err := next()
	if err != nil || kind != pseudoSprite || len(content) != 4 {
		return Info{}, errors.New("not a NewGRF file")
	}

	for {
		kind, content, err := next()
		if errors.Is(err, io.EOF) {
			return Info{}, errors.New("no Action 8 (NewGRF information)")
		}
		if err != nil {
			return Info{}, err
		}
		if kind != pseudoSprite {
			// OpenTTD disables a NewGRF with graphics ahead of its Action 8.
			return Info{}, errors.New("unexpected graphics sprite before Action 8")
		}
		if content[0] != actionInfo {
			continue
		}
		info, err := parseAction8(content[1:])
		if err != nil {
			return Info{}, err
		}
		sum := md5.Sum(data[:hashed])
		info.MD5 = upperHex(sum[:])
		info.ContainerVersion = container
		return info, nil
	}
}

// parseAction8 reads <version> <grfid> <name> <description>.
func parseAction8(b []byte) (Info, error) {
	if len(b) < 5 {
		return Info{}, errors.New("truncated Action 8")
	}
	version, id := b[0], b[1:5]
	if version < minGRFVersion || version > maxGRFVersion {
		return Info{}, fmt.Errorf("unsupported GRF version %d", version)
	}
	if binary.LittleEndian.Uint32(id) == 0 {
		return Info{}, errors.New("GRF ID is zero")
	}
	if id[0] == 0xFF {
		return Info{}, fmt.Errorf("GRF ID %s is reserved for system NewGRFs", upperHex(id))
	}
	// The terminating NUL may be missing at the end of the sprite.
	name, rest, _ := bytes.Cut(b[5:], []byte{0})
	description, _, _ := bytes.Cut(rest, []byte{0})
	return Info{
		GRFID:       upperHex(id),
		Name:        decodeText(name, false),
		Description: decodeText(description, true),
		Version:     version,
	}, nil
}

func upperHex(b []byte) string { return strings.ToUpper(hex.EncodeToString(b)) }

// unicodeMarker starts a GRF string that is UTF-8 encoded.
const unicodeMarker = "Þ"

// glyphs are the byte values of the TTD character set that do not stand for the
// Latin-1 character of the same value.
var glyphs = map[rune]string{
	0x9E: "€", 0x9F: "Ÿ", 0xA0: "↑", 0xAA: "↓", 0xAC: "✓", 0xAD: "✗", 0xAF: "→",
	0xB4: "", 0xB5: "", 0xB6: "", 0xB7: "", 0xB8: "", // vehicle icons
	0xB9: "⁻¹", 0xBC: "▴", 0xBD: "▾",
}

// extendedArgs is the number of argument bytes of the extended (0x9A) control
// codes that have any.
var extendedArgs = map[byte]int{
	0x03: 2, 0x0E: 1, 0x0F: 1, 0x10: 1, 0x13: 1, 0x15: 1,
}

// decodeText converts a GRF string, which is either UTF-8 or in the Latin-1
// based TTD character set, to plain text without OpenTTD control codes. Line
// breaks are kept only if multiline is set; otherwise they become spaces.
func decodeText(raw []byte, multiline bool) string {
	rest, isUnicode := bytes.CutPrefix(raw, []byte(unicodeMarker))
	skip := func(n int) { rest = rest[min(n, len(rest)):] }

	var out strings.Builder
	for len(rest) > 0 {
		c, size := rune(rest[0]), 1
		if isUnicode {
			// Bytes that are not valid UTF-8 are read one by one.
			if r, n := utf8.DecodeRune(rest); r != utf8.RuneError || n > 1 {
				c, size = r, n
				if c >= 0xE000 && c <= 0xE0FF {
					c -= 0xE000 // control codes moved to the private use area
				} else if c >= 0x20 {
					skip(size)
					writePrintable(&out, c)
					continue
				}
			}
		}
		skip(size)

		switch {
		case c == 0x00:
			rest = nil
		case c == 0x01: // horizontal move
			skip(1)
			out.WriteByte(' ')
		case c == 0x0D:
			if multiline {
				out.WriteByte('\n')
			} else {
				out.WriteByte(' ')
			}
		case c == 0x1F: // position
			skip(2)
			out.WriteByte(' ')
		case c == 0x81: // inline string reference
			skip(2)
		case c == 0x9A: // extended control code
			if len(rest) == 0 {
				break
			}
			code := rest[0]
			skip(1)
			if code == 0x00 {
				rest = nil
				break
			}
			skip(extendedArgs[code])
		case c < 0x20, c >= 0x7B && c <= 0x9D:
			// Fonts, colours, value placeholders and other control codes.
		default:
			if glyph, ok := glyphs[c]; ok {
				out.WriteString(glyph)
			} else {
				writePrintable(&out, c)
			}
		}
	}

	lines := strings.Split(out.String(), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// writePrintable appends r unless it cannot be displayed. This drops OpenTTD's
// own control codes, which live in the private use area.
func writePrintable(out *strings.Builder, r rune) {
	if r == utf8.RuneError || unicode.IsControl(r) || unicode.In(r, unicode.Co, unicode.Zl, unicode.Zp) {
		return
	}
	out.WriteRune(r)
}

// ParseArchive reads the NewGRFs in a tar archive of size bytes, skipping
// members that OpenTTD could not load. An archive that is damaged, has a member
// pointing outside of it, or contains no valid NewGRF yields an error matching
// ErrInvalidFile; one with too many members or too large a NewGRF an error
// matching ErrTooLarge.
//
// The entries are in archive order.
func ParseArchive(r io.ReaderAt, size int64) ([]ArchiveEntry, error) {
	// A SectionReader tells how far the tar reader has read.
	stream := io.NewSectionReader(r, 0, size)
	archive := tar.NewReader(stream)

	var entries []ArchiveEntry
	var rejected error // why the first unusable NewGRF was skipped
	seen := map[string]bool{}
	budget := DefaultMaxUploadBytes // total bytes of NewGRFs read
	for count := 0; ; count++ {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, tar.ErrInsecurePath) {
			err = nil // checked below
		}
		if err != nil {
			return nil, fmt.Errorf("%w: read archive: %w", ErrInvalidFile, err)
		}
		if count >= maxArchiveEntries {
			return nil, fmt.Errorf("%w: archive has more than %d members", ErrTooLarge, maxArchiveEntries)
		}
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue // its name is not that of a file
		}
		if !isLocalPath(header.Name) {
			return nil, fmt.Errorf("%w: archive member %q points outside of the archive", ErrInvalidFile, header.Name)
		}
		offset, err := stream.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, fmt.Errorf("read archive: %w", err)
		}
		// The block ahead of the content is the header that OpenTTD reads.
		raw := make([]byte, tarBlockSize)
		if _, err := r.ReadAt(raw, offset-tarBlockSize); err != nil {
			return nil, fmt.Errorf("read archive header: %w", err)
		}
		name, rawSize, err := readRawHeader(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: archive member %q: %w", ErrInvalidFile, header.Name, err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		// OpenTTD ignores extended headers, so a size taken from one would make
		// it lose track of the archive.
		if rawSize != header.Size {
			return nil, fmt.Errorf("%w: archive member %q has an extended size", ErrInvalidFile, header.Name)
		}
		if !strings.EqualFold(extensionOf(header.Name), extGRF) {
			continue
		}

		reject := func(reason error) {
			if rejected == nil {
				rejected = fmt.Errorf("%q: %w", header.Name, reason)
			}
		}
		if name != header.Name {
			reject(errors.New("path is too long or uses an extended header that OpenTTD ignores"))
			continue
		}
		if err := validateEntryPath(header.Name); err != nil {
			reject(err)
			continue
		}
		// OpenTTD ignores case and keeps the first of two members.
		key := lowerASCII(header.Name)
		if seen[key] {
			continue
		}
		seen[key] = true

		if header.Size > budget {
			return nil, fmt.Errorf("%w: NewGRFs in the archive exceed %d bytes", ErrTooLarge, DefaultMaxUploadBytes)
		}
		budget -= header.Size
		data, err := io.ReadAll(archive)
		if err != nil {
			return nil, fmt.Errorf("%w: read archive member %q: %w", ErrInvalidFile, header.Name, err)
		}
		info, err := parse(data)
		if err != nil {
			reject(err)
			continue
		}
		entries = append(entries, ArchiveEntry{Path: header.Name, SizeBytes: header.Size, Info: info})
	}
	if len(entries) == 0 {
		if rejected != nil {
			return nil, fmt.Errorf("%w: archive contains no valid NewGRF: %w", ErrInvalidFile, rejected)
		}
		return nil, fmt.Errorf("%w: archive contains no NewGRF", ErrInvalidFile)
	}
	return entries, nil
}

// readRawHeader returns the name and size of a tar header block the way OpenTTD
// reads them. It fails for headers that make OpenTTD give up on an archive.
func readRawHeader(b []byte) (name string, size int64, err error) {
	field := func(from, length int) string {
		s, _, _ := strings.Cut(string(b[from:from+length]), "\x00")
		return s
	}
	magic := b[257:]
	if !bytes.HasPrefix(magic, []byte("ustar")) && slices.ContainsFunc(magic, func(c byte) bool { return c != 0 }) {
		return "", 0, errors.New("unsupported tar format")
	}
	name = field(0, 100)
	if prefix := field(345, 155); prefix != "" {
		name = prefix + "/" + name
	}
	if digits := strings.Trim(field(124, 12), " \t"); digits != "" {
		size, err = strconv.ParseInt(digits, 8, 64)
		if err != nil || size < 0 {
			return "", 0, errors.New("size field is not an octal number OpenTTD can read")
		}
	}
	return name, size, nil
}

// isLocalPath reports whether an archive member name stays inside the archive.
// Backslashes count as separators, as they do on Windows.
func isLocalPath(name string) bool {
	slashed := strings.ReplaceAll(name, `\`, "/")
	if strings.HasPrefix(slashed, "/") || (len(slashed) >= 2 && slashed[1] == ':') {
		return false
	}
	return !slices.Contains(strings.Split(slashed, "/"), "..")
}

// validateEntryPath checks that OpenTTD can find the member again by the path
// written to its configuration.
func validateEntryPath(path string) error {
	switch {
	case !utf8.ValidString(path):
		return errors.New("path is not valid UTF-8")
	case strings.ContainsFunc(path, isUnprintable):
		return errors.New("path contains an unprintable character")
	case strings.ContainsAny(path, `"\=`):
		// OpenTTD writes a name with "=" unquoted and then misreads it.
		return errors.New(`path contains a quote, backslash or "="`)
	}
	for part := range strings.SplitSeq(path, "/") {
		// OpenTTD resolves "." before looking a path up, so a member stored
		// with it, as "tar -C dir ." does, is never found.
		if part == "" || part == "." {
			return errors.New(`path contains an empty or "." component`)
		}
	}
	return nil
}

func isUnprintable(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Co, unicode.Zl, unicode.Zp)
}

// lowerASCII lowercases the way OpenTTD does for names in archives.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}
