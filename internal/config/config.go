// Package config loads the application configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Defaults for the supported environment variables.
const (
	DefaultListenAddr     = ":8080"
	DefaultDataDir        = "./data"
	DefaultOpenTTDBin     = "openttd"
	DefaultPortRangeStart = 3979
	DefaultPortRangeEnd   = 3999
	DefaultLogLevel       = "info"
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
	LogLevel       string
	AdminUser      string
	AdminPassword  string
}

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

	cfg := Config{
		ListenAddr:     str("LISTEN_ADDR", DefaultListenAddr),
		DataDir:        str("DATA_DIR", DefaultDataDir),
		OpenTTDBin:     str("OPENTTD_BIN", DefaultOpenTTDBin),
		PortRangeStart: port("PORT_RANGE_START", DefaultPortRangeStart),
		PortRangeEnd:   port("PORT_RANGE_END", DefaultPortRangeEnd),
		LogLevel:       strings.ToLower(str("LOG_LEVEL", DefaultLogLevel)),
		AdminUser:      str("ADMIN_USER", ""),
		// Passwords are taken verbatim: surrounding spaces may be intentional.
		AdminPassword: getenv("ADMIN_PASSWORD"),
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
	if _, err := parseLevel(c.LogLevel); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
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

// LogValue implements slog.LogValuer and redacts the admin password.
func (c Config) LogValue() slog.Value {
	password := ""
	if c.AdminPassword != "" {
		password = "[redacted]"
	}
	return slog.GroupValue(
		slog.String("listenAddr", c.ListenAddr),
		slog.String("dataDir", c.DataDir),
		slog.String("openttdBin", c.OpenTTDBin),
		slog.Int("portRangeStart", c.PortRangeStart),
		slog.Int("portRangeEnd", c.PortRangeEnd),
		slog.String("logLevel", c.LogLevel),
		slog.String("adminUser", c.AdminUser),
		slog.String("adminPassword", password),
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

// EnsureDirs creates the data directory layout if it does not exist yet.
func (c Config) EnsureDirs() error {
	for _, dir := range []string{c.DataDir, c.ServersDir(), c.SharedDir()} {
		if err := os.MkdirAll(dir, dirPerm); err != nil {
			return fmt.Errorf("create directory %q: %w", dir, err)
		}
	}
	return nil
}
