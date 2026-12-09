package settings

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"openttd-server-manager/internal/openttd/ini"
)

const (
	// maxRawBytes is the largest configuration file accepted from a user.
	maxRawBytes = 512 << 10
	// maxRawLineBytes is the longest line OpenTTD reads in one piece, as in
	// package ini.
	maxRawLineBytes = 1022

	// iniWhitespace is what OpenTTD trims around every line.
	iniWhitespace = " \t\r\n\v\f"
)

// secretKeys may only ever appear in secrets.cfg. The last four exist in JGRPP
// only; they are refused for any flavor, since a hand-edited file can be copied
// to a server of the other one.
var secretKeys = []string{
	"server_password",
	"rcon_password",
	"admin_password",
	"client_secret_key",
	"server_invite_code_secret",
	"settings_password",
	"default_company_pass",
	"company_password_storage_token",
	"company_password_storage_secret",
}

// protectedKeys are the [network] keys of openttd.cfg owned by the manager.
var protectedKeys = []string{
	"server_port",
	"server_admin_port",
	"server_admin_chat",
	"allow_insecure_admin_login",
}

// ValidateRawINI checks the complete new content of openttd.cfg or private.cfg
// as edited by a user, and returns it parsed. current holds the configuration
// being replaced; it is required for openttd.cfg and is not modified.
//
// Edits that are not allowed (any other file, a secret in the content, a change
// to a manager-owned setting) yield an error matching ErrForbiddenConfig;
// content OpenTTD could not read as intended yields one matching
// ErrInvalidSetting. Errors never contain values from the content.
func ValidateRawINI(file ConfigFile, content string, current *ini.ServerConfigs) (*ini.File, error) {
	if file != FileMain && file != FilePrivate {
		return nil, fmt.Errorf("%w: %q cannot be edited, only %s and %s can", ErrForbiddenConfig, file, FileMain, FilePrivate)
	}
	if len(content) > maxRawBytes {
		return nil, fmt.Errorf("%w: %s exceeds %d KiB", ErrInvalidSetting, file, maxRawBytes>>10)
	}
	if !utf8.ValidString(content) {
		return nil, fmt.Errorf("%w: %s is not valid UTF-8", ErrInvalidSetting, file)
	}
	lines := strings.Split(strings.TrimPrefix(content, "\ufeff"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
		if err := checkRawLine(lines[i]); err != nil {
			return nil, fmt.Errorf("%w: %s line %d %w", ErrInvalidSetting, file, i+1, err)
		}
	}

	parsed, err := ini.Parse(strings.NewReader(content))
	if err != nil {
		return nil, fmt.Errorf("%w: parse %s: %w", ErrInvalidSetting, file, err)
	}
	if err := checkNoSecrets(file, lines); err != nil {
		return nil, err
	}
	if file == FilePrivate {
		if current == nil || current.Private == nil {
			return nil, fmt.Errorf("%w: the current %s is needed to check manager-owned settings", ErrForbiddenConfig, file)
		}
		if !slices.Equal(current.Private.RawLines("server_bind_addresses"), parsed.RawLines("server_bind_addresses")) {
			return nil, fmt.Errorf("%w: [server_bind_addresses] is managed by the server manager and must not be changed or removed", ErrForbiddenConfig)
		}
		if err := checkNoLoopbackBan(parsed.RawLines("bans")); err != nil {
			return nil, err
		}
		return parsed, nil
	}
	for _, key := range append([]string{"ini_version"}, protectedKeys...) {
		if err := checkNoBareKey(file, lines, key); err != nil {
			return nil, err
		}
	}

	version, _ := parsed.Get("version", "ini_version")
	if n, err := strconv.ParseUint(ini.Unquote(version), 10, 32); err != nil || n < 1 {
		return nil, fmt.Errorf("%w: %s needs [version] ini_version of at least 1, otherwise OpenTTD ignores %s and %s",
			ErrInvalidSetting, file, FilePrivate, FileSecrets)
	}
	if current == nil || current.Main == nil {
		return nil, fmt.Errorf("%w: the current %s is needed to check manager-owned settings", ErrForbiddenConfig, file)
	}
	for _, key := range protectedKeys {
		oldValue, hadKey := current.Main.Get("network", key)
		newValue, hasKey := parsed.Get("network", key)
		if hadKey != hasKey || ini.Unquote(oldValue) != ini.Unquote(newValue) {
			return nil, fmt.Errorf("%w: network.%s is managed by the server manager and must not be changed or removed", ErrForbiddenConfig, key)
		}
	}
	return parsed, nil
}

// checkRawLine rejects lines that OpenTTD would not read as written.
func checkRawLine(line string) error {
	if len(line) > maxRawLineBytes {
		return fmt.Errorf("exceeds %d bytes", maxRawLineBytes)
	}
	if strings.ContainsRune(line, 0) {
		return errors.New("contains a NUL byte")
	}
	// OpenTTD starts a section even if the closing bracket is missing, which
	// package ini would not notice.
	if t := strings.Trim(line, iniWhitespace); strings.HasPrefix(t, "[") && !strings.Contains(t, "]") {
		return errors.New("has a section header without a closing bracket")
	}
	return nil
}

// checkNoBareKey rejects a line consisting of nothing but key, possibly after an
// opening quote. OpenTTD reads it as that key without a value, hiding any later
// assignment, while package ini does not see a key at all.
func checkNoBareKey(file ConfigFile, lines []string, key string) error {
	for i, line := range lines {
		if strings.TrimPrefix(strings.Trim(line, iniWhitespace), `"`) == key {
			return fmt.Errorf("%w: %s line %d names %s without a value, which would override it", ErrForbiddenConfig, file, i+1, key)
		}
	}
	return nil
}

// checkNoLoopbackBan refuses [bans] entries covering 127.0.0.1, because OpenTTD
// applies its ban list to the local admin port as well.
func checkNoLoopbackBan(entries []string) error {
	loopback := netip.AddrFrom4([4]byte{127, 0, 0, 1})
	for _, raw := range entries {
		entry := strings.Trim(raw, iniWhitespace)
		if quoted, ok := strings.CutPrefix(entry, `"`); ok {
			if key, _, found := strings.Cut(quoted, `"`); found {
				entry = key
			} else {
				entry = quoted
			}
		} else if end := strings.IndexAny(entry, "= \t"); end >= 0 {
			entry = entry[:end]
		}
		if prefix, err := netip.ParsePrefix(entry); err == nil {
			covers := prefix.Contains(loopback)
			if prefix.Bits() == 0 {
				covers = prefix.Addr().Unmap() == loopback
			}
			if covers {
				return fmt.Errorf("%w: [bans] entry %q covers 127.0.0.1, which would block the manager's admin connection", ErrForbiddenConfig, entry)
			}
			continue
		}
		if addr, err := netip.ParseAddr(entry); err == nil && addr.Unmap() == loopback {
			return fmt.Errorf("%w: [bans] entry %q covers 127.0.0.1, which would block the manager's admin connection", ErrForbiddenConfig, entry)
		}
	}
	return nil
}

// checkNoSecrets looks at every line, so that secrets cannot hide in a repeated
// section, which OpenTTD ignores but the file would still disclose.
func checkNoSecrets(file ConfigFile, lines []string) error {
	for i, line := range lines {
		for _, key := range secretKeys {
			if !strings.Contains(line, key) {
				continue
			}
			// Read the line the way it would be read inside a section.
			probe, err := ini.Parse(strings.NewReader("[network]\n" + line))
			if err != nil {
				return fmt.Errorf("%w: parse %s line %d: %w", ErrInvalidSetting, file, i+1, err)
			}
			if v, ok := probe.Get("network", key); ok && ini.Unquote(v) != "" {
				return fmt.Errorf("%w: %s line %d sets %s, which belongs in %s only", ErrForbiddenConfig, file, i+1, key, FileSecrets)
			}
		}
	}
	return nil
}
