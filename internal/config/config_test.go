package config

import (
	"bytes"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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
		ListenAddr:     ":8979",
		DataDir:        "./data",
		OpenTTDBin:     "openttd",
		PortRangeStart: 3979,
		PortRangeEnd:   3999,
		LogLevel:       "info",

		AdminPortRangeStart: 14000,
		AdminPortRangeEnd:   14999,
	}
	if !reflect.DeepEqual(cfg, want) {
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
		"TRUSTED_PROXIES":  "127.0.0.1,10.0.0.0/8",
		"GITHUB_TOKEN":     "  ghp_example  ",

		"ARM64_BUILDS_REPO": "  siupahc/openttd-server-manager  ",

		"OPENTTD_BUNDLED_DIR": " /opt/openttd ",

		"ADMIN_PORT_RANGE_START": "14100",
		"ADMIN_PORT_RANGE_END":   "14109",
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
		TrustedProxies: []netip.Prefix{
			netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("10.0.0.0/8"),
		},
		GitHubToken:     "ghp_example",
		ARM64BuildsRepo: "siupahc/openttd-server-manager",

		OpenTTDBundledDir: "/opt/openttd",

		AdminPortRangeStart: 14100,
		AdminPortRangeEnd:   14109,
	}
	if !reflect.DeepEqual(cfg, want) {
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

		"admin port not a number": {"ADMIN_PORT_RANGE_START": "abc"},
		"admin port zero":         {"ADMIN_PORT_RANGE_START": "0"},
		"admin port too high":     {"ADMIN_PORT_RANGE_END": "65536"},
		"admin range inverted":    {"ADMIN_PORT_RANGE_START": "14010", "ADMIN_PORT_RANGE_END": "14000"},
		"admin range in games":    {"ADMIN_PORT_RANGE_START": "3980", "ADMIN_PORT_RANGE_END": "3990"},

		"proxy host name":  {"TRUSTED_PROXIES": "nginx"},
		"proxy with port":  {"TRUSTED_PROXIES": "127.0.0.1:80"},
		"proxy with zone":  {"TRUSTED_PROXIES": "fe80::1%eth0"},
		"proxy bad bits":   {"TRUSTED_PROXIES": "10.0.0.0/33"},
		"proxy no bits":    {"TRUSTED_PROXIES": "10.0.0.0/"},
		"proxy mapped net": {"TRUSTED_PROXIES": "::ffff:10.0.0.0/64"},
		"one bad proxy":    {"TRUSTED_PROXIES": "127.0.0.1, bogus"},
		"space separated":  {"TRUSTED_PROXIES": "127.0.0.1 ::1"},

		"arm64 repo without owner":  {"ARM64_BUILDS_REPO": "openttd-server-manager"},
		"arm64 repo empty name":     {"ARM64_BUILDS_REPO": "siupahc/"},
		"arm64 repo empty owner":    {"ARM64_BUILDS_REPO": "/repo"},
		"arm64 repo extra segment":  {"ARM64_BUILDS_REPO": "a/b/c"},
		"arm64 repo url":            {"ARM64_BUILDS_REPO": "https://github.com/a/b"},
		"arm64 repo space":          {"ARM64_BUILDS_REPO": "a/b c"},
		"arm64 repo leading dash":   {"ARM64_BUILDS_REPO": "-a/b"},
		"arm64 repo path traversal": {"ARM64_BUILDS_REPO": "a/.."},
	}
	for name, values := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := load(env(values)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestTrustedProxies(t *testing.T) {
	for raw, want := range map[string][]string{
		"":                          nil,
		"  ":                        nil,
		" , ":                       nil,
		"127.0.0.1":                 {"127.0.0.1/32"},
		"::1":                       {"::1/128"},
		"::ffff:192.168.1.5":        {"192.168.1.5/32"},
		"::ffff:10.0.0.0/104":       {"10.0.0.0/8"},
		"172.18.3.4/12":             {"172.16.0.0/12"},
		" 10.0.0.0/8 , fc00::/7,":   {"10.0.0.0/8", "fc00::/7"},
		"127.0.0.1,::1,192.168.1.5": {"127.0.0.1/32", "::1/128", "192.168.1.5/32"},
	} {
		cfg, err := load(env(map[string]string{"TRUSTED_PROXIES": raw}))
		if err != nil {
			t.Errorf("%q: %v", raw, err)
			continue
		}
		var got []string
		for _, prefix := range cfg.TrustedProxies {
			got = append(got, prefix.String())
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q = %v, want %v", raw, got, want)
		}
	}

	cfg, err := load(env(nil))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	cfg.TrustedProxies = []netip.Prefix{{}}
	if err := cfg.Validate(); err == nil {
		t.Error("zero prefix: expected an error")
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

func TestARM64BuildsRepo(t *testing.T) {
	for _, repo := range []string{"siupahc/openttd-server-manager", "a/b", "Owner-1/my.repo_x-2", "9a/.github"} {
		cfg, err := load(env(map[string]string{"ARM64_BUILDS_REPO": repo}))
		if err != nil || cfg.ARM64BuildsRepo != repo {
			t.Errorf("%q: %+v, %v", repo, cfg, err)
		}
	}
	if cfg, err := load(env(map[string]string{"ARM64_BUILDS_REPO": "  "})); err != nil || cfg.ARM64BuildsRepo != "" {
		t.Errorf("blank value: %+v, %v", cfg, err)
	}

	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("cfg", "config", Config{ARM64BuildsRepo: "a/b"})
	if !strings.Contains(buf.String(), "arm64BuildsRepo=a/b") {
		t.Errorf("repo not logged: %s", buf.String())
	}
}

func TestOpenTTDBundledDir(t *testing.T) {
	cfg, err := load(env(map[string]string{}))
	if err != nil || cfg.OpenTTDBundledDir != "" {
		t.Errorf("default: %+v, %v", cfg, err)
	}
	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("cfg", "config", Config{OpenTTDBundledDir: "/opt/openttd"})
	if !strings.Contains(buf.String(), "openttdBundledDir=/opt/openttd") {
		t.Errorf("bundled directory not logged: %s", buf.String())
	}
}

func TestLogValueRedactsGitHubToken(t *testing.T) {
	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("cfg", "config", Config{GitHubToken: "ghp_secret"})
	out := buf.String()
	if strings.Contains(out, "ghp_secret") || !strings.Contains(out, "githubToken=[redacted]") {
		t.Fatalf("token not redacted: %s", out)
	}

	buf.Reset()
	slog.New(slog.NewTextHandler(&buf, nil)).Info("cfg", "config", Config{})
	if out := buf.String(); strings.Contains(out, "[redacted]") {
		t.Fatalf("empty token reported as set: %s", out)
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
	for _, dir := range []string{root, cfg.ServersDir(), cfg.SharedDir(), cfg.NewGRFsDir(), cfg.VersionsDir(), cfg.BackupsDir()} {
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
