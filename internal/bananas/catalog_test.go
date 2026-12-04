package bananas

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestContentTypes(t *testing.T) {
	t.Parallel()
	// The numbers are those of enum ContentType in OpenTTD 15.3.
	for want, typ := range map[uint8]ContentType{
		1: TypeBaseGraphic, 2: TypeNewGRF, 3: TypeAI, 5: TypeScenario, 9: TypeGameScript,
	} {
		if uint8(typ) != want {
			t.Errorf("%s = %d, want %d", typ, uint8(typ), want)
		}
	}
	for name, want := range map[string]ContentType{
		"newgrf": TypeNewGRF, "Scenario": TypeScenario, "basegraphic": TypeBaseGraphic,
		"ai": TypeAI, "gamescript": TypeGameScript,
	} {
		got, err := ParseContentType(name)
		if err != nil || got != want {
			t.Errorf("ParseContentType(%q) = %v, %v; want %v", name, got, err, want)
		}
		if got.String() != strings.ToLower(name) {
			t.Errorf("String() = %q, want %q", got, strings.ToLower(name))
		}
	}
	for _, name := range []string{"", "grf", "unknown(0)"} {
		if _, err := ParseContentType(name); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("ParseContentType(%q) error = %v, want ErrInvalidInput", name, err)
		}
	}
	if ContentType(0).Valid() || ContentType(11).Valid() || ContentType(0xFF).Valid() {
		t.Error("an unknown type is valid")
	}
}

func TestEncodeRequests(t *testing.T) {
	t.Parallel()
	want := "160000" + "02" + "ffffffff" + "01" + hex.EncodeToString([]byte("vanilla\x0015.3\x00"))
	if got := hex.EncodeToString(encodeInfoList(TypeNewGRF)); got != want {
		t.Errorf("info list = %s, want %s", got, want)
	}
	want = "0d0001" + "0200" + "03c21700" + "04030201"
	if got := hex.EncodeToString(encodeInfoID(1556995, 0x01020304)); got != want {
		t.Errorf("info id = %s, want %s", got, want)
	}
}

func TestDecodeInfo(t *testing.T) {
	t.Parallel()
	// The payload content.openttd.org sends for CSDSignalSet v2.01.
	payload, err := hex.DecodeString("02" + "03c21700" + "28280000" +
		hex.EncodeToString([]byte("CSDSignalSet v2.01\x001\x00http://tycoonez.com/?id=41\x00Czech signal's set.\nCeske signaly.\x00")) +
		"02000000" + "7d5aa45f332f9f205c605bff1b03c217" +
		"00" + "02" + hex.EncodeToString([]byte("8bpp\x00signal\x00")))
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeInfo(payload)
	if err != nil {
		t.Fatal(err)
	}
	want := Entry{
		ContentID: 1556995, Type: "newgrf", UniqueID: "00000002", MD5: "7D5AA45F332F9F205C605BFF1B03C217",
		Name: "CSDSignalSet v2.01", Version: "1", Description: "Czech signal's set.\nCeske signaly.",
		URL: "http://tycoonez.com/?id=41", FileSize: 10280,
		Dependencies: []uint32{}, Tags: []string{"8bpp", "signal"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("decodeInfo =\n%#v\nwant\n%#v", got, want)
	}

	// Trailing bytes are ignored; any missing byte is an error.
	if _, err := decodeInfo(append(payload, 1, 2, 3)); err != nil {
		t.Errorf("trailing bytes: %v", err)
	}
	for n := range len(payload) {
		if _, err := decodeInfo(payload[:n]); !errors.Is(err, ErrUpstream) {
			t.Fatalf("payload of %d bytes: error = %v, want ErrUpstream", n, err)
		}
	}
	unknown := append([]byte{11}, payload[1:]...)
	if _, err := decodeInfo(unknown); !errors.Is(err, ErrUpstream) {
		t.Errorf("unknown type: error = %v, want ErrUpstream", err)
	}
}

func TestDecodeInfoText(t *testing.T) {
	t.Parallel()
	it := newItem(TypeNewGRF, 7, "Bad\x01 name\xff\n", 9, 8)
	it.uniqueID = 0x4F472B31 // "OG+1", OpenGFX+ Trains
	it.url = "javascript:alert(1)"
	it.desc = "one\r\ntwo\x1b"
	got, err := decodeInfo(it.payload())
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Bad name�" || got.Description != "one\ntwo" || got.URL != "" || got.UniqueID != "4F472B31" {
		t.Errorf("unexpected entry %#v", got)
	}
	if !reflect.DeepEqual(got.Dependencies, []uint32{9, 8}) {
		t.Errorf("dependencies = %v", got.Dependencies)
	}
}

func TestEntryJSON(t *testing.T) {
	t.Parallel()
	e, err := decodeInfo(newItem(TypeScenario, 5, "x").payload())
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(cloneEntry(e))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"contentId":5,"type":"scenario","uniqueId":"00000005","md5":"00000000000000000000000000000000",` +
		`"name":"x","version":"1","description":"","fileSize":100,"dependencies":[],"tags":[]}`
	if string(data) != want {
		t.Errorf("JSON = %s\nwant %s", data, want)
	}
}

func names(entries []Entry) string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Name)
	}
	return strings.Join(out, ",")
}

func TestList(t *testing.T) {
	t.Parallel()
	gone := newItem(TypeNewGRF, 4, "gone")
	gone.size = 0
	f := startFake(t, &fakeContent{items: []item{
		newItem(TypeNewGRF, 1, "charlie"),
		newItem(TypeNewGRF, 2, "Alpha"),
		newItem(TypeNewGRF, 3, "bravo"),
		gone,
		newItem(TypeNewGRF, 3, "bravo"),
		newItem(TypeScenario, 10, "map"),
	}})
	c := testClient(f, Options{})
	start := time.Now()
	before := start.Add(-time.Second)

	entries, updated, err := c.List(t.Context(), "newgrf", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(entries); got != "Alpha,bravo,charlie" {
		t.Errorf("names = %s", got)
	}
	if updated.Before(before) || updated.Location() != time.UTC {
		t.Errorf("updated = %v", updated)
	}
	scenarios, _, err := c.List(t.Context(), "scenario", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(scenarios); got != "map" {
		t.Errorf("scenarios = %s", got)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("took %v: the end marker was not recognised", elapsed)
	}
	if got := hex.EncodeToString(f.lists[0]); got != hex.EncodeToString(encodeInfoList(TypeNewGRF)[headerLen:]) {
		t.Errorf("request payload = %s", got)
	}
	if got := fmt.Sprint(f.requestsByID()); got != "[[1] [10]]" {
		t.Errorf("end markers asked = %s", got)
	}
}

func TestListWithoutEndMarker(t *testing.T) {
	t.Parallel()
	items := []item{newItem(TypeNewGRF, 1, "a"), newItem(TypeNewGRF, 2, "b")}
	for name, f := range map[string]*fakeContent{
		"silence": {items: items, ignoreInfoID: true},
		"hang up": {items: items, closeAfterList: true, ignoreInfoID: true},
	} {
		t.Run(name, func(t *testing.T) {
			c := testClient(startFake(t, f), Options{})
			if name == "silence" {
				c.timeouts.idle = 200 * time.Millisecond
			}
			entries, _, err := c.List(t.Context(), "newgrf", false)
			if err != nil {
				t.Fatal(err)
			}
			if got := names(entries); got != "a,b" {
				t.Errorf("names = %s", got)
			}
		})
	}
}

func TestListBadAnswers(t *testing.T) {
	t.Parallel()
	good := frame(packetServerInfo, newItem(TypeNewGRF, 1, "a").payload())
	join := func(extra ...byte) []byte { return append(append([]byte{}, good...), extra...) }
	tests := map[string]struct {
		raw    []byte
		hangUp bool
		want   error
	}{
		"nothing":           {raw: []byte{}, want: ErrUpstream},
		"hang up at once":   {raw: []byte{}, hangUp: true, want: ErrUpstream},
		"size too small":    {raw: []byte{2, 0}, want: ErrUpstream},
		"size too large":    {raw: []byte{0xFF, 0xFF, 4}, want: ErrUpstream},
		"unexpected type":   {raw: frame(6, nil), want: ErrUpstream},
		"truncated payload": {raw: frame(packetServerInfo, []byte{2, 1}), want: ErrUpstream},
		"cut in header":     {raw: join(40), hangUp: true},
		"cut in body":       {raw: join(40, 0, 4, 2), hangUp: true},
		"stall in packet":   {raw: join(40, 0, 4, 2)},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := startFake(t, &fakeContent{raw: tt.raw, closeAfterRaw: tt.hangUp, ignoreInfoID: true})
			c := testClient(f, Options{})
			c.timeouts.first, c.timeouts.idle = 300*time.Millisecond, 300*time.Millisecond
			entries, _, err := c.List(t.Context(), "newgrf", false)
			if err == nil {
				t.Fatalf("no error, entries %v", entries)
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
			// A failure is not cached.
			if _, _, err := c.List(t.Context(), "newgrf", false); err == nil || f.listCount() != 2 {
				t.Errorf("second call: error %v after %d requests", err, f.listCount())
			}
		})
	}
}

func TestListTooLarge(t *testing.T) {
	t.Parallel()
	var raw []byte
	for i := range maxCatalogEntries + 1 {
		raw = append(raw, frame(packetServerInfo, newItem(TypeNewGRF, uint32(i+1), "x").payload())...)
	}
	f := startFake(t, &fakeContent{raw: raw, ignoreInfoID: true})
	if _, _, err := testClient(f, Options{}).List(t.Context(), "newgrf", false); !errors.Is(err, ErrTooLarge) {
		t.Errorf("error = %v, want ErrTooLarge", err)
	}
}

func TestListFailures(t *testing.T) {
	t.Parallel()
	if _, _, err := NewClient(Options{}).List(t.Context(), "nope", false); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("unknown type: %v", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := NewClient(Options{TCPAddr: addr}).List(t.Context(), "newgrf", false); err == nil {
		t.Error("no error without a server")
	}

	f := startFake(t, &fakeContent{raw: []byte{}})
	c := testClient(f, Options{})
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, _, err := c.List(ctx, "newgrf", false); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("cancellation took %v", elapsed)
	}

	c.timeouts.total = 200 * time.Millisecond
	if _, _, err := c.List(t.Context(), "newgrf", false); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("total timeout: error = %v", err)
	}
}

func TestListCache(t *testing.T) {
	t.Parallel()
	it := newItem(TypeNewGRF, 1, "a", 2)
	it.tags = []string{"tag"}
	f := startFake(t, &fakeContent{items: []item{it}})
	c := testClient(f, Options{CacheTTL: time.Hour})
	var mu sync.Mutex
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); defer mu.Unlock(); now = now.Add(d) }

	list := func(force bool, wantRequests int) ([]Entry, time.Time) {
		t.Helper()
		entries, updated, err := c.List(t.Context(), "newgrf", force)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.listCount(); got != wantRequests {
			t.Fatalf("%d list requests, want %d", got, wantRequests)
		}
		return entries, updated
	}

	entries, first := list(false, 1)
	// Callers cannot change what is cached.
	entries[0].Name, entries[0].Tags[0], entries[0].Dependencies[0] = "changed", "changed", 99

	advance(59 * time.Minute)
	entries, updated := list(false, 1)
	if entries[0].Name != "a" || entries[0].Tags[0] != "tag" || entries[0].Dependencies[0] != 2 || updated != first {
		t.Errorf("cached entry = %#v at %v", entries[0], updated)
	}
	advance(time.Minute)
	if _, updated = list(false, 2); !updated.After(first) {
		t.Errorf("updated = %v, not after %v", updated, first)
	}
	list(true, 3)
	list(false, 3)
}

func TestListSharesFetch(t *testing.T) {
	t.Parallel()
	for _, force := range []bool{false, true} {
		f := startFake(t, &fakeContent{items: []item{newItem(TypeNewGRF, 1, "a")}, gate: make(chan struct{})})
		c := testClient(f, Options{})
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if entries, _, err := c.List(t.Context(), "newgrf", force); err != nil || len(entries) != 1 {
					t.Errorf("List = %v, %v", entries, err)
				}
			})
		}
		for f.listCount() == 0 {
			time.Sleep(time.Millisecond)
		}

		// A caller waiting for someone else's fetch can give up.
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		if _, _, err := c.List(ctx, "newgrf", force); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("waiting caller: %v", err)
		}
		cancel()

		close(f.gate)
		wg.Wait()
		if got := f.listCount(); got != 1 {
			t.Errorf("force %v: %d list requests, want 1", force, got)
		}
	}
}

func TestSearch(t *testing.T) {
	t.Parallel()
	describe := newItem(TypeNewGRF, 4, "zulu")
	describe.desc = "More TRAINS"
	tagged := newItem(TypeNewGRF, 5, "yankee")
	tagged.tags = []string{"Train"}
	unique := newItem(TypeNewGRF, 6, "xray")
	unique.uniqueID = 0xABCD0001
	f := startFake(t, &fakeContent{items: []item{
		newItem(TypeNewGRF, 1, "Big train set"),
		newItem(TypeNewGRF, 2, "Trains of Europe"),
		newItem(TypeNewGRF, 3, "train"),
		describe, tagged, unique,
		newItem(TypeNewGRF, 7, "Trailers"),
	}})
	c := testClient(f, Options{})

	tests := []struct {
		query         string
		limit, offset int
		want          string
		total         int
	}{
		{query: " TRAIN ", want: "train,Trains of Europe,Big train set,yankee,zulu", total: 5},
		{query: "train", limit: 2, offset: 1, want: "Trains of Europe,Big train set", total: 5},
		{query: "train", limit: 10, offset: 4, want: "zulu", total: 5},
		{query: "train", offset: 5, want: "", total: 5},
		{query: "train", offset: int(^uint(0) >> 1), want: "", total: 5},
		{query: "train", limit: 1, offset: -3, want: "train", total: 5},
		{query: "abcd0001", want: "xray", total: 1},
		{query: "nothing", want: "", total: 0},
		{query: "", limit: 3, want: "Big train set,Trailers,train", total: 7},
	}
	for _, tt := range tests {
		got, err := c.Search(t.Context(), "newgrf", tt.query, tt.limit, tt.offset, false)
		if err != nil {
			t.Fatal(err)
		}
		if names(got.Items) != tt.want || got.Total != tt.total || got.Items == nil || got.UpdatedAt.IsZero() {
			t.Errorf("Search(%q, %d, %d) = %q of %d, want %q of %d",
				tt.query, tt.limit, tt.offset, names(got.Items), got.Total, tt.want, tt.total)
		}
	}
	if f.listCount() != 1 {
		t.Errorf("%d list requests, want 1", f.listCount())
	}
	if _, err := c.Search(t.Context(), "newgrf", "", 0, 0, true); err != nil || f.listCount() != 2 {
		t.Errorf("forced search: %v after %d requests", err, f.listCount())
	}
	if _, err := c.Search(t.Context(), "nope", "", 0, 0, false); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("unknown type: %v", err)
	}
}

func TestSearchLimits(t *testing.T) {
	t.Parallel()
	var items []item
	for i := range 150 {
		items = append(items, newItem(TypeScenario, uint32(i+1), fmt.Sprintf("map %03d", i)))
	}
	c := testClient(startFake(t, &fakeContent{items: items}), Options{})
	for limit, want := range map[int]int{-1: 50, 0: 50, 7: 7, 100: 100, 1000: 100} {
		got, err := c.Search(t.Context(), "scenario", "map", limit, 0, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Items) != want || got.Total != 150 {
			t.Errorf("limit %d: %d of %d items, want %d", limit, len(got.Items), got.Total, want)
		}
	}
}

func TestResolveWithDependencies(t *testing.T) {
	t.Parallel()
	f := startFake(t, &fakeContent{items: []item{
		newItem(TypeScenario, 1, "map", 2, 3),
		newItem(TypeNewGRF, 2, "two", 4, 1), // back to the map
		newItem(TypeNewGRF, 3, "three", 4, 3),
		newItem(TypeNewGRF, 4, "four", 2),
		newItem(TypeScenario, 5, "plain"),
		newItem(TypeScenario, 6, "broken", 2, 404),
	}})
	c := testClient(f, Options{})
	start := time.Now()

	got, err := c.ResolveWithDependencies(t.Context(), "scenario", 1)
	if err != nil {
		t.Fatal(err)
	}
	if names(got) != "map,two,three,four" {
		t.Errorf("resolved %s", names(got))
	}
	// One end marker for the list, then one request per level, each ending in
	// the content known to exist.
	if asked := fmt.Sprint(f.requestsByID()[1:]); asked != "[[2 3 1] [4 1]]" {
		t.Errorf("requests by ID = %s", asked)
	}

	got, err = c.ResolveWithDependencies(t.Context(), "scenario", 5)
	if err != nil || names(got) != "plain" || got[0].Dependencies == nil {
		t.Errorf("without dependencies: %v, %v", got, err)
	}
	if _, err := c.ResolveWithDependencies(t.Context(), "scenario", 6); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing dependency: %v", err)
	}
	if _, err := c.ResolveWithDependencies(t.Context(), "scenario", 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("content of another type: %v", err)
	}
	for _, id := range []uint32{0, invalidContentID} {
		if _, err := c.ResolveWithDependencies(t.Context(), "scenario", id); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("ID %d: %v", id, err)
		}
	}
	if _, err := c.ResolveWithDependencies(t.Context(), "nope", 1); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("unknown type: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("took %v: an exchange waited for silence", elapsed)
	}

	// Dependencies already in a catalog are not asked for again.
	if _, _, err := c.List(t.Context(), "newgrf", false); err != nil {
		t.Fatal(err)
	}
	asked := len(f.requestsByID())
	if got, err = c.ResolveWithDependencies(t.Context(), "scenario", 1); err != nil || names(got) != "map,two,three,four" {
		t.Errorf("from cache: %s, %v", names(got), err)
	}
	if len(f.requestsByID()) != asked {
		t.Errorf("requests by ID = %v", f.requestsByID()[asked:])
	}
}

func TestResolveLimit(t *testing.T) {
	t.Parallel()
	chain := func(length int) []item {
		var items []item
		for i := 1; i <= length; i++ {
			var deps []uint32
			if i < length {
				deps = []uint32{uint32(i + 1)}
			}
			items = append(items, newItem(TypeNewGRF, uint32(i), fmt.Sprint(i), deps...))
		}
		return items
	}
	c := testClient(startFake(t, &fakeContent{items: chain(maxResolved)}), Options{})
	if got, err := c.ResolveWithDependencies(t.Context(), "newgrf", 1); err != nil || len(got) != maxResolved {
		t.Errorf("%d entries: %d resolved, %v", maxResolved, len(got), err)
	}
	c = testClient(startFake(t, &fakeContent{items: chain(maxResolved + 1)}), Options{})
	if _, err := c.ResolveWithDependencies(t.Context(), "newgrf", 1); !errors.Is(err, ErrTooLarge) {
		t.Errorf("%d entries: %v, want ErrTooLarge", maxResolved+1, err)
	}
}
