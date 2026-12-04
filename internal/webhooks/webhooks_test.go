package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/db"
	"openttd-server-manager/internal/events"
)

const testSecret = "s3cr3t-signing-key"

func newStore(t *testing.T) *Store {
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
	s, err := NewStore(conn)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return s
}

func create(t *testing.T, s *Store, req CreateRequest) Webhook {
	t.Helper()
	if req.Name == "" {
		req.Name = "hook"
	}
	if req.Events == nil {
		req.Events = []string{"*"}
	}
	w, err := s.Create(t.Context(), req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return w
}

type captured struct {
	method string
	header http.Header
	body   []byte
}

func receiver(t *testing.T, status int) (*httptest.Server, <-chan captured) {
	t.Helper()
	ch := make(chan captured, 32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		ch <- captured{r.Method, r.Header.Clone(), body}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, ch
}

func receive(t *testing.T, ch <-chan captured) captured {
	t.Helper()
	select {
	case c := <-ch:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("no delivery")
		return captured{}
	}
}

func newDispatcher(t *testing.T, s *Store, bus *events.Bus, logs io.Writer) *Dispatcher {
	t.Helper()
	if logs == nil {
		logs = io.Discard
	}
	d, err := NewDispatcher(DispatcherOptions{
		Store: s, Bus: bus, Logger: slog.New(slog.NewTextHandler(logs, nil)),
		ServerName: func(id string) string { return "Name of " + id },
	})
	if err != nil {
		t.Fatalf("NewDispatcher: %v", err)
	}
	t.Cleanup(func() {
		if err := d.Shutdown(context.Background()); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
	})
	return d
}

func publish(bus *events.Bus, serverID, action, summary string) {
	bus.Publish(events.Event{Type: events.TypeServerActivity, ServerID: serverID, Data: activity.Entry{
		ServerID: serverID, Actor: "admin", Action: action, Summary: summary,
		CreatedAt: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC),
	}})
}

func TestCRUDNeverLeaksSecret(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	if list, err := s.List(ctx); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("empty List = %#v, %v", list, err)
	}
	a := create(t, s, CreateRequest{Name: "  first ", URL: "https://example.com/a", Secret: testSecret})
	if !strings.HasPrefix(a.ID, "wh_") || len(a.ID) != 15 || a.Name != "first" ||
		a.Format != FormatGeneric || !a.Enabled || !a.HasSecret {
		t.Fatalf("created = %+v", a)
	}
	time.Sleep(20 * time.Millisecond) // distinct creation times on coarse clocks
	off := false
	b := create(t, s, CreateRequest{URL: "http://example.com/b", Enabled: &off})
	if b.Enabled || b.HasSecret {
		t.Fatalf("created = %+v", b)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 2 || list[0].ID != b.ID || list[1].ID != a.ID {
		t.Fatalf("List = %+v, %v", list, err)
	}
	got, err := s.Get(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{a, got, list} {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(testSecret)) || bytes.Contains(raw, []byte(`"secret"`)) {
			t.Fatalf("secret leaked: %s", raw)
		}
	}

	secretOf := func() string {
		t.Helper()
		r, err := s.getRecord(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		return r.secret
	}
	update := func(req UpdateRequest) Webhook {
		t.Helper()
		w, err := s.Update(ctx, a.ID, req)
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		return w
	}
	name, format, evs := "renamed", FormatSlack, []string{"player.", "player."}
	u := update(UpdateRequest{Name: &name, Format: &format, Events: &evs})
	if u.Name != name || u.Format != format || !slices.Equal(u.Events, []string{"player."}) ||
		u.URL != a.URL || !u.HasSecret || secretOf() != testSecret || u.CreatedAt != a.CreatedAt {
		t.Fatalf("updated = %+v", u)
	}
	replaced, empty := "other", ""
	update(UpdateRequest{Secret: &replaced})
	if secretOf() != replaced {
		t.Fatal("secret not replaced")
	}
	if u = update(UpdateRequest{Secret: &empty}); u.HasSecret || secretOf() != "" {
		t.Fatal("secret not cleared")
	}
	bad := "ftp://x"
	if _, err := s.Update(ctx, a.ID, UpdateRequest{URL: &bad, Name: &replaced}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid Update = %v", err)
	}
	if got, err = s.Get(ctx, a.ID); err != nil || got.Name != name || got.URL != a.URL {
		t.Fatalf("invalid update changed the row: %+v, %v", got, err)
	}

	if err := s.RecordDelivery(ctx, a.ID, 500, strings.Repeat("é", 600), time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, err = s.Get(ctx, a.ID); err != nil || got.LastStatus != 500 || got.LastSentAt == "" ||
		len(got.LastError) > maxErrorBytes {
		t.Fatalf("after RecordDelivery: %+v, %v", got, err)
	}

	if err := s.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	_, getErr := s.Get(ctx, a.ID)
	_, updErr := s.Update(ctx, a.ID, UpdateRequest{})
	for _, err := range []error{getErr, updErr, s.Delete(ctx, a.ID), s.RecordDelivery(ctx, a.ID, 200, "", time.Now())} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("error = %v, want ErrNotFound", err)
		}
	}
}

func TestValidation(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	valid := func() CreateRequest {
		return CreateRequest{Name: "n", URL: "https://example.com/hook", Events: []string{"*"}}
	}
	tests := map[string]func(*CreateRequest){
		"empty name":        func(r *CreateRequest) { r.Name = "  " },
		"long name":         func(r *CreateRequest) { r.Name = strings.Repeat("a", 81) },
		"control name":      func(r *CreateRequest) { r.Name = "a\nb" },
		"empty url":         func(r *CreateRequest) { r.URL = "" },
		"scheme":            func(r *CreateRequest) { r.URL = "ftp://example.com" },
		"no scheme":         func(r *CreateRequest) { r.URL = "example.com/x" },
		"no host":           func(r *CreateRequest) { r.URL = "http:///x" },
		"port only":         func(r *CreateRequest) { r.URL = "http://:80/x" },
		"userinfo":          func(r *CreateRequest) { r.URL = "https://u:p@example.com" },
		"control url":       func(r *CreateRequest) { r.URL = "https://example.com/a\r\nb" },
		"long url":          func(r *CreateRequest) { r.URL = "https://example.com/" + strings.Repeat("a", 2048) },
		"format":            func(r *CreateRequest) { r.Format = "teams" },
		"no events":         func(r *CreateRequest) { r.Events = nil },
		"empty event":       func(r *CreateRequest) { r.Events = []string{""} },
		"bad event":         func(r *CreateRequest) { r.Events = []string{"player.*"} },
		"upper event":       func(r *CreateRequest) { r.Events = []string{"Player.joined"} },
		"many events":       func(r *CreateRequest) { r.Events = slices.Repeat([]string{"a"}, 51) },
		"long secret":       func(r *CreateRequest) { r.Secret = strings.Repeat("a", 257) },
		"control secret":    func(r *CreateRequest) { r.Secret = "a\x00" },
		"control server id": func(r *CreateRequest) { r.ServerID = "a\tb" },
	}
	for name, mutate := range tests {
		req := valid()
		mutate(&req)
		if _, err := s.Create(t.Context(), req); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: error = %v, want ErrInvalidInput", name, err)
		}
	}
	req := valid()
	req.Name = strings.Repeat("é", 80)
	req.Secret = strings.Repeat("a", 256)
	if _, err := s.Create(t.Context(), req); err != nil {
		t.Errorf("limits rejected: %v", err)
	}
	for _, e := range SupportedEvents() {
		if !validEvent(e) {
			t.Errorf("supported event %q is invalid", e)
		}
	}
}

func TestMatching(t *testing.T) {
	t.Parallel()
	tests := []struct {
		patterns []string
		action   string
		want     bool
	}{
		{[]string{"*"}, "player.joined", true},
		{[]string{"player.joined"}, "player.joined", true},
		{[]string{"player."}, "player.banned", true},
		{[]string{"player"}, "player.banned", false},
		{[]string{"server.", "save.created"}, "save.deleted", false},
		{nil, "x", false},
	}
	for _, tt := range tests {
		if got := MatchesEvent(tt.patterns, tt.action); got != tt.want {
			t.Errorf("MatchesEvent(%v, %q) = %v", tt.patterns, tt.action, got)
		}
	}

	s := newStore(t)
	off := false
	const u = "http://example.com"
	global := create(t, s, CreateRequest{URL: u, Secret: testSecret})
	own := create(t, s, CreateRequest{URL: u, ServerID: "srv-1", Events: []string{"player."}})
	create(t, s, CreateRequest{URL: u, ServerID: "srv-2"})
	create(t, s, CreateRequest{URL: u, Enabled: &off})
	ids := func(serverID, action string) []string {
		t.Helper()
		records, err := s.listMatching(t.Context(), serverID, action)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range records {
			if r.ID == global.ID && r.secret != testSecret {
				t.Error("secret missing from matching record")
			}
			out = append(out, r.ID)
		}
		slices.Sort(out)
		return out
	}
	both := []string{global.ID, own.ID}
	slices.Sort(both)
	if got := ids("srv-1", "player.left"); !slices.Equal(got, both) {
		t.Errorf("srv-1 player = %v", got)
	}
	if got := ids("srv-1", "server.started"); !slices.Equal(got, []string{global.ID}) {
		t.Errorf("srv-1 server = %v", got)
	}
	if got := ids("", "newgrf.uploaded"); !slices.Equal(got, []string{global.ID}) {
		t.Errorf("global = %v", got)
	}
}

func TestSendTestGenericSignature(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	srv, ch := receiver(t, http.StatusOK)
	d := newDispatcher(t, s, events.NewBus(nil), nil)
	w := create(t, s, CreateRequest{URL: srv.URL, Secret: testSecret, ServerID: "srv-1"})

	result, err := d.SendTest(t.Context(), w.ID)
	if err != nil || !result.OK || result.StatusCode != 200 || result.Error != "" {
		t.Fatalf("SendTest = %+v, %v", result, err)
	}
	c := receive(t, ch)
	mac := hmac.New(sha256.New, []byte(testSecret))
	mac.Write(c.body)
	if want := "sha256=" + hex.EncodeToString(mac.Sum(nil)); c.header.Get("X-OpenTTD-Signature-256") != want {
		t.Errorf("signature = %q, want %q", c.header.Get("X-OpenTTD-Signature-256"), want)
	}
	if c.method != http.MethodPost || c.header.Get("X-OpenTTD-Event") != "webhook.test" ||
		c.header.Get("User-Agent") != "OpenTTD-Server-Manager" || c.header.Get("Content-Type") != "application/json" {
		t.Errorf("request = %s %v", c.method, c.header)
	}
	var p Payload
	if err := json.Unmarshal(c.body, &p); err != nil || p.Event != "webhook.test" || p.ServerName != "Name of srv-1" {
		t.Errorf("payload = %+v, %v", p, err)
	}
	got, err := s.Get(t.Context(), w.ID)
	if err != nil || got.LastStatus != 200 || got.LastError != "" || got.LastSentAt == "" {
		t.Errorf("stored = %+v, %v", got, err)
	}

	unsigned := create(t, s, CreateRequest{URL: srv.URL})
	if _, err := d.SendTest(t.Context(), unsigned.ID); err != nil {
		t.Fatal(err)
	}
	if sig := receive(t, ch).header.Get("X-OpenTTD-Signature-256"); sig != "" {
		t.Errorf("unsigned webhook has signature %q", sig)
	}
	if _, err := d.SendTest(t.Context(), "wh_missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing = %v", err)
	}
}

func TestSendTestFailures(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	d := newDispatcher(t, s, events.NewBus(nil), nil)
	srv, _ := receiver(t, http.StatusInternalServerError)
	w := create(t, s, CreateRequest{URL: srv.URL})
	result, err := d.SendTest(t.Context(), w.ID)
	if err != nil || result.OK || result.StatusCode != 500 || result.Error == "" {
		t.Fatalf("SendTest = %+v, %v", result, err)
	}
	if got, err := s.Get(t.Context(), w.ID); err != nil || got.LastStatus != 500 || got.LastError == "" {
		t.Errorf("stored = %+v, %v", got, err)
	}

	for name, location := range map[string]string{"scheme": "file:///etc/passwd", "method": srv.URL} {
		redirect := httptest.NewServer(http.RedirectHandler(location, http.StatusFound))
		defer redirect.Close()
		w = create(t, s, CreateRequest{URL: redirect.URL + "/TOKEN"})
		result, err = d.SendTest(t.Context(), w.ID)
		if err != nil || result.OK || !strings.Contains(result.Error, "redirect") ||
			strings.Contains(result.Error, "TOKEN") {
			t.Errorf("%s redirect = %+v, %v", name, result, err)
		}
	}

	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	w = create(t, s, CreateRequest{URL: dead.URL + "/TOKEN"})
	result, err = d.SendTest(t.Context(), w.ID)
	if err != nil || result.OK || result.StatusCode != 0 || result.Error == "" ||
		strings.Contains(result.Error, "TOKEN") {
		t.Errorf("unreachable = %+v, %v", result, err)
	}
}

func TestChatFormats(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	d := newDispatcher(t, s, events.NewBus(nil), nil)
	srv, ch := receiver(t, http.StatusNoContent)

	w := create(t, s, CreateRequest{URL: srv.URL, Format: FormatDiscord, Secret: testSecret})
	if r, err := d.SendTest(t.Context(), w.ID); err != nil || !r.OK {
		t.Fatalf("discord = %+v, %v", r, err)
	}
	c := receive(t, ch)
	var discord discordMessage
	if err := json.Unmarshal(c.body, &discord); err != nil || len(discord.Embeds) != 1 {
		t.Fatalf("discord body = %s, %v", c.body, err)
	}
	e := discord.Embeds[0]
	if e.Title != "Webhook test" || e.Description == "" || e.Color != colorBlue || len(e.Fields) != 2 {
		t.Errorf("embed = %+v", e)
	}
	if _, err := time.Parse(time.RFC3339, e.Timestamp); err != nil {
		t.Errorf("timestamp: %v", err)
	}
	if c.header.Get(headerSignature) != "" {
		t.Error("discord request is signed")
	}

	w = create(t, s, CreateRequest{URL: srv.URL, Format: FormatSlack})
	if r, err := d.SendTest(t.Context(), w.ID); err != nil || !r.OK {
		t.Fatalf("slack = %+v, %v", r, err)
	}
	var slack slackMessage
	c = receive(t, ch)
	if err := json.Unmarshal(c.body, &slack); err != nil || slack.Text == "" || len(slack.Attachments) != 1 {
		t.Fatalf("slack body = %s, %v", c.body, err)
	}
	if a := slack.Attachments[0]; a.Color != "#3498db" || a.Title == "" || a.Text == "" || len(a.Fields) != 2 {
		t.Errorf("attachment = %+v", a)
	}

	hostile := Payload{Event: "player.joined", Summary: "<!channel> [x](http://evil) " + strings.Repeat("é", 3000)}
	if got := slackPayload(hostile).Text; strings.Contains(got, "<!channel>") || len(got) > maxTextBytes {
		t.Error("slack text not escaped or truncated")
	}
	if got := discordPayload(hostile).Embeds[0].Description; strings.Contains(got, "[x]") || len(got) > maxTextBytes {
		t.Error("discord description not escaped or truncated")
	}
	for action, want := range map[string]int{
		"server.started": colorGreen, "player.joined": colorGreen, "save.created": colorGreen,
		"server.crashed": colorRed, "player.banned": colorRed, "backup.deleted": colorRed,
		"player.kicked": colorAmber, "server.stopped": colorAmber, "company.reset": colorAmber,
		"config.updated": colorBlue, "player.moved": colorPurple,
	} {
		if got := color(action); got != want {
			t.Errorf("color(%s) = %#x, want %#x", action, got, want)
		}
	}
}

func TestDispatcherDeliversBusEvents(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	bus := events.NewBus(nil)
	defer bus.Close()
	srv, ch := receiver(t, http.StatusOK)
	w := create(t, s, CreateRequest{URL: srv.URL, ServerID: "srv-1", Events: []string{"player."}})
	changed, unsubscribe := bus.Subscribe(events.Filter{Types: []events.EventType{events.TypeWebhooksChanged}})
	defer unsubscribe()
	d := newDispatcher(t, s, bus, nil)

	bus.Publish(events.Event{Type: events.TypeServerActivity, Data: "garbage"})
	publish(bus, "srv-2", "player.joined", "other server")
	publish(bus, "srv-1", "server.started", "other action")
	publish(bus, "srv-1", "player.joined", "Alice joined")

	var p Payload
	if err := json.Unmarshal(receive(t, ch).body, &p); err != nil {
		t.Fatal(err)
	}
	if p.Event != "player.joined" || p.Summary != "Alice joined" || p.Actor != "admin" ||
		p.ServerID != "srv-1" || p.ServerName != "Name of srv-1" || p.Timestamp.Year() != 2026 {
		t.Errorf("payload = %+v", p)
	}
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("no webhooks.changed event")
	}
	if got, err := s.Get(t.Context(), w.ID); err != nil || got.LastStatus != 200 {
		t.Errorf("stored = %+v, %v", got, err)
	}

	// Shutdown drains what was published before it and ignores what follows.
	for range 5 {
		publish(bus, "srv-1", "player.left", "bye")
	}
	if err := d.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if len(ch) != 5 {
		t.Errorf("drained deliveries = %d, want 5", len(ch))
	}
	publish(bus, "srv-1", "player.left", "late")
	if err := d.Shutdown(t.Context()); err != nil || len(ch) != 5 {
		t.Errorf("second Shutdown = %v, deliveries = %d", err, len(ch))
	}
}

func TestSlowReceiverNeitherBlocksBusNorShutdown(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	bus := events.NewBus(slog.New(slog.NewTextHandler(io.Discard, nil)))
	var hits atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		hits.Add(1)
		<-release
	}))
	defer srv.Close()
	defer close(release) // runs before srv.Close, which waits for the handlers
	w := create(t, s, CreateRequest{URL: srv.URL + "/TOKEN"})
	var logs bytes.Buffer
	d := newDispatcher(t, s, bus, &lockedWriter{w: &logs})

	start := time.Now()
	for range 1000 {
		publish(bus, "srv-1", "player.joined", "x")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("publishing blocked for %v", elapsed)
	}
	for deadline := time.Now().Add(5 * time.Second); hits.Load() < workerCount; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("workers did not start")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := d.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown = %v", err)
	}
	if got, err := s.Get(t.Context(), w.ID); err != nil || got.LastError == "" {
		t.Errorf("aborted delivery not recorded: %+v, %v", got, err)
	}
	if strings.Contains(logs.String(), "TOKEN") {
		t.Error("webhook URL leaked into logs")
	}
}

// lockedWriter makes a buffer safe for the goroutines of a dispatcher.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
