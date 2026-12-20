package server

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/openttd/versions"
)

// bundledRelease makes a directory like /opt/openttd of the image.
func bundledRelease(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(tempDir(t), "bundled")
	if err := os.MkdirAll(filepath.Join(dir, "lang"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "openttd"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lang", "english.lng"), []byte("lang"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// useRelease makes the default binary of the manager h builds next be version,
// bundled in dir (if not empty), like an image of that release would. With
// seed, the bundled release is installed as main does.
func (h *harness) useRelease(t *testing.T, version, dir string, seed bool) *versions.Manager {
	t.Helper()
	releases, err := versions.NewManager(versions.Options{
		Dir: h.opts.Config.VersionsDir(), BasesetDirs: []string{filepath.Join(h.opts.Config.DataDir, "none")},
		DefaultVersion: version, BundledDir: dir,
		BaseURL: "http://127.0.0.1:1", GOOS: "linux", GOARCH: "amd64", Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	if seed {
		if _, err := releases.SeedBundled(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	h.opts.Versions, h.opts.DefaultVersion = releases, version
	return releases
}

// restart builds a new manager on the data of h, as a new start of the program
// would.
func (h *harness) restart(t *testing.T) {
	t.Helper()
	h.m = h.newManager(t)
	h.net.manager = h.m
	if err := h.m.LoadExisting(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func newBundledHarness(t *testing.T) *harness {
	t.Helper()
	return newHarness(t, func(o *Options) {
		activityLog, err := activity.NewStore(o.DB, activity.Options{Logger: o.Logger})
		if err != nil {
			t.Fatal(err)
		}
		o.Activity = activityLog
	})
}

func TestCreatePinsInstalledDefault(t *testing.T) {
	t.Parallel()
	h := newBundledHarness(t)
	ctx := context.Background()

	// Not installed: the server follows the default binary.
	h.useRelease(t, "16.0", bundledRelease(t), false)
	h.restart(t)
	if v := h.create(t, CreateRequest{Name: "Unpinned"}, ""); v.OpenTTDVersion != "" || h.stored(t, v.ID).OpenTTDVersion != "" {
		t.Errorf("created without the default installed: %q", v.OpenTTDVersion)
	}

	h.useRelease(t, "16.0", bundledRelease(t), true)
	h.restart(t)
	v := h.create(t, CreateRequest{Name: "Pinned"}, "")
	if v.OpenTTDVersion != "16.0" || v.EffectiveVersion != "16.0" || h.stored(t, v.ID).OpenTTDVersion != "16.0" {
		t.Errorf("created = %q (effective %q)", v.OpenTTDVersion, v.EffectiveVersion)
	}
	catalog, err := h.m.ListOpenTTDVersions(ctx, false)
	if err != nil || catalog.BundledVersion != "16.0" || len(catalog.UsedBy["16.0"]) != 2 {
		t.Errorf("catalog = %+v, %v", catalog, err)
	}

	// A server cannot go back to following the default binary.
	empty := ""
	if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{OpenTTDVersion: &empty}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("unpin: %v", err)
	}
	if h.stored(t, v.ID).OpenTTDVersion != "16.0" {
		t.Error("the server was unpinned")
	}
	// Other changes still work, the version included.
	pinned := "16.0"
	description := "kept"
	if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{Description: &description, OpenTTDVersion: &pinned}); err != nil {
		t.Errorf("update: %v", err)
	}
}

func TestCreateUnpinnedWithoutVersionManager(t *testing.T) {
	t.Parallel()
	h := newHarness(t, withDefaultVersion("16.0"))
	v := h.create(t, CreateRequest{Name: "x"}, "")
	if v.OpenTTDVersion != "" || v.EffectiveVersion != "16.0" {
		t.Errorf("created = %q (effective %q)", v.OpenTTDVersion, v.EffectiveVersion)
	}
	empty := ""
	if _, err := h.m.UpdateServer(context.Background(), v.ID, UpdateServerRequest{OpenTTDVersion: &empty}); err != nil {
		t.Errorf("keep following the default binary: %v", err)
	}
}

func TestLoadExistingPinsToInstalledDefault(t *testing.T) {
	t.Parallel()
	h := newBundledHarness(t)
	bundle := bundledRelease(t)

	// Servers of a manager that knew no pinning, and one already pinned.
	h.useRelease(t, "16.0", bundle, false)
	h.restart(t)
	legacy := h.create(t, CreateRequest{Name: "Legacy"}, "")
	if err := os.MkdirAll(filepath.Join(h.opts.Config.VersionsDir(), "15.3"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.opts.Config.VersionsDir(), "15.3", "openttd"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := h.create(t, CreateRequest{Name: "Old", OpenTTDVersion: "15.3"}, "")

	// The default release is still not installed: nothing changes.
	h.restart(t)
	if got := h.stored(t, legacy.ID).OpenTTDVersion; got != "" {
		t.Errorf("pinned without the default installed: %q", got)
	}

	h.useRelease(t, "16.0", bundle, true)
	h.restart(t)
	if got, stored := h.view(t, legacy.ID).OpenTTDVersion, h.stored(t, legacy.ID).OpenTTDVersion; got != "16.0" || stored != "16.0" {
		t.Errorf("legacy server = %q, stored %q", got, stored)
	}
	if got := h.stored(t, old.ID).OpenTTDVersion; got != "15.3" {
		t.Errorf("pinned server = %q", got)
	}
	if got := h.actions(t, legacy.ID); !slices.Contains(got, activity.ActorSystem+" "+activity.ActionConfigUpdated) {
		t.Errorf("activity = %v", got)
	}
}

// TestImageUpgrade follows a container whose image moves from a bundled 15.3 to
// a bundled 16.0: the servers keep their release, new ones get the new one.
func TestImageUpgrade(t *testing.T) {
	t.Parallel()
	h := newBundledHarness(t)
	ctx := context.Background()

	h.useRelease(t, "15.3", bundledRelease(t), true)
	h.restart(t)
	a := h.create(t, CreateRequest{Name: "A"}, "")
	if a.OpenTTDVersion != "15.3" {
		t.Fatalf("A = %q", a.OpenTTDVersion)
	}

	releases := h.useRelease(t, "16.0", bundledRelease(t), true)
	h.restart(t)
	installed, err := releases.Installed()
	if err != nil || len(installed) != 2 || installed[0].Version != "16.0" || installed[1].Version != "15.3" {
		t.Fatalf("installed = %+v, %v", installed, err)
	}
	if v := h.view(t, a.ID); v.OpenTTDVersion != "15.3" || v.EffectiveVersion != "15.3" || h.stored(t, a.ID).OpenTTDVersion != "15.3" {
		t.Errorf("A after the upgrade = %q (effective %q)", v.OpenTTDVersion, v.EffectiveVersion)
	}
	b := h.create(t, CreateRequest{Name: "B"}, "")
	if b.OpenTTDVersion != "16.0" {
		t.Errorf("B = %q", b.OpenTTDVersion)
	}
	// A can move on when asked to.
	if v := h.pin(t, a.ID, "16.0"); v.OpenTTDVersion != "16.0" {
		t.Errorf("A = %q", v.OpenTTDVersion)
	}

	// Removing the bundled release keeps its servers pinned to it, unable to
	// start, until it is installed again: from the image, without a download.
	if err := h.m.DeleteOpenTTDVersion(ctx, "16.0", false); !errors.Is(err, ErrConflict) {
		t.Errorf("delete of a pinned release: %v", err)
	}
	if err := h.m.DeleteOpenTTDVersion(ctx, "16.0", true); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a.ID, b.ID} {
		if got := h.stored(t, id).OpenTTDVersion; got != "16.0" {
			t.Errorf("%s = %q", id, got)
		}
		if err := h.m.Start(ctx, id); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "not available") {
			t.Errorf("start without the release: %v", err)
		}
	}
	// Meanwhile new servers follow the default binary, and old ones may too.
	if c := h.create(t, CreateRequest{Name: "C"}, ""); c.OpenTTDVersion != "" {
		t.Errorf("C = %q", c.OpenTTDVersion)
	}
	if v := h.pin(t, b.ID, ""); v.OpenTTDVersion != "" {
		t.Errorf("B = %q", v.OpenTTDVersion)
	}
	if _, err := h.m.InstallOpenTTDVersion(ctx, "16.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := releases.BinaryPath("16.0"); err != nil {
		t.Errorf("restored release: %v", err)
	}
}
