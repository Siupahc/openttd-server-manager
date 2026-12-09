// Package ini reads, edits and writes OpenTTD configuration files (openttd.cfg,
// private.cfg and secrets.cfg) and generates the initial set for a new server.
//
// The parser is lossless: section order, comments, blank lines and the raw lines
// of list sections such as [bans] are kept verbatim. Only the lines that are
// explicitly edited are rewritten. Line endings are normalised to "\n" and a
// leading UTF-8 byte order mark is dropped.
//
// Lookups mirror OpenTTD's own loader: names are case sensitive and, when a
// section or key occurs more than once, the first occurrence wins.
package ini

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxLineLen is the longest line, in bytes and without its newline, that OpenTTD
// reads in one piece. It uses a 1024 byte fgets buffer, so the tail of a longer
// line would be parsed as a line of its own.
const maxLineLen = 1022

// whitespace is the set of characters OpenTTD trims around every line.
const whitespace = " \t\r\n\v\f"

const utf8BOM = "\ufeff"

// ErrInvalidEntry reports a section, key, value or line that cannot be written
// to an INI file without changing its structure.
var ErrInvalidEntry = errors.New("invalid ini entry")

// listSections are the sections OpenTTD reads as plain lists.
var listSections = []string{
	"admin_authorized_keys",
	"bans",
	"newgrf",
	"newgrf-static",
	"rcon_authorized_keys",
	"server_authorized_keys",
	"server_bind_addresses",
	"servers",
	"settings_authorized_keys", // JGRPP only
}

// File is an in-memory INI file. The zero value is an empty file ready to use.
// A File is not safe for concurrent modification.
type File struct {
	preamble []line // lines before the first section header
	sections []*section
}

type section struct {
	name   string
	header string // header line, verbatim
	lines  []line
}

type line struct {
	raw   string // the line as it is written out
	key   string
	value string
	isKV  bool
}

// isContent reports whether the line is neither blank nor a comment.
func (l line) isContent() bool {
	t := strings.Trim(l.raw, whitespace)
	return t != "" && t[0] != '#' && t[0] != ';'
}

// New returns an empty File.
func New() *File {
	return &File{}
}

// Parse reads an INI file from r.
func Parse(r io.Reader) (*File, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read ini: %w", err)
	}

	f := New()
	text := strings.TrimPrefix(string(data), utf8BOM)
	if text == "" {
		return f, nil
	}

	var current *section
	for _, raw := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		raw = strings.TrimSuffix(raw, "\r")
		if name, ok := parseHeader(raw); ok {
			current = &section{name: name, header: raw}
			f.sections = append(f.sections, current)
			continue
		}
		if current == nil {
			f.preamble = append(f.preamble, line{raw: raw})
			continue
		}
		current.lines = append(current.lines, parseLine(current.name, raw))
	}
	return f, nil
}

// LoadFile parses the INI file at path. A missing file yields an error that
// matches os.ErrNotExist.
func LoadFile(path string) (*File, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open ini file: %w", err)
	}
	defer fh.Close() // read only: a close error cannot lose data

	f, err := Parse(fh)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return f, nil
}

func parseHeader(raw string) (string, bool) {
	t := strings.Trim(raw, whitespace)
	if !strings.HasPrefix(t, "[") {
		return "", false
	}
	name, _, found := strings.Cut(t[1:], "]")
	return name, found
}

// parseLine splits a line into key and value the way OpenTTD does: the key ends
// at the first '=', space or tab (or at the closing quote of a quoted key), and
// the whole run of those separators is skipped. Lines of list sections without a
// '=' stay raw, as does any line consisting of a single word.
func parseLine(sectionName, raw string) line {
	l := line{raw: raw}
	if !l.isContent() {
		return l
	}
	t := strings.Trim(raw, whitespace)
	hasEquals := strings.Contains(t, "=")
	if !hasEquals && slices.Contains(listSections, sectionName) {
		return l
	}

	const separators = "= \t"
	var key, rest string
	if quoted, ok := strings.CutPrefix(t, `"`); ok {
		var found bool
		if key, rest, found = strings.Cut(quoted, `"`); !found {
			return l
		}
	} else {
		end := strings.IndexAny(t, separators)
		if end < 0 {
			return l
		}
		key, rest = t[:end], t[end:]
	}
	if key == "" {
		return l
	}
	l.key, l.value, l.isKV = key, strings.TrimLeft(rest, separators), true
	return l
}

func (f *File) find(name string) *section {
	for _, s := range f.sections {
		if s.name == name {
			return s
		}
	}
	return nil
}

func (s *section) indexOf(key string) int {
	return slices.IndexFunc(s.lines, func(l line) bool { return l.isKV && l.key == key })
}

// insertionPoint is where new lines go: after the last content line, so that
// blank lines and comments introducing the next section stay at the end. A
// section without content gets them after the comments below its header.
func (s *section) insertionPoint() int {
	for i := len(s.lines) - 1; i >= 0; i-- {
		if s.lines[i].isContent() {
			return i + 1
		}
	}
	i := 0
	for i < len(s.lines) && strings.Trim(s.lines[i].raw, whitespace) != "" {
		i++
	}
	return i
}

// addSection appends an empty section, separated by a blank line.
func (f *File) addSection(name string) *section {
	last := &f.preamble
	if n := len(f.sections); n > 0 {
		last = &f.sections[n-1].lines
	}
	nonEmpty := len(f.sections) > 0 || len(f.preamble) > 0
	endsBlank := len(*last) > 0 && strings.Trim((*last)[len(*last)-1].raw, whitespace) == ""
	if nonEmpty && !endsBlank {
		*last = append(*last, line{})
	}
	s := &section{name: name, header: "[" + name + "]"}
	f.sections = append(f.sections, s)
	return s
}

// Get returns the value of key in section exactly as written, including any
// surrounding quotes (see Unquote). Surrounding whitespace is not part of it.
func (f *File) Get(sectionName, key string) (string, bool) {
	s := f.find(sectionName)
	if s == nil {
		return "", false
	}
	i := s.indexOf(key)
	if i < 0 {
		return "", false
	}
	return s.lines[i].value, true
}

// Set updates key in place, appends it to the section, or creates the section at
// the end of the file. The value is written verbatim; use Quote for free text.
//
// Input that could alter the structure of the file (line breaks, control
// characters, section or comment syntax in names, over-long lines) is rejected
// with an error matching ErrInvalidEntry, and the file is left unchanged.
// Errors never contain the value.
func (f *File) Set(sectionName, key, value string) error {
	if err := validateSectionName(sectionName); err != nil {
		return err
	}
	if err := validateKey(key); err != nil {
		return err
	}
	if err := validateText(value); err != nil {
		return fmt.Errorf("%w: value of %s.%s %w", ErrInvalidEntry, sectionName, key, err)
	}

	written := key
	if strings.Contains(key, " ") {
		written = `"` + key + `"`
	}
	raw := written + " = " + value
	if len(raw) > maxLineLen {
		return fmt.Errorf("%w: line for %s.%s exceeds %d bytes", ErrInvalidEntry, sectionName, key, maxLineLen)
	}
	// Surrounding whitespace is insignificant, so keep Get consistent with what a
	// reload of the file would return.
	updated := parseLine(sectionName, raw)

	s := f.find(sectionName)
	if s == nil {
		s = f.addSection(sectionName)
	}
	if i := s.indexOf(key); i >= 0 {
		s.lines[i] = updated
		return nil
	}
	s.lines = slices.Insert(s.lines, s.insertionPoint(), updated)
	return nil
}

// SetRawLines replaces the content lines of a list section such as
// [server_bind_addresses] or [bans], keeping its comments and blank lines. The
// section is created if missing. Invalid lines are rejected as in Set.
func (f *File) SetRawLines(sectionName string, lines []string) error {
	if err := validateSectionName(sectionName); err != nil {
		return err
	}
	added := make([]line, 0, len(lines))
	for _, raw := range lines {
		if err := validateText(raw); err != nil {
			return fmt.Errorf("%w: line in [%s] %w", ErrInvalidEntry, sectionName, err)
		}
		l := parseLine(sectionName, raw)
		if !l.isContent() || strings.HasPrefix(strings.Trim(raw, whitespace), "[") || len(raw) > maxLineLen {
			return fmt.Errorf("%w: line in [%s] is empty, too long, or looks like a comment or section header", ErrInvalidEntry, sectionName)
		}
		added = append(added, l)
	}

	s := f.find(sectionName)
	if s == nil {
		s = f.addSection(sectionName)
	}
	at := slices.IndexFunc(s.lines, line.isContent)
	if at < 0 {
		at = s.insertionPoint()
	}
	s.lines = slices.DeleteFunc(s.lines, line.isContent)
	// Nothing before the first content line was removed, so at is still valid.
	s.lines = slices.Insert(s.lines, at, added...)
	return nil
}

// Delete removes every occurrence of key from the section and reports whether
// anything was removed.
func (f *File) Delete(sectionName, key string) bool {
	removed := false
	for _, s := range f.sections {
		if s.name != sectionName {
			continue
		}
		before := len(s.lines)
		s.lines = slices.DeleteFunc(s.lines, func(l line) bool { return l.isKV && l.key == key })
		removed = removed || len(s.lines) != before
	}
	return removed
}

// HasSection reports whether the section exists.
func (f *File) HasSection(sectionName string) bool {
	return f.find(sectionName) != nil
}

// Sections returns the section names in file order, without duplicates.
func (f *File) Sections() []string {
	names := make([]string, 0, len(f.sections))
	for _, s := range f.sections {
		if !slices.Contains(names, s.name) {
			names = append(names, s.name)
		}
	}
	return names
}

// SectionValues returns a copy of the key/value pairs of a section. It is empty,
// never nil, if the section does not exist.
func (f *File) SectionValues(sectionName string) map[string]string {
	values := map[string]string{}
	s := f.find(sectionName)
	if s == nil {
		return values
	}
	for _, l := range s.lines {
		if _, seen := values[l.key]; l.isKV && !seen {
			values[l.key] = l.value
		}
	}
	return values
}

// RawLines returns the content lines (everything but comments and blank lines)
// of a section, verbatim and in order.
func (f *File) RawLines(sectionName string) []string {
	s := f.find(sectionName)
	if s == nil {
		return nil
	}
	var lines []string
	for _, l := range s.lines {
		if l.isContent() {
			lines = append(lines, l.raw)
		}
	}
	return lines
}

// Bytes serialises the file.
func (f *File) Bytes() []byte {
	var b bytes.Buffer
	write := func(s string) {
		b.WriteString(s)
		b.WriteByte('\n')
	}
	for _, l := range f.preamble {
		write(l.raw)
	}
	for _, s := range f.sections {
		write(s.header)
		for _, l := range s.lines {
			write(l.raw)
		}
	}
	return b.Bytes()
}

// String serialises the file. Beware that for secrets.cfg this includes the
// passwords: do not log it.
func (f *File) String() string {
	return string(f.Bytes())
}

// WriteFile atomically replaces path with the serialised file, creating parent
// directories as needed. The file gets exactly the permissions perm (on Windows
// only the read-only bit is honoured), also while it is being written.
func (f *File) WriteFile(path string, perm os.FileMode) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create directory for %s: %w", path, err)
	}

	// CreateTemp creates the file with mode 0600.
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", path, err)
	}
	closed, renamed := false, false
	defer func() {
		if renamed {
			return
		}
		if !closed {
			if cerr := tmp.Close(); cerr != nil {
				err = errors.Join(err, fmt.Errorf("close temp file: %w", cerr))
			}
		}
		if rerr := os.Remove(tmp.Name()); rerr != nil {
			err = errors.Join(err, fmt.Errorf("remove temp file: %w", rerr))
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		return fmt.Errorf("set permissions of %s: %w", path, err)
	}
	if _, err := tmp.Write(f.Bytes()); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("sync %s: %w", path, err)
	}
	closed = true
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	renamed = true

	if err := syncDir(dir); err != nil {
		return fmt.Errorf("sync directory of %s: %w", path, err)
	}
	return nil
}

// syncDir makes a rename in dir durable. Windows cannot sync directories.
func syncDir(dir string) (err error) {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, d.Close()) }()
	return d.Sync()
}

// Quote returns value in the form that OpenTTD reads back unchanged. OpenTTD
// trims lines, skips any '=' and blanks before a value and strips one pair of
// quotes; there is no escaping. Values affected by that are wrapped in quotes,
// all others are returned as they are.
func Quote(value string) string {
	if value == "" ||
		(!strings.ContainsRune(`"= `+"\t", rune(value[0])) && strings.TrimRight(value, whitespace) == value) {
		return value
	}
	return `"` + value + `"`
}

// Unquote interprets a value returned by Get the way OpenTTD does, removing a
// leading quote and the matching trailing one.
func Unquote(value string) string {
	rest, ok := strings.CutPrefix(value, `"`)
	if !ok {
		return value
	}
	return strings.TrimSuffix(rest, `"`)
}

// validateText rejects text that cannot be part of a single line.
func validateText(s string) error {
	if !utf8.ValidString(s) {
		return errors.New("is not valid UTF-8")
	}
	if strings.ContainsFunc(s, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }) {
		return errors.New("contains a line break or control character")
	}
	return nil
}

func validateName(name, forbidden string) error {
	if name == "" {
		return errors.New("is empty")
	}
	if err := validateText(name); err != nil {
		return err
	}
	if strings.Trim(name, whitespace) != name || strings.ContainsRune(name, '\t') {
		return errors.New("has surrounding whitespace or a tab")
	}
	if strings.ContainsAny(name, forbidden) {
		return fmt.Errorf("contains one of %q", forbidden)
	}
	return nil
}

func validateSectionName(name string) error {
	if err := validateName(name, "[]="); err != nil {
		return fmt.Errorf("%w: section name %q %w", ErrInvalidEntry, name, err)
	}
	return nil
}

// validateKey allows brackets inside a key, because OpenTTD has keys such as
// town_noise_population[0], but not at its start where they open a section.
func validateKey(key string) error {
	err := validateName(key, `="`)
	if err == nil && strings.ContainsRune("[#;", rune(key[0])) {
		err = errors.New("starts like a section header or comment")
	}
	if err != nil {
		return fmt.Errorf("%w: key %q %w", ErrInvalidEntry, key, err)
	}
	return nil
}
