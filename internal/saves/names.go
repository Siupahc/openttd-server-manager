package saves

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	extSave     = ".sav"
	extScenario = ".scn"
)

// maxNameBytes is the longest accepted filename, extension included.
const maxNameBytes = 128

// forbiddenNameChars cannot appear in a filename: path separators, the drive and
// stream separator, and the characters that end a quoted OpenTTD console
// argument or a command.
const forbiddenNameChars = `/\:";`

// forbiddenConsoleChars are additionally refused for names that are sent to the
// OpenTTD console.
const forbiddenConsoleChars = "'`$%"

// reservedStems are the Windows device names.
var reservedStems = []string{
	"CON", "PRN", "AUX", "NUL",
	"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
	"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
}

// ValidateFilename checks that name is a safe, flat savegame or scenario
// filename ending in wantExt, which is ".sav" or ".scn". The extension is
// matched case sensitively: callers accepting user input normalise it first.
// Errors match ErrInvalidName.
func ValidateFilename(name string, wantExt string) error {
	invalid := func(reason string) error {
		return fmt.Errorf("%w: %q %s", ErrInvalidName, name, reason)
	}
	switch {
	case wantExt != extSave && wantExt != extScenario:
		return invalid(fmt.Sprintf("cannot have the unsupported extension %q", wantExt))
	case name == "":
		return invalid("is empty")
	case len(name) > maxNameBytes:
		return invalid(fmt.Sprintf("is longer than %d bytes", maxNameBytes))
	case !utf8.ValidString(name):
		return invalid("is not valid UTF-8")
	case strings.ContainsFunc(name, isLineOrControl):
		return invalid("contains a control character or line break")
	case strings.ContainsAny(name, forbiddenNameChars):
		return invalid("contains one of " + forbiddenNameChars)
	case strings.TrimSpace(name) != name:
		return invalid("has leading or trailing whitespace")
	case strings.HasPrefix(name, "."):
		return invalid("starts with a dot")
	}
	stem, ok := strings.CutSuffix(name, wantExt)
	if !ok || stem == "" {
		return invalid("is not a name followed by " + wantExt)
	}
	// Windows ignores trailing dots and spaces when matching device names.
	device := strings.TrimRight(stem, " .")
	if slices.ContainsFunc(reservedStems, func(r string) bool { return strings.EqualFold(r, device) }) {
		return invalid("is a reserved device name")
	}
	return nil
}

// ValidateSaveNowName turns user input into the argument of OpenTTD's "save"
// console command. Surrounding whitespace and any trailing ".sav" are removed,
// because OpenTTD appends the extension itself. It returns that stem and the
// canonical path of the savegame OpenTTD will write. The stem may contain
// spaces, so it must be double quoted in the command. Errors match
// ErrInvalidName.
func ValidateSaveNowName(raw string) (stem string, canonicalPath string, err error) {
	stem = strings.TrimSpace(raw)
	for {
		rest, ok := cutSuffixFold(stem, extSave)
		if !ok {
			break
		}
		stem = strings.TrimSpace(rest)
	}
	if stem == "" {
		return "", "", fmt.Errorf("%w: %q has no name", ErrInvalidName, raw)
	}
	if strings.ContainsAny(stem, forbiddenConsoleChars) {
		return "", "", fmt.Errorf("%w: %q contains one of %s", ErrInvalidName, raw, forbiddenConsoleChars)
	}
	canonicalPath = stem + extSave
	if err := ValidateFilename(canonicalPath, extSave); err != nil {
		return "", "", err
	}
	return stem, canonicalPath, nil
}

func isLineOrControl(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp)
}

// cutSuffixFold is strings.CutSuffix ignoring the case of an ASCII suffix.
func cutSuffixFold(s, suffix string) (string, bool) {
	at := len(s) - len(suffix)
	if at < 0 || !strings.EqualFold(s[at:], suffix) {
		return s, false
	}
	return s[:at], true
}

// compareNatural compares two names, ordering runs of digits by their numeric
// value so that "autosave10" sorts after "autosave9".
func compareNatural(a, b string) int {
	x, y := a, b
	for x != "" && y != "" {
		if isDigit(x[0]) && isDigit(y[0]) {
			var m, n string
			m, x = cutDigits(x)
			n, y = cutDigits(y)
			m, n = strings.TrimLeft(m, "0"), strings.TrimLeft(n, "0")
			if len(m) != len(n) {
				return len(m) - len(n)
			}
			if c := strings.Compare(m, n); c != 0 {
				return c
			}
			continue
		}
		if x[0] != y[0] {
			return int(x[0]) - int(y[0])
		}
		x, y = x[1:], y[1:]
	}
	if c := len(x) - len(y); c != 0 {
		return c
	}
	return strings.Compare(a, b) // equal apart from leading zeros
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func cutDigits(s string) (digits, rest string) {
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return s[:i], s[i:]
}
