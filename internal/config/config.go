// Package config loads the application configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Defaults for the supported environment variables.
const (
	DefaultListenAddr     = ":8979"
	DefaultDataDir        = "./data"
	DefaultOpenTTDBin     = "openttd"
	DefaultPortRangeStart = 3979
	DefaultPortRangeEnd   = 3999
	// The admin ports of the servers come from a range of their own, which is
	// only published to let other tools reach them.
	DefaultAdminPortRangeStart = 14000
	DefaultAdminPortRangeEnd   = 14999
	DefaultLogLevel            = "info"
)

const (
	dbFileName = "manager.db"
	maxPort    = 65535
	dirPerm    = 0o750
)

// Config is the runtime configuration of the manager.
type Config struct {
	ListenAddr     string
	DataDir        string
	OpenTTDBin     string
	PortRangeStart int
	PortRangeEnd   int
	// AdminPortRangeStart and AdminPortRangeEnd bound the admin ports assigned
	// to new servers (ADMIN_PORT_RANGE_START, ADMIN_PORT_RANGE_END). Ports of
	// the game range are skipped.
	AdminPortRangeStart int
	AdminPortRangeEnd   int
	LogLevel            string
	AdminUser           string
	AdminPassword       string
	// TrustedProxies are the reverse proxies whose X-Forwarded-For header is
	// believed (TRUSTED_PROXIES). Empty means that none is.
	TrustedProxies []netip.Prefix
	// UpdateCheckRepo is the GitHub "owner/repo" checked for newer releases of
	// the manager (UPDATE_CHECK_REPO). Empty falls back to the build-time repo.
	UpdateCheckRepo string
	// DisableUpdateCheck turns off the manager update check when true.
	DisableUpdateCheck bool
	// GitHubToken is an optional token (GITHUB_TOKEN) sent as a Bearer token to
	// the GitHub API, which raises its rate limit from 60 to 5000 requests per
	// hour. It needs no scope for public repositories.
	GitHubToken string
	// ARM64BuildsRepo is the GitHub "owner/repo" hosting the "arm64-builds"
	// release that linux/arm64 OpenTTD and JGRPP downloads come from
	// (ARM64_BUILDS_REPO). Empty falls back to the build-time repo.
	ARM64BuildsRepo string
	// OpenTTDBundledDir is the directory of the OpenTTD release bundled with the
	// container image (OPENTTD_BUNDLED_DIR), its binary at <dir>/openttd. When it
	// holds the default release, that release is copied into the versions
	// directory at startup, so that servers can be pinned to it and keep it
	// after an image update. Empty disables this.
	OpenTTDBundledDir string
}

// repoPattern matches a GitHub "owner/repo" name.
var repoPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)

// Load reads the configuration from the process environment and validates it.
func Load() (Config, error) {
	return load(os.Getenv)
}

// load builds a Config using getenv. Empty values fall back to the defaults.
func load(getenv func(string) string) (Config, error) {
	str := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}

	var errs []error
	port := func(key string, def int) int {
		raw := str(key, "")
		if raw == "" {
			return def
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %q is not an integer", key, raw))
			return def
		}
		return n
	}

	trustedProxies, err := parseTrustedProxies(str("TRUSTED_PROXIES", ""))
	if err != nil {
		errs = append(errs, err)
	}

	cfg := Config{
		ListenAddr:     str("LISTEN_ADDR", DefaultListenAddr),
		DataDir:        str("DATA_DIR", DefaultDataDir),
		OpenTTDBin:     str("OPENTTD_BIN", DefaultOpenTTDBin),
		PortRangeStart: port("PORT_RANGE_START", DefaultPortRangeStart),
		PortRangeEnd:   port("PORT_RANGE_END", DefaultPortRangeEnd),

		AdminPortRangeStart: port("ADMIN_PORT_RANGE_START", DefaultAdminPortRangeStart),
		AdminPortRangeEnd:   port("ADMIN_PORT_RANGE_END", DefaultAdminPortRangeEnd),

		LogLevel:  strings.ToLower(str("LOG_LEVEL", DefaultLogLevel)),
		AdminUser: str("ADMIN_USER", ""),
		// Passwords are taken verbatim: surrounding spaces may be intentional.
		AdminPassword:      getenv("ADMIN_PASSWORD"),
		TrustedProxies:     trustedProxies,
		UpdateCheckRepo:    str("UPDATE_CHECK_REPO", ""),
		DisableUpdateCheck: strings.EqualFold(str("DISABLE_UPDATE_CHECK", ""), "true") || str("DISABLE_UPDATE_CHECK", "") == "1",
		GitHubToken:        str("GITHUB_TOKEN", ""),
		ARM64BuildsRepo:    str("ARM64_BUILDS_REPO", ""),
		OpenTTDBundledDir:  str("OPENTTD_BUNDLED_DIR", ""),
	}
	if len(errs) > 0 {
		return Config{}, fmt.Errorf("parse config: %w", errors.Join(errs...))
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("validate config: %w", err)
	}
	return cfg, nil
}

// Validate reports every invalid setting at once.
func (c Config) Validate() error {
	var errs []error
	if c.ListenAddr == "" {
		errs = append(errs, errors.New("LISTEN_ADDR must not be empty"))
	}
	if c.DataDir == "" {
		errs = append(errs, errors.New("DATA_DIR must not be empty"))
	}
	if c.OpenTTDBin == "" {
		errs = append(errs, errors.New("OPENTTD_BIN must not be empty"))
	}
	if c.PortRangeStart <= 0 || c.PortRangeStart > maxPort {
		errs = append(errs, fmt.Errorf("PORT_RANGE_START %d must be between 1 and %d", c.PortRangeStart, maxPort))
	}
	if c.PortRangeEnd <= 0 || c.PortRangeEnd > maxPort {
		errs = append(errs, fmt.Errorf("PORT_RANGE_END %d must be between 1 and %d", c.PortRangeEnd, maxPort))
	}
	if c.PortRangeStart > c.PortRangeEnd {
		errs = append(errs, fmt.Errorf("PORT_RANGE_START %d must not exceed PORT_RANGE_END %d", c.PortRangeStart, c.PortRangeEnd))
	}
	// A zero admin range is one that was not set: the defaults.
	adminStart, adminEnd := c.AdminPortRange()
	switch {
	case adminStart <= 0 || adminStart > maxPort:
		errs = append(errs, fmt.Errorf("ADMIN_PORT_RANGE_START %d must be between 1 and %d", adminStart, maxPort))
	case adminEnd <= 0 || adminEnd > maxPort:
		errs = append(errs, fmt.Errorf("ADMIN_PORT_RANGE_END %d must be between 1 and %d", adminEnd, maxPort))
	case adminStart > adminEnd:
		errs = append(errs, fmt.Errorf("ADMIN_PORT_RANGE_START %d must not exceed ADMIN_PORT_RANGE_END %d", adminStart, adminEnd))
	case adminStart >= c.PortRangeStart && adminEnd <= c.PortRangeEnd:
		errs = append(errs, fmt.Errorf("admin ports %d-%d must not lie within the game ports %d-%d",
			adminStart, adminEnd, c.PortRangeStart, c.PortRangeEnd))
	}
	if _, err := parseLevel(c.LogLevel); err != nil {
		errs = append(errs, err)
	}
	for _, prefix := range c.TrustedProxies {
		if !prefix.IsValid() {
			errs = append(errs, errors.New("TRUSTED_PROXIES contains an invalid prefix"))
		}
	}
	if c.ARM64BuildsRepo != "" && !validRepo(c.ARM64BuildsRepo) {
		errs = append(errs, fmt.Errorf("ARM64_BUILDS_REPO %q must look like owner/repo", c.ARM64BuildsRepo))
	}
	return errors.Join(errs...)
}

// AdminPortRange returns the first and last admin port assigned to new servers.
// A Config that names none, such as one built by hand, gets the defaults.
func (c Config) AdminPortRange() (start, end int) {
	if c.AdminPortRangeStart == 0 && c.AdminPortRangeEnd == 0 {
		return DefaultAdminPortRangeStart, DefaultAdminPortRangeEnd
	}
	return c.AdminPortRangeStart, c.AdminPortRangeEnd
}

// validRepo reports whether s is a GitHub "owner/repo" name. The repository
// part may contain dots, but "." and ".." would escape the API path it is put in.
func validRepo(s string) bool {
	if !repoPattern.MatchString(s) {
		return false
	}
	_, repo, _ := strings.Cut(s, "/")
	return repo != "." && repo != ".."
}

// parseTrustedProxies parses a comma separated list of IP addresses and CIDR
// prefixes. A single address stands for the prefix holding only itself.
func parseTrustedProxies(raw string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	var errs []error
	for entry := range strings.SplitSeq(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		prefix, err := parseProxy(entry)
		if err != nil {
			errs = append(errs, fmt.Errorf("TRUSTED_PROXIES: %q: %w", entry, err))
			continue
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, errors.Join(errs...)
}

// parseProxy parses one entry of TRUSTED_PROXIES. IPv4-mapped IPv6 notation is
// converted to IPv4, which is what peer addresses are compared as.
func parseProxy(entry string) (netip.Prefix, error) {
	invalid := errors.New("not an IP address or CIDR prefix")
	if !strings.Contains(entry, "/") {
		addr, err := netip.ParseAddr(entry)
		if err != nil || addr.Zone() != "" {
			return netip.Prefix{}, invalid
		}
		addr = addr.Unmap()
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}
	prefix, err := netip.ParsePrefix(entry)
	if err != nil {
		return netip.Prefix{}, invalid
	}
	if addr := prefix.Addr(); addr.Is4In6() {
		const mappedBits = 96
		if prefix.Bits() < mappedBits {
			return netip.Prefix{}, errors.New("IPv4-mapped prefix must be at least /96")
		}
		prefix = netip.PrefixFrom(addr.Unmap(), prefix.Bits()-mappedBits)
	}
	return prefix.Masked(), nil
}

// SlogLevel returns the slog level matching LogLevel, defaulting to info.
func (c Config) SlogLevel() slog.Level {
	level, err := parseLevel(c.LogLevel)
	if err != nil {
		return slog.LevelInfo
	}
	return level
}

func parseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("LOG_LEVEL %q must be one of debug, info, warn, error", s)
	}
}

// LogValue implements slog.LogValuer and redacts the admin password and the
// GitHub token.
func (c Config) LogValue() slog.Value {
	password, token := "", ""
	if c.AdminPassword != "" {
		password = "[redacted]"
	}
	if c.GitHubToken != "" {
		token = "[redacted]"
	}
	return slog.GroupValue(
		slog.String("listenAddr", c.ListenAddr),
		slog.String("dataDir", c.DataDir),
		slog.String("openttdBin", c.OpenTTDBin),
		slog.Int("portRangeStart", c.PortRangeStart),
		slog.Int("portRangeEnd", c.PortRangeEnd),
		slog.Int("adminPortRangeStart", c.AdminPortRangeStart),
		slog.Int("adminPortRangeEnd", c.AdminPortRangeEnd),
		slog.String("logLevel", c.LogLevel),
		slog.String("adminUser", c.AdminUser),
		slog.String("adminPassword", password),
		slog.Any("trustedProxies", c.TrustedProxies),
		slog.String("githubToken", token),
		slog.String("arm64BuildsRepo", c.ARM64BuildsRepo),
		slog.String("openttdBundledDir", c.OpenTTDBundledDir),
	)
}

// DBPath is the location of the SQLite database.
func (c Config) DBPath() string {
	return filepath.Join(c.DataDir, dbFileName)
}

// ServersDir holds one directory per managed OpenTTD server.
func (c Config) ServersDir() string {
	return filepath.Join(c.DataDir, "servers")
}

// SharedDir holds assets shared between servers, such as basesets.
func (c Config) SharedDir() string {
	return filepath.Join(c.DataDir, "shared")
}

// NewGRFsDir holds the shared library of uploaded NewGRF files and archives.
func (c Config) NewGRFsDir() string {
	return filepath.Join(c.SharedDir(), "newgrf")
}

// VersionsDir holds downloaded OpenTTD release binaries.
func (c Config) VersionsDir() string {
	return filepath.Join(c.SharedDir(), "openttd")
}

// BackupsDir holds per-server backup archives.
func (c Config) BackupsDir() string {
	return filepath.Join(c.DataDir, "backups")
}

// EnsureDirs creates the data directory layout if it does not exist yet.
func (c Config) EnsureDirs() error {
	for _, dir := range []string{c.DataDir, c.ServersDir(), c.SharedDir(), c.NewGRFsDir(), c.VersionsDir(), c.BackupsDir()} {
		if err := os.MkdirAll(dir, dirPerm); err != nil {
			return fmt.Errorf("create directory %q: %w", dir, err)
		}
	}
	return nil
}
