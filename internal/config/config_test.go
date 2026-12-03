package config

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func env(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := load(env(nil))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := Config{
		ListenAddr:     ":8080",
		DataDir:        "./data",
		OpenTTDBin:     "openttd",
		PortRangeStart: 3979,
		PortRangeEnd:   3999,
		LogLevel:       "info",
	}
	if cfg != want {
		t.Fatalf("got %+v, want %+v", cfg, want)
	}
}

func TestLoadFromEnvironment(t *testing.T) {
	values := map[string]string{
		"LISTEN_ADDR":      "127.0.0.1:9000",
		"DATA_DIR":         "/srv/data",
		"OPENTTD_BIN":      "/usr/games/openttd",
		"PORT_RANGE_START": "5000",
		"PORT_RANGE_END":   "5000",
		"LOG_LEVEL":        "DEBUG",
		"ADMIN_USER":       "root",
		"ADMIN_PASSWORD":   " s3cret ",
	}
	for k, v := range values {
		t.Setenv(k, v)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Config{
		ListenAddr:     "127.0.0.1:9000",
		DataDir:        "/srv/data",
		OpenTTDBin:     "/usr/games/openttd",
		PortRangeStart: 5000,
		PortRangeEnd:   5000,
		LogLevel:       "debug",
		AdminUser:      "root",
		AdminPassword:  " s3cret ",
	}
	if cfg != want {
		t.Fatalf("got %+v, want %+v", cfg, want)
	}
}

func TestLoadInvalid(t *testing.T) {
	tests := map[string]map[string]string{
		"non numeric port": {"PORT_RANGE_START": "abc"},
		"zero port":        {"PORT_RANGE_START": "0"},
		"negative port":    {"PORT_RANGE_START": "-1"},
		"port too high":    {"PORT_RANGE_END": "65536"},
		"inverted range":   {"PORT_RANGE_START": "4000", "PORT_RANGE_END": "3999"},
		"bad log level":    {"LOG_LEVEL": "verbose"},
	}
	for name, values := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := load(env(values)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestSlogLevel(t *testing.T) {
	tests := map[string]slog.Level{
		"debug": slog.LevelDebug,
		"info":  slog.LevelInfo,
		"warn":  slog.LevelWarn,
		"error": slog.LevelError,
		"bogus": slog.LevelInfo,
	}
	for in, want := range tests {
		if got := (Config{LogLevel: in}).SlogLevel(); got != want {
			t.Errorf("SlogLevel(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestLogValueRedactsPassword(t *testing.T) {
	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("cfg", "config", Config{AdminPassword: "hunter2"})
	if out := buf.String(); strings.Contains(out, "hunter2") || !strings.Contains(out, "[redacted]") {
		t.Fatalf("password not redacted: %s", out)
	}
}

func TestDirsAndEnsureDirs(t *testing.T) {
	root := filepath.Join(t.TempDir(), "nested", "data")
	cfg := Config{DataDir: root}

	if got, want := cfg.DBPath(), filepath.Join(root, "manager.db"); got != want {
		t.Errorf("DBPath = %q, want %q", got, want)
	}
	// Calling twice must be harmless.
	for range 2 {
		if err := cfg.EnsureDirs(); err != nil {
			t.Fatalf("EnsureDirs: %v", err)
		}
	}
	for _, dir := range []string{root, cfg.ServersDir(), cfg.SharedDir()} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Errorf("%q is not a directory: %v", dir, err)
		}
	}
}

func TestEnsureDirsFailsOnFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (Config{DataDir: file}).EnsureDirs(); err == nil {
		t.Fatal("expected an error")
	}
}
