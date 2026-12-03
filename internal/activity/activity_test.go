package activity

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"openttd-server-manager/internal/db"
)

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	conn, err := db.Open(t.Context(), db.Memory)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if err := db.Migrate(t.Context(), conn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return conn
}

func newStore(t *testing.T, conn *sql.DB, opts Options) *Store {
	t.Helper()
	store, err := NewStore(conn, opts)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return store
}

func record(t *testing.T, s *Store, serverID, actor, action, summary string) Entry {
	t.Helper()
	entry, err := s.Record(t.Context(), serverID, actor, action, summary)
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	return entry
}

func list(t *testing.T, s *Store, filter ListFilter) []Entry {
	t.Helper()
	entries, err := s.List(t.Context(), filter)
	if err != nil {
		t.Fatalf("List(%+v): %v", filter, err)
	}
	if entries == nil {
		t.Fatalf("List(%+v) returned a nil slice", filter)
	}
	return entries
}

func summaries(entries []Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Summary
	}
	return out
}

// fill inserts n entries named "1" to "n".
func fill(t *testing.T, s *Store, n int) {
	t.Helper()
	for i := range n {
		record(t, s, "srv-a", "", ActionServerStarted, fmt.Sprint(i+1))
	}
}

func count(t *testing.T, conn *sql.DB) int {
	t.Helper()
	var n int
	if err := conn.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM activity_log`).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

func TestNewStore(t *testing.T) {
	if _, err := NewStore(nil, Options{}); err == nil {
		t.Error("nil database: expected an error")
	}
	conn := openDB(t)
	for _, maxEntries := range []int{0, -1} {
		s := newStore(t, conn, Options{MaxEntries: maxEntries})
		if s.maxEntries != DefaultRetention || s.interval != pruneEvery || s.logger == nil {
			t.Errorf("MaxEntries %d: maxEntries = %d, interval = %d", maxEntries, s.maxEntries, s.interval)
		}
	}
}

func TestRecordAndList(t *testing.T) {
	s := newStore(t, openDB(t), Options{})

	empty := list(t, s, ListFilter{})
	if len(empty) != 0 {
		t.Fatalf("new log = %v", empty)
	}
	if data, err := json.Marshal(empty); err != nil || string(data) != "[]" {
		t.Errorf("empty list marshals to %s, %v", data, err)
	}

	before := time.Now().UTC()
	first := record(t, s, "srv-a", "alice", ActionServerStarted, "first")
	second := record(t, s, "", "", ActionConfigUpdated, "second")
	after := time.Now().UTC()

	if first.ID <= 0 || second.ID <= first.ID {
		t.Errorf("ids = %d, %d", first.ID, second.ID)
	}
	if second.Actor != ActorSystem || second.ServerID != "" {
		t.Errorf("second = %+v", second)
	}
	for _, e := range []Entry{first, second} {
		if e.CreatedAt.Location() != time.UTC || e.CreatedAt.Before(before) || e.CreatedAt.After(after) {
			t.Errorf("CreatedAt = %v, want UTC within [%v, %v]", e.CreatedAt, before, after)
		}
	}

	// What List reads back is exactly what Record returned, newest first.
	if got, want := list(t, s, ListFilter{}), []Entry{second, first}; !slices.Equal(got, want) {
		t.Errorf("List =\n%+v\nwant\n%+v", got, want)
	}
}

func TestEntryJSON(t *testing.T) {
	data, err := json.Marshal(Entry{
		ID: 7, ServerID: "srv-a", Actor: "alice", Action: ActionPlayerKicked, Summary: "kicked bob",
		CreatedAt: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"id":7,"serverId":"srv-a","actor":"alice","action":"player.kicked","summary":"kicked bob","createdAt":"2026-12-03T12:00:00Z"}`
	if string(data) != want {
		t.Errorf("JSON = %s", data)
	}
}

func TestRecordRejectsInvalidEntries(t *testing.T) {
	conn := openDB(t)
	s := newStore(t, conn, Options{})
	for name, args := range map[string]struct{ action, summary string }{
		"empty action":       {"", "summary"},
		"blank action":       {" \t", "summary"},
		"empty summary":      {ActionServerStarted, ""},
		"blank summary":      {ActionServerStarted, " \r\n\t "},
		"only control chars": {ActionServerStarted, "\x00\x1b‮"},
	} {
		entry, err := s.Record(t.Context(), "srv-a", "alice", args.action, args.summary)
		if !errors.Is(err, ErrInvalidEntry) {
			t.Errorf("%s: err = %v, want ErrInvalidEntry", name, err)
		}
		if entry != (Entry{}) {
			t.Errorf("%s: entry = %+v", name, entry)
		}
	}
	if n := count(t, conn); n != 0 {
		t.Errorf("%d rejected entries were stored", n)
	}
}

func TestRecordSanitizes(t *testing.T) {
	s := newStore(t, openDB(t), Options{})

	e := record(t, s, "srv-a", " \x1b\n ", ActionPlayerJoined, "  line one\r\nline\ttwo\x00\x1b[0m   end‮  ")
	if want := "line one line two [0m end"; e.Summary != want {
		t.Errorf("Summary = %q, want %q", e.Summary, want)
	}
	if e.Actor != ActorSystem {
		t.Errorf("blank actor = %q", e.Actor)
	}

	e = record(t, s, "srv-a", "bad\xff\xfename", ActionPlayerJoined, "caf\xc3 joined")
	if e.Actor != "bad�name" || e.Summary != "caf� joined" {
		t.Errorf("invalid UTF-8: actor %q, summary %q", e.Actor, e.Summary)
	}

	// Multi-byte runes must not be cut in half, whatever the alignment.
	for _, prefix := range []string{"", "a", "ab", "abc"} {
		long := prefix + strings.Repeat("\U0001F682", 400)
		e = record(t, s, "srv-a", long, ActionPlayerJoined, long)
		for _, f := range []struct {
			value string
			limit int
		}{{e.Summary, maxSummaryBytes}, {e.Actor, maxActorBytes}} {
			if len(f.value) > f.limit || len(f.value) <= f.limit-utf8.UTFMax {
				t.Errorf("truncated to %d bytes, limit %d", len(f.value), f.limit)
			}
			if !utf8.ValidString(f.value) || strings.ContainsRune(f.value, utf8.RuneError) {
				t.Errorf("truncation produced invalid UTF-8: %q", f.value)
			}
			if !strings.HasSuffix(f.value, ellipsis) {
				t.Errorf("no ellipsis: %q", f.value)
			}
		}
	}

	exact := strings.Repeat("x", maxSummaryBytes)
	if e = record(t, s, "srv-a", "", ActionSaveCreated, exact); e.Summary != exact {
		t.Errorf("summary at the limit was altered: %d bytes", len(e.Summary))
	}
	if got := list(t, s, ListFilter{Limit: 1})[0]; got != e {
		t.Errorf("stored %+v, returned %+v", got, e)
	}
}

func TestListFilters(t *testing.T) {
	s := newStore(t, openDB(t), Options{})
	record(t, s, "srv-a", "", ActionPlayerJoined, "1")
	record(t, s, "srv-b", "", ActionPlayerLeft, "2")
	record(t, s, "srv-a", "", ActionServerStarted, "3")
	record(t, s, "", "", ActionConfigUpdated, "4")
	record(t, s, "srv-a", "", ActionPlayerKicked, "5")
	record(t, s, "srv-a", "", "playerx.other", "6")

	for name, tc := range map[string]struct {
		filter ListFilter
		want   []string
	}{
		"global":            {ListFilter{}, []string{"6", "5", "4", "3", "2", "1"}},
		"server":            {ListFilter{ServerID: "srv-a"}, []string{"6", "5", "3", "1"}},
		"unknown server":    {ListFilter{ServerID: "srv-z"}, []string{}},
		"exact action":      {ListFilter{Action: ActionPlayerLeft}, []string{"2"}},
		"no implicit match": {ListFilter{Action: "player"}, []string{}},
		"prefix":            {ListFilter{Action: "player."}, []string{"5", "2", "1"}},
		"server and prefix": {ListFilter{ServerID: "srv-a", Action: "player."}, []string{"5", "1"}},
		"injection":         {ListFilter{ServerID: "' OR 1=1 --"}, []string{}},
	} {
		if got := summaries(list(t, s, tc.filter)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestListEscapesWildcards(t *testing.T) {
	s := newStore(t, openDB(t), Options{})
	for _, action := range []string{"player.joined", "a_c.x", "abc.x", "a%.x", "azz.x", `a\b.x`, "ab.x"} {
		record(t, s, "", "", action, action)
	}
	for filter, want := range map[string][]string{
		"%.":            {},
		"_layer.":       {},
		"%":             {},
		"player.%":      {},
		"player.joine_": {},
		"a_c.":          {"a_c.x"},
		"a%.":           {"a%.x"},
		`a\b.`:          {`a\b.x`},
		`a\.`:           {},
	} {
		if got := summaries(list(t, s, ListFilter{Action: filter})); !slices.Equal(got, want) {
			t.Errorf("Action %q: got %v, want %v", filter, got, want)
		}
	}
}

func TestListPagination(t *testing.T) {
	s := newStore(t, openDB(t), Options{})
	fill(t, s, 7)

	var pages [][]string
	filter := ListFilter{ServerID: "srv-a", Limit: 3}
	for {
		page := list(t, s, filter)
		if len(page) == 0 {
			break
		}
		pages = append(pages, summaries(page))
		filter.BeforeID = page[len(page)-1].ID
	}
	want := [][]string{{"7", "6", "5"}, {"4", "3", "2"}, {"1"}}
	if !slices.EqualFunc(pages, want, slices.Equal[[]string]) {
		t.Errorf("pages = %v, want %v", pages, want)
	}
	if got := list(t, s, ListFilter{BeforeID: -5}); len(got) != 7 {
		t.Errorf("negative cursor: %d entries, want 7", len(got))
	}
}

func TestListClampsLimit(t *testing.T) {
	s := newStore(t, openDB(t), Options{})
	fill(t, s, MaxListLimit+10)
	for limit, want := range map[int]int{
		-1:               DefaultListLimit,
		0:                DefaultListLimit,
		1:                1,
		MaxListLimit:     MaxListLimit,
		MaxListLimit + 1: MaxListLimit,
		1 << 30:          MaxListLimit,
	} {
		if got := len(list(t, s, ListFilter{Limit: limit})); got != want {
			t.Errorf("Limit %d: %d entries, want %d", limit, got, want)
		}
	}
}

func TestAutomaticPruning(t *testing.T) {
	for _, maxEntries := range []int{1, 5, 150} {
		t.Run(fmt.Sprint(maxEntries), func(t *testing.T) {
			conn := openDB(t)
			s := newStore(t, conn, Options{MaxEntries: maxEntries})
			interval := min(pruneEvery, maxEntries)
			for i := range maxEntries + 3*interval {
				record(t, s, "srv-a", "", ActionServerStarted, fmt.Sprint(i+1))
				if n := count(t, conn); n >= maxEntries+interval {
					t.Fatalf("after %d writes the log holds %d entries, cap %d", i+1, n, maxEntries)
				}
			}
			newest := list(t, s, ListFilter{Limit: 1})[0].Summary
			if want := fmt.Sprint(maxEntries + 3*interval); newest != want {
				t.Errorf("newest = %s, want %s", newest, want)
			}
		})
	}
}

func TestPrune(t *testing.T) {
	conn := openDB(t)
	fill(t, newStore(t, conn, Options{}), 20)
	s := newStore(t, conn, Options{MaxEntries: 5})

	for _, want := range []int64{15, 0} {
		n, err := s.Prune(t.Context())
		if err != nil || n != want {
			t.Fatalf("Prune = %d, %v, want %d", n, err, want)
		}
	}
	if got, want := summaries(list(t, s, ListFilter{})), []string{"20", "19", "18", "17", "16"}; !slices.Equal(got, want) {
		t.Errorf("kept %v, want %v", got, want)
	}
}

// The write counter is not persisted, so a restarted manager that records only
// a few entries per run must still enforce the cap.
func TestFirstWriteAfterRestartPrunes(t *testing.T) {
	conn := openDB(t)
	fill(t, newStore(t, conn, Options{}), 250)

	record(t, newStore(t, conn, Options{MaxEntries: 200}), "", "", ActionServerStarted, "after restart")
	if n := count(t, conn); n != 200 {
		t.Errorf("entries = %d, want 200", n)
	}
}

func TestRecordSurvivesFailedPruning(t *testing.T) {
	conn := openDB(t)
	var logs bytes.Buffer
	s := newStore(t, conn, Options{MaxEntries: 1, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	if _, err := conn.ExecContext(t.Context(), `CREATE TRIGGER keep BEFORE DELETE ON activity_log
		BEGIN SELECT RAISE(ABORT, 'deletion refused'); END`); err != nil {
		t.Fatal(err)
	}
	fill(t, s, 2)
	if n := count(t, conn); n != 2 {
		t.Errorf("entries = %d, want 2", n)
	}
	if !strings.Contains(logs.String(), "deletion refused") {
		t.Errorf("pruning failure was not logged: %q", logs.String())
	}
	if _, err := s.Prune(t.Context()); err == nil {
		t.Error("Prune: expected an error")
	}
}

func TestDeleteByServer(t *testing.T) {
	s := newStore(t, openDB(t), Options{})
	record(t, s, "srv-a", "", ActionServerCreated, "1")
	record(t, s, "srv-b", "", ActionServerCreated, "2")
	record(t, s, "", "", ActionConfigUpdated, "3")
	record(t, s, "srv-a", "", ActionServerDeleted, "4")

	if err := s.DeleteByServer(t.Context(), ""); err == nil {
		t.Error("empty server id: expected an error")
	}
	for _, id := range []string{"srv-a", "srv-a", "srv-unknown"} {
		if err := s.DeleteByServer(t.Context(), id); err != nil {
			t.Fatalf("DeleteByServer(%s): %v", id, err)
		}
	}
	if got, want := summaries(list(t, s, ListFilter{})), []string{"3", "2"}; !slices.Equal(got, want) {
		t.Errorf("remaining %v, want %v", got, want)
	}
}

func TestClosedDatabase(t *testing.T) {
	conn := openDB(t)
	s := newStore(t, conn, Options{})
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Record(t.Context(), "", "", ActionServerStarted, "x"); err == nil {
		t.Error("Record: expected an error")
	}
	if entries, err := s.List(t.Context(), ListFilter{}); err == nil || entries == nil {
		t.Errorf("List = %v, %v, want an empty slice and an error", entries, err)
	}
	if err := s.DeleteByServer(t.Context(), "srv-a"); err == nil {
		t.Error("DeleteByServer: expected an error")
	}
	if _, err := s.Prune(t.Context()); err == nil {
		t.Error("Prune: expected an error")
	}
}

func TestConcurrentUse(t *testing.T) {
	const writers, perWriter, maxEntries = 8, 60, 100
	conn := openDB(t)
	s := newStore(t, conn, Options{MaxEntries: maxEntries})

	var wg sync.WaitGroup
	ids := make(chan int64, writers*perWriter)
	for w := range writers {
		serverID := fmt.Sprintf("srv-%d", w%2)
		wg.Go(func() {
			for i := range perWriter {
				e, err := s.Record(t.Context(), serverID, "", ActionPlayerJoined, fmt.Sprint(i))
				if err != nil {
					t.Errorf("Record: %v", err)
					return
				}
				ids <- e.ID
			}
		})
		wg.Go(func() {
			for range perWriter {
				entries, err := s.List(t.Context(), ListFilter{ServerID: serverID, Action: "player."})
				if err != nil {
					t.Errorf("List: %v", err)
					return
				}
				if !slices.IsSortedFunc(entries, func(a, b Entry) int { return int(b.ID - a.ID) }) {
					t.Error("List is not ordered newest first")
					return
				}
			}
		})
	}
	wg.Go(func() {
		for range perWriter {
			if _, err := s.Prune(t.Context()); err != nil {
				t.Errorf("Prune: %v", err)
				return
			}
		}
	})
	wg.Wait()
	close(ids)

	seen := make(map[int64]bool)
	for id := range ids {
		if seen[id] {
			t.Errorf("id %d returned twice", id)
		}
		seen[id] = true
	}
	if len(seen) != writers*perWriter {
		t.Errorf("recorded %d entries, want %d", len(seen), writers*perWriter)
	}
	if _, err := s.Prune(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := count(t, conn); n != maxEntries {
		t.Errorf("entries = %d, want %d", n, maxEntries)
	}
}
