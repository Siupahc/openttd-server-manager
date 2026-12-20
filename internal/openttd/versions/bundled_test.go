package versions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// bundle creates a release like /opt/openttd of the image: a binary, data
// files, a baseset shipped with it and, if symlinks is set, the links of the
// official tarballs plus the image's absolute link to OpenGFX.
func bundle(t *testing.T, symlinks bool) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "opt-openttd")
	files := map[string]struct {
		body string
		mode os.FileMode
	}{
		"openttd":              {"bin", 0o755},
		"lang/english.lng":     {"lang", 0o644},
		"baseset/openttd.grf":  {"grf", 0o644},
		"lib/libx.so.1.0":      {"elf", 0o755},
		"ai/compat_15.nut":     {"nut", 0o644},
		"game/library/x/x.nut": {"lib", 0o600},
	}
	for name, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f.body), f.mode); err != nil {
			t.Fatal(err)
		}
	}
	if symlinks {
		outside := filepath.Join(t.TempDir(), "outside")
		if err := os.MkdirAll(outside, 0o755); err != nil {
			t.Fatal(err)
		}
		for link, target := range map[string]string{
			"lib/libx.so.1":          "libx.so.1.0",
			"lib/libx.so":            "./libx.so.1",
			"share/up":               "../lib/libx.so.1.0",
			"baseset/opengfx-8.0":    outside,
			"lib/escape":             "../../outside",
			"lang/through-a-symlink": "../lib/../../x",
		} {
			p := filepath.Join(dir, filepath.FromSlash(link))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.FromSlash(target), p); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

func withBundle(dir, version string) func(*Options) {
	return func(o *Options) { o.BundledDir, o.DefaultVersion = dir, version }
}

func TestSeedBundled(t *testing.T) {
	server := newCDN(t)
	m := newTestManager(t, server, withBundle(bundle(t, false), "16.0"))

	seeded, err := m.SeedBundled(t.Context())
	if err != nil || !seeded {
		t.Fatalf("SeedBundled = %v, %v", seeded, err)
	}
	if server.hits.Load() != 0 {
		t.Errorf("seeding made %d requests", server.hits.Load())
	}
	bin, err := m.BinaryPath("16.0")
	if err != nil || bin != filepath.Join(m.dir, "16.0", "openttd") {
		t.Fatalf("BinaryPath = %q, %v", bin, err)
	}
	for name, want := range map[string]string{
		"lang/english.lng":     "lang",
		"baseset/openttd.grf":  "grf", // what the release ships is kept
		"game/library/x/x.nut": "lib",
	} {
		if data, err := os.ReadFile(filepath.Join(m.dir, "16.0", filepath.FromSlash(name))); err != nil || string(data) != want {
			t.Errorf("%s = %q, %v", name, data, err)
		}
	}
	if runtime.GOOS != "windows" {
		for name, want := range map[string]os.FileMode{
			"openttd": 0o755, "lib/libx.so.1.0": 0o755, "lang/english.lng": 0o644, "game/library/x/x.nut": 0o644,
		} {
			if info, err := os.Stat(filepath.Join(m.dir, "16.0", filepath.FromSlash(name))); err != nil || info.Mode().Perm() != want {
				t.Errorf("mode of %s: %v, %v", name, info, err)
			}
		}
	}
	if names := dirNames(t, m.dir); !slices.Equal(names, []string{"16.0"}) {
		t.Errorf("directory holds %v", names)
	}
	catalog, err := m.Catalog(t.Context(), false)
	if err != nil || catalog.BundledVersion != "16.0" || len(catalog.Installed) != 1 || catalog.Installed[0].Version != "16.0" {
		t.Errorf("catalog = %+v, %v", catalog, err)
	}

	// Idempotent: a second start keeps the installation as it is.
	marker := filepath.Join(m.dir, "16.0", "marker")
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if seeded, err := m.SeedBundled(t.Context()); err != nil || seeded {
		t.Errorf("second SeedBundled = %v, %v", seeded, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the installation was replaced: %v", err)
	}

	// An incomplete directory is replaced.
	if err := os.Remove(filepath.Join(m.dir, "16.0", "openttd")); err != nil {
		t.Fatal(err)
	}
	if seeded, err := m.SeedBundled(t.Context()); err != nil || !seeded {
		t.Errorf("SeedBundled over an incomplete installation = %v, %v", seeded, err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("incomplete installation kept: %v", err)
	}
}

func TestSeedBundledLinks(t *testing.T) {
	requireSymlinks(t)
	basesets := t.TempDir()
	if err := os.MkdirAll(filepath.Join(basesets, "opengfx-8.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(basesets, "opengfx-8.0", "opengfx.obg"), []byte("obg"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, newCDN(t), withBundle(bundle(t, true), "16.0"), func(o *Options) {
		o.BasesetDirs = []string{basesets}
	})
	if seeded, err := m.SeedBundled(t.Context()); err != nil || !seeded {
		t.Fatalf("SeedBundled = %v, %v", seeded, err)
	}
	dir := filepath.Join(m.dir, "16.0")
	for link, want := range map[string]string{
		"lib/libx.so.1": "libx.so.1.0",
		"lib/libx.so":   "./libx.so.1",
		"share/up":      "../lib/libx.so.1.0",
	} {
		p := filepath.Join(dir, filepath.FromSlash(link))
		if target, err := os.Readlink(p); err != nil || filepath.ToSlash(target) != want {
			t.Errorf("link %s -> %q, %v", link, target, err)
		}
		if data, err := os.ReadFile(p); err != nil || string(data) != "elf" {
			t.Errorf("through %s = %q, %v", link, data, err)
		}
	}
	for _, gone := range []string{"lib/escape", "lang/through-a-symlink"} {
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(gone))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("escaping link %s copied: %v", gone, err)
		}
	}
	// The image's absolute link is replaced by one to the configured basesets.
	link := filepath.Join(dir, "baseset", "opengfx-8.0")
	if target, err := os.Readlink(link); err != nil || target != filepath.Join(basesets, "opengfx-8.0") {
		t.Errorf("baseset link -> %q, %v", target, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "baseset", "openttd.grf")); err != nil || string(data) != "grf" {
		t.Errorf("shipped baseset file = %q, %v", data, err)
	}
}

func TestSeedBundledNoop(t *testing.T) {
	dir := bundle(t, false)
	for name, opts := range map[string]func(*Options){
		"no bundled directory": withBundle("", "16.0"),
		"unknown version":      withBundle(dir, ""),
		"invalid version":      withBundle(dir, "OpenTTD 16"),
		"unsupported version":  withBundle(dir, "14.1"),
		"broken release":       withBundle(dir, "jgrpp-0.66.0"),
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestManager(t, newCDN(t), opts)
			if seeded, err := m.SeedBundled(t.Context()); err != nil || seeded {
				t.Errorf("SeedBundled = %v, %v", seeded, err)
			}
			if names := dirNames(t, m.dir); len(names) != 0 {
				t.Errorf("directory holds %v", names)
			}
			if v := m.BundledVersion(); v != "" {
				t.Errorf("BundledVersion = %q", v)
			}
		})
	}
}

func TestSeedBundledFailures(t *testing.T) {
	t.Run("no binary", func(t *testing.T) {
		dir := bundle(t, false)
		if err := os.Remove(filepath.Join(dir, "openttd")); err != nil {
			t.Fatal(err)
		}
		m := newTestManager(t, newCDN(t), withBundle(dir, "16.0"))
		if seeded, err := m.SeedBundled(t.Context()); err == nil || seeded {
			t.Errorf("SeedBundled = %v, %v", seeded, err)
		}
		if names := dirNames(t, m.dir); len(names) != 0 {
			t.Errorf("directory holds %v", names)
		}
	})
	t.Run("missing directory", func(t *testing.T) {
		m := newTestManager(t, newCDN(t), withBundle(filepath.Join(t.TempDir(), "nope"), "16.0"))
		if seeded, err := m.SeedBundled(t.Context()); err == nil || seeded {
			t.Errorf("SeedBundled = %v, %v", seeded, err)
		}
	})
	t.Run("too large", func(t *testing.T) {
		m := newTestManager(t, newCDN(t), withBundle(bundle(t, false), "16.0"))
		m.maxExtract = 4
		if seeded, err := m.SeedBundled(t.Context()); !errors.Is(err, errArchiveTooLarge) || seeded {
			t.Errorf("SeedBundled = %v, %v", seeded, err)
		}
		m.maxExtract, m.maxEntries = maxExtractBytes, 3
		if seeded, err := m.SeedBundled(t.Context()); !errors.Is(err, errArchiveTooLarge) || seeded {
			t.Errorf("SeedBundled = %v, %v", seeded, err)
		}
		if names := dirNames(t, m.dir); len(names) != 0 {
			t.Errorf("directory holds %v", names)
		}
	})
	t.Run("busy", func(t *testing.T) {
		m := newTestManager(t, newCDN(t), withBundle(bundle(t, false), "16.0"))
		done, err := m.beginInstall("16.0")
		if err != nil {
			t.Fatal(err)
		}
		defer done()
		if _, err := m.SeedBundled(t.Context()); !errors.Is(err, ErrAlreadyInstalling) {
			t.Errorf("SeedBundled while installing = %v", err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		m := newTestManager(t, newCDN(t), withBundle(bundle(t, false), "16.0"))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := m.SeedBundled(ctx); err == nil {
			t.Error("SeedBundled with a cancelled context succeeded")
		}
	})
}

// TestInstallBundled restores a deleted bundled release without any network
// access, even where downloads are not supported.
func TestInstallBundled(t *testing.T) {
	for _, platform := range [][2]string{{"linux", "amd64"}, {"windows", "amd64"}} {
		t.Run(platform[0], func(t *testing.T) {
			server := newCDN(t)
			m := newTestManager(t, server, withBundle(bundle(t, false), "16.0"), func(o *Options) {
				o.GOOS, o.GOARCH = platform[0], platform[1]
			})
			if _, err := m.SeedBundled(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := m.Delete("16.0"); err != nil {
				t.Fatal(err)
			}
			installed, err := m.Install(t.Context(), "16.0")
			if err != nil || installed.Version != "16.0" || installed.SizeBytes == 0 {
				t.Fatalf("Install = %+v, %v", installed, err)
			}
			if server.hits.Load() != 0 {
				t.Errorf("install made %d requests", server.hits.Load())
			}
			// Other releases still need a supported platform.
			if _, err := m.Install(t.Context(), "15.3"); platform[0] == "windows" && !errors.Is(err, ErrUnsupportedPlatform) {
				t.Errorf("Install(15.3) on %v = %v", platform, err)
			}
		})
	}
}
