package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// openttdWhitespace is what OpenTTD trims from both ends of a server name.
const openttdWhitespace = " \t\v\f\r"

// mangledByOpenTTD reports the private use code points OpenTTD reserves for its
// own string control codes and replaces in any text it reads.
func mangledByOpenTTD(r rune) bool {
	return r >= 0xE000 && r <= 0xE2FF
}

// normalize checks a new value for d and returns it as bool, int or string.
// Its errors do not name the setting and never contain a password.
func normalize(d SettingDef, v any) (any, error) {
	if v == nil {
		return nil, errors.New("value must not be null")
	}
	switch d.Type {
	case TypeBool:
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("value must be a boolean, got %T", v)
		}
		return b, nil
	case TypeInt:
		return normalizeInt(d, v)
	}

	s, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("value must be a string, got %T", v)
	}
	switch d.Type {
	case TypeEnum:
		if !hasOption(d, s) {
			values := make([]string, len(d.Options))
			for i, o := range d.Options {
				values[i] = o.Value
			}
			return nil, fmt.Errorf("value must be one of %s, got %q", strings.Join(values, ", "), s)
		}
		return s, nil
	case TypeString, TypePassword:
		return normalizeText(d, s)
	}
	return nil, fmt.Errorf("unsupported value type %q", d.Type)
}

func normalizeInt(d SettingDef, v any) (any, error) {
	var n int64
	outOfRange := func() error {
		if d.AllowZero {
			return fmt.Errorf("value must be 0 or between %d and %d, got %v", *d.Min, *d.Max, v)
		}
		return fmt.Errorf("value must be between %d and %d, got %v", *d.Min, *d.Max, v)
	}
	inRange := func(x int64) bool {
		return (d.AllowZero && x == 0) || (x >= int64(*d.Min) && x <= int64(*d.Max))
	}
	fromFloat := func(f float64) error {
		if f != math.Trunc(f) { // also true for NaN
			return fmt.Errorf("value must be a whole number, got %v", f)
		}
		if !(d.AllowZero && f == 0) && (f < float64(*d.Min) || f > float64(*d.Max)) {
			return outOfRange()
		}
		n = int64(f)
		return nil
	}

	switch x := v.(type) {
	case int:
		n = int64(x)
	case int32:
		n = int64(x)
	case int64:
		n = x
	case float64: // what encoding/json produces
		if err := fromFloat(x); err != nil {
			return nil, err
		}
	case json.Number:
		i, err := x.Int64()
		if err == nil {
			n = i
			break
		}
		f, err := x.Float64()
		if err != nil {
			return nil, errors.New("value must be a number")
		}
		if err := fromFloat(f); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("value must be a whole number, got %T", v)
	}

	if !inRange(n) {
		return nil, outOfRange()
	}
	if d.Step != nil && n%int64(*d.Step) != 0 {
		return nil, fmt.Errorf("value must be a multiple of %d, got %d", *d.Step, n)
	}
	return int(n), nil
}

// normalizeText checks free text. It has to survive both the configuration file
// and, for live changes, the quoting of OpenTTD's console.
func normalizeText(d SettingDef, s string) (any, error) {
	if !utf8.ValidString(s) {
		return nil, errors.New("value is not valid UTF-8")
	}
	if strings.ContainsFunc(s, unicode.IsControl) {
		return nil, errors.New("value must not contain line breaks, tabs or other control characters")
	}
	if strings.ContainsFunc(s, mangledByOpenTTD) {
		return nil, errors.New("value contains a character that OpenTTD does not keep (U+E000 to U+E2FF)")
	}
	if d.Type == TypeString {
		s = strings.Trim(s, openttdWhitespace)
		if s == "" {
			return nil, errors.New("value must not be empty")
		}
	}
	if len(s) > d.MaxBytes {
		return nil, fmt.Errorf("value must be at most %d bytes", d.MaxBytes)
	}
	// OpenTTD treats a lone asterisk as "no password".
	if d.Type == TypePassword && s == "*" {
		return nil, errors.New(`value must not be "*"; use an empty value to remove the password`)
	}
	// The console only knows the escape \" : a final backslash would swallow the
	// closing quote.
	if strings.HasSuffix(s, `\`) {
		return nil, errors.New("value must not end with a backslash")
	}
	return s, nil
}

func hasOption(d SettingDef, value string) bool {
	return slices.ContainsFunc(d.Options, func(o EnumOption) bool { return o.Value == value })
}

// loadedValue returns what OpenTTD makes of the unquoted value s of a
// non-sensitive setting in a configuration file. A number beyond the limits,
// such as one written for a release with wider ones, becomes the nearest limit.
// Anything else that is not valid becomes the default.
func loadedValue(d SettingDef, s string) any {
	if v, ok := parseStored(d, s); ok {
		return v
	}
	if n, err := strconv.Atoi(s); err == nil {
		switch {
		case d.Type == TypeInt && n < *d.Min && d.Step == nil:
			return *d.Min
		case d.Type == TypeInt && n > *d.Max:
			return *d.Max
		case d.ID == idMapX || d.ID == idMapY:
			// The only numbers offered as options; see mapSizes.
			first, last := d.Options[0].Value, d.Options[len(d.Options)-1].Value
			if largest, _ := strconv.Atoi(last); n > largest {
				return last
			}
			return first
		}
	}
	return d.Default
}

// parseStored interprets the unquoted value of a non-sensitive setting as found
// in a configuration file, and reports whether it is valid.
func parseStored(d SettingDef, s string) (any, bool) {
	switch d.Type {
	case TypeBool:
		// The spellings OpenTTD accepts.
		switch s {
		case "true", "on", "1":
			return true, true
		case "false", "off", "0":
			return false, true
		}
		return nil, false
	case TypeInt:
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, false
		}
		v, err := normalizeInt(d, n)
		return v, err == nil
	case TypeEnum:
		if hasOption(d, s) {
			return s, true
		}
		// OpenTTD also accepts the position of a named value, e.g. 1 for arctic.
		// Options that are numbers themselves (which may be negative or have
		// gaps, like -2 or 64) are matched above, never by position.
		if _, err := strconv.Atoi(d.Options[0].Value); err != nil && !d.literal {
			if i, err := strconv.Atoi(s); err == nil && i >= 0 && i < len(d.Options) {
				return d.Options[i].Value, true
			}
		}
		return nil, false
	case TypeString:
		return s, utf8.ValidString(s) && strings.Trim(s, openttdWhitespace) != ""
	}
	return nil, false
}

// plain formats a normalized value without any quoting.
func plain(v any) string {
	switch x := v.(type) {
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case string:
		return x
	}
	return ""
}

// consoleCommand builds the console command that changes d to the normalized
// value v on a running server.
//
// The console splits its line at blanks unless they are inside double quotes,
// where only \" is an escape, so the values with spaces of some enums (such as
// "end of line only") must be quoted. OpenTTD then matches the name of an enum
// value exactly, so the quotes are the only difference with the value in the
// configuration file, which needs none: the loader keeps the rest of the line.
func consoleCommand(d SettingDef, v any) string {
	arg := plain(v)
	switch {
	case d.Type == TypePassword && arg == "":
		arg = "*"
	case d.Type == TypeString || d.Type == TypePassword:
		arg = `"` + strings.ReplaceAll(arg, `"`, `\"`) + `"`
	case d.Type == TypeEnum && (arg == "" || strings.ContainsAny(arg, " \t")):
		arg = `"` + arg + `"`
	}
	return "setting " + d.ID + " " + arg
}
