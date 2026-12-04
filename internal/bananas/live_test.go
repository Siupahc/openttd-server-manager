package bananas

import (
	"bytes"
	"os"
	"testing"
	"time"

	"openttd-server-manager/internal/newgrf"
)

// TestLive checks the protocol against the official service. It needs the
// network, so it only runs with BANANAS_LIVE_TEST=1.
func TestLive(t *testing.T) {
	t.Parallel()
	if os.Getenv("BANANAS_LIVE_TEST") != "1" {
		t.Skip("set BANANAS_LIVE_TEST=1 to contact the BaNaNaS service")
	}
	const (
		csdID  = 1556995
		csdUID = "00000002"
		csdMD5 = "7D5AA45F332F9F205C605BFF1B03C217"
	)
	c := NewClient(Options{})

	find := func(entries []Entry, name string) Entry {
		t.Helper()
		for _, e := range entries {
			if e.Name == name {
				return e
			}
		}
		t.Fatalf("%q is not listed", name)
		return Entry{}
	}

	start := time.Now()
	grfs, _, err := c.List(t.Context(), "newgrf", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d NewGRFs in %v", len(grfs), time.Since(start))
	if elapsed := time.Since(start); elapsed >= defaultTimeouts.idle {
		t.Errorf("listing took %v: the end marker was not recognised", elapsed)
	}
	csd := find(grfs, "CSDSignalSet v2.01")
	if csd.ContentID != csdID || csd.UniqueID != csdUID || csd.MD5 != csdMD5 {
		t.Errorf("CSDSignalSet = %#v", csd)
	}
	if e := find(grfs, "OpenGFX+ Trains"); e.UniqueID != "4F472B31" {
		t.Errorf("OpenGFX+ Trains has unique ID %s, want 4F472B31", e.UniqueID)
	}

	scenarios, _, err := c.List(t.Context(), "scenario", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d scenarios", len(scenarios))

	// A scenario with dependencies, resolved with an empty NewGRF cache so that
	// the content server is asked by ID.
	fresh := NewClient(Options{})
	for _, s := range scenarios {
		if len(s.Dependencies) == 0 {
			continue
		}
		start = time.Now()
		resolved, err := fresh.ResolveWithDependencies(t.Context(), "scenario", s.ContentID)
		if err != nil {
			t.Fatalf("resolve %q: %v", s.Name, err)
		}
		t.Logf("%q needs %d more entries, resolved in %v", s.Name, len(resolved)-1, time.Since(start))
		if len(resolved) < 2 {
			t.Errorf("no dependencies resolved for %q", s.Name)
		}
		break
	}

	// Download with an empty cache too.
	archive, err := NewClient(Options{}).Download(t.Context(), csdID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("downloaded %s, %d bytes of tar", archive.Filename, len(archive.TarData))
	if archive.Entry.MD5 != csdMD5 || archive.Filename != "00000002-CSDSignalSet_v2.01-1.tar" {
		t.Errorf("archive = %q, %#v", archive.Filename, archive.Entry)
	}

	// The archive goes into the NewGRF library as it is, with the same identity.
	store, err := newgrf.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	}()
	items, err := store.Upload(archive.Filename, bytes.NewReader(archive.TarData), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].GRFID != csdUID || items[0].MD5 != csdMD5 {
		t.Errorf("library items = %#v", items)
	}
}
