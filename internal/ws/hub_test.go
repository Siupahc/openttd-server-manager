package ws

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"openttd-server-manager/internal/events"
)

const testTimeout = 5 * time.Second

type message struct {
	Type      string         `json:"type"`
	ServerID  string         `json:"serverId"`
	Timestamp time.Time      `json:"timestamp"`
	Data      map[string]any `json:"data"`
}

type fixture struct {
	bus *events.Bus
	hub *Hub
	url string
}

func newFixture(t *testing.T, opts Options) fixture {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	bus := events.NewBus(logger)
	opts.Bus, opts.Logger = bus, logger
	if opts.Version == "" {
		opts.Version = "test-version"
	}
	hub, err := NewHub(opts)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	srv := httptest.NewServer(hub)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		defer cancel()
		if err := hub.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		srv.Close()
		bus.Close()
	})
	return fixture{bus: bus, hub: hub, url: "ws" + strings.TrimPrefix(srv.URL, "http")}
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
	t.Cleanup(cancel)
	return ctx
}

func dialRaw(t *testing.T, url string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.Dial(testContext(t), url, nil)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

// dial connects and consumes the greeting.
func dial(t *testing.T, url string) *websocket.Conn {
	t.Helper()
	conn := dialRaw(t, url)
	expect(t, conn, "system.hello")
	expect(t, conn, "snapshot")
	return conn
}

func read(t *testing.T, conn *websocket.Conn) message {
	t.Helper()
	typ, data, err := conn.Read(testContext(t))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if typ != websocket.MessageText {
		t.Fatalf("message type = %v", typ)
	}
	var msg message
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("decode %s: %v", data, err)
	}
	return msg
}

func expect(t *testing.T, conn *websocket.Conn, wantType string) message {
	t.Helper()
	msg := read(t, conn)
	if msg.Type != wantType {
		t.Fatalf("got %+v, want type %q", msg, wantType)
	}
	if msg.Timestamp.IsZero() || msg.Data == nil {
		t.Fatalf("incomplete envelope %+v", msg)
	}
	return msg
}

func send(t *testing.T, conn *websocket.Conn, raw string) {
	t.Helper()
	if err := conn.Write(testContext(t), websocket.MessageText, []byte(raw)); err != nil {
		t.Fatalf("Write: %v", err)
	}
}

// roundTrip pings the server, proving that all earlier messages were processed.
func roundTrip(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	send(t, conn, `{"type":"ping"}`)
	expect(t, conn, "pong")
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestNewHubRequiresBus(t *testing.T) {
	if _, err := NewHub(Options{}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestHandshake(t *testing.T) {
	f := newFixture(t, Options{})
	conn := dialRaw(t, f.url)

	hello := expect(t, conn, "system.hello")
	if hello.ServerID != "" || hello.Data["version"] != "test-version" {
		t.Errorf("hello = %+v", hello)
	}
	if _, err := time.Parse(time.RFC3339, hello.Data["serverTime"].(string)); err != nil {
		t.Errorf("serverTime: %v", err)
	}
	snapshot := expect(t, conn, "snapshot")
	if servers, ok := snapshot.Data["servers"].([]any); !ok || len(servers) != 0 {
		t.Errorf("default snapshot = %+v", snapshot.Data)
	}
}

type snapshotFunc func(context.Context) (any, error)

func (f snapshotFunc) GetSnapshot(ctx context.Context) (any, error) { return f(ctx) }

func TestCustomSnapshot(t *testing.T) {
	f := newFixture(t, Options{Snapshot: snapshotFunc(func(context.Context) (any, error) {
		return map[string]any{"servers": []string{"a"}}, nil
	})})
	conn := dialRaw(t, f.url)
	expect(t, conn, "system.hello")
	if got := expect(t, conn, "snapshot").Data["servers"].([]any); len(got) != 1 || got[0] != "a" {
		t.Errorf("servers = %v", got)
	}
}

func TestSnapshotFailure(t *testing.T) {
	f := newFixture(t, Options{Snapshot: snapshotFunc(func(context.Context) (any, error) {
		return nil, errors.New("secret internal detail")
	})})
	conn := dialRaw(t, f.url)
	expect(t, conn, "system.hello")
	msg := expect(t, conn, "error")
	if msg.Data["code"] != CodeSnapshotFailed || strings.Contains(msg.Data["message"].(string), "secret") {
		t.Errorf("error = %+v", msg.Data)
	}
	_, _, err := conn.Read(testContext(t))
	if got := websocket.CloseStatus(err); got != websocket.StatusInternalError {
		t.Errorf("close status = %v (%v)", got, err)
	}
}

func TestEventsDuringSnapshotFollowIt(t *testing.T) {
	var bus *events.Bus
	ready := make(chan struct{})
	f := newFixture(t, Options{Snapshot: snapshotFunc(func(context.Context) (any, error) {
		<-ready
		bus.Publish(events.Event{Type: events.TypeServerStateChanged, ServerID: "a"})
		return map[string]any{"servers": []any{}}, nil
	})})
	bus = f.bus
	close(ready)

	conn := dial(t, f.url)
	expect(t, conn, "server.state_changed")
}

func TestPingPong(t *testing.T) {
	f := newFixture(t, Options{})
	conn := dial(t, f.url)
	send(t, conn, `{"type":"ping"}`)
	pong := expect(t, conn, "pong")
	if _, err := time.Parse(time.RFC3339, pong.Data["timestamp"].(string)); err != nil {
		t.Errorf("timestamp: %v", err)
	}
}

func TestInvalidMessagesKeepConnectionOpen(t *testing.T) {
	f := newFixture(t, Options{})
	conn := dial(t, f.url)

	tests := []struct{ raw, code string }{
		{`not json`, CodeInvalidMessage},
		{`[]`, CodeInvalidMessage},
		{`{}`, CodeInvalidMessage},
		{`{"type":"nope"}`, CodeUnsupported},
		{`{"type":"console.command","serverId":"a","data":{"command":"help"}}`, CodeUnsupported},
		{`{"type":"chat.send","serverId":"a"}`, CodeUnsupported},
		{`{"type":"subscribe","topics":["logs"]}`, CodeInvalidMessage},
		{`{"type":"subscribe","serverId":"a","topics":[]}`, CodeInvalidMessage},
		{`{"type":"subscribe","serverId":"a","topics":["bogus"]}`, CodeUnknownTopic},
		{`{"type":"subscribe","serverId":"a","topics":"logs"}`, CodeInvalidMessage},
	}
	for _, tc := range tests {
		send(t, conn, tc.raw)
		if got := expect(t, conn, "error").Data["code"]; got != tc.code {
			t.Errorf("%s: code = %v, want %s", tc.raw, got, tc.code)
		}
	}

	if err := conn.Write(testContext(t), websocket.MessageBinary, []byte{1}); err != nil {
		t.Fatal(err)
	}
	expect(t, conn, "error")
	roundTrip(t, conn)
}

func TestGlobalEventsReachAllClients(t *testing.T) {
	f := newFixture(t, Options{})
	conns := []*websocket.Conn{dial(t, f.url), dial(t, f.url)}

	types := []events.EventType{
		events.TypeServerStateChanged,
		events.TypeServerPlayersUpdated,
		events.TypeServerDateChanged,
	}
	for _, typ := range types {
		f.bus.Publish(events.Event{Type: typ, ServerID: "a", Data: map[string]any{"n": 1}})
	}
	for _, conn := range conns {
		for _, typ := range types {
			if msg := expect(t, conn, string(typ)); msg.ServerID != "a" || msg.Data["n"] != float64(1) {
				t.Errorf("event = %+v", msg)
			}
		}
	}
}

// publishAll emits one event per scoped topic for serverID, followed by a
// global marker that every client receives.
func publishAll(bus *events.Bus, serverID string) {
	for _, typ := range []events.EventType{events.TypeServerLog, events.TypeServerConsole, events.TypeServerMetrics} {
		bus.Publish(events.Event{Type: typ, ServerID: serverID})
	}
	bus.Publish(events.Event{Type: events.TypeServerStateChanged, ServerID: "marker"})
}

// untilMarker returns the "type@serverId" of every event preceding the marker.
func untilMarker(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	var got []string
	for {
		msg := read(t, conn)
		if msg.ServerID == "marker" {
			return strings.Join(got, " ")
		}
		got = append(got, msg.Type+"@"+msg.ServerID)
	}
}

func TestTopicFiltering(t *testing.T) {
	f := newFixture(t, Options{})
	conn := dial(t, f.url)

	check := func(serverID, want string) {
		t.Helper()
		publishAll(f.bus, serverID)
		if got := untilMarker(t, conn); got != want {
			t.Errorf("events for %q = %q, want %q", serverID, got, want)
		}
	}
	update := func(raw string) {
		t.Helper()
		send(t, conn, raw)
		roundTrip(t, conn)
	}

	check("a", "")

	update(`{"type":"subscribe","serverId":"a","topics":["logs","metrics"]}`)
	check("a", "server.log@a server.metrics@a")
	check("b", "")

	update(`{"type":"unsubscribe","serverId":"a","topics":["logs"]}`)
	check("a", "server.metrics@a")

	update(`{"type":"subscribe","serverId":"*","topics":["console"]}`)
	check("b", "server.console@b")

	update(`{"type":"subscribe","serverId":"b","topics":["*"]}`)
	check("b", "server.log@b server.console@b server.metrics@b")

	update(`{"type":"unsubscribe","serverId":"b","topics":["*"]}`)
	check("b", "server.console@b")

	update(`{"type":"unsubscribe","serverId":"*","topics":["*"]}`)
	check("a", "")
	check("b", "")
}

func TestUnknownTopicStillAppliesKnownOnes(t *testing.T) {
	f := newFixture(t, Options{})
	conn := dial(t, f.url)
	send(t, conn, `{"type":"subscribe","serverId":"a","topics":["bogus","logs"]}`)
	expect(t, conn, "error")
	publishAll(f.bus, "a")
	if got := untilMarker(t, conn); got != "server.log@a" {
		t.Errorf("events = %q", got)
	}
}

func TestSubscriptionsArePerClient(t *testing.T) {
	f := newFixture(t, Options{})
	subscribed, other := dial(t, f.url), dial(t, f.url)
	send(t, subscribed, `{"type":"subscribe","serverId":"a","topics":["logs"]}`)
	roundTrip(t, subscribed)

	publishAll(f.bus, "a")
	if got := untilMarker(t, subscribed); got != "server.log@a" {
		t.Errorf("subscribed client got %q", got)
	}
	if got := untilMarker(t, other); got != "" {
		t.Errorf("other client got %q", got)
	}
}

func TestSubscriptionLimit(t *testing.T) {
	c := &client{subs: make(map[subscription]struct{})}
	for i := range maxSubscriptions {
		if !c.subscribe(strconv.Itoa(i), []string{TopicLogs}) {
			t.Fatalf("rejected subscription %d", i)
		}
	}
	if c.subscribe("one-too-many", []string{TopicLogs}) {
		t.Fatal("limit not enforced")
	}
}

func TestSlowClientIsStopped(t *testing.T) {
	c := &client{send: make(chan []byte, 1), quit: make(chan struct{})}
	c.enqueue(nil)
	c.enqueue(nil)
	c.enqueue(nil)
	select {
	case <-c.quit:
	default:
		t.Fatal("client with a full queue was not stopped")
	}
	if c.closeCode != websocket.StatusTryAgainLater {
		t.Errorf("close code = %v", c.closeCode)
	}
}

func TestKeepAlive(t *testing.T) {
	f := newFixture(t, Options{PingInterval: 10 * time.Millisecond, PongTimeout: testTimeout})
	var pings atomic.Int32
	conn, _, err := websocket.Dial(testContext(t), f.url, &websocket.DialOptions{
		OnPingReceived: func(context.Context, []byte) bool {
			// Publish once several keepalives have been answered.
			if pings.Add(1) == 5 {
				f.bus.Publish(events.Event{Type: events.TypeServerStateChanged})
			}
			return true
		},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	expect(t, conn, "system.hello")
	expect(t, conn, "snapshot")
	// Reading is what lets the client library answer the server's pings.
	expect(t, conn, "server.state_changed")
}

func TestUnresponsiveClientIsDropped(t *testing.T) {
	f := newFixture(t, Options{PingInterval: 10 * time.Millisecond, PongTimeout: 50 * time.Millisecond})
	dial(t, f.url) // never reads again, so pings go unanswered
	waitFor(t, "client removal", func() bool { return f.hub.ClientCount() == 0 })
}

func TestCleanDisconnect(t *testing.T) {
	f := newFixture(t, Options{})
	conn := dial(t, f.url)
	waitFor(t, "registration", func() bool { return f.hub.ClientCount() == 1 })
	if err := conn.Close(websocket.StatusNormalClosure, "bye"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitFor(t, "unregistration", func() bool { return f.hub.ClientCount() == 0 })
	// Publishing after a disconnect must be harmless.
	f.bus.Publish(events.Event{Type: events.TypeServerStateChanged})
}

func TestShutdown(t *testing.T) {
	f := newFixture(t, Options{})
	conn := dial(t, f.url)

	closeErr := make(chan error, 1)
	readCtx := testContext(t)
	go func() {
		_, _, err := conn.Read(readCtx)
		closeErr <- err
	}()

	if err := f.hub.Shutdown(testContext(t)); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := <-closeErr; websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Errorf("client saw %v, want going away", err)
	}
	if n := f.hub.ClientCount(); n != 0 {
		t.Errorf("ClientCount = %d", n)
	}

	late := dialRaw(t, f.url)
	_, _, err := late.Read(testContext(t))
	if websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Errorf("late client saw %v, want going away", err)
	}
}

func TestCrossOriginRejected(t *testing.T) {
	f := newFixture(t, Options{})
	conn, resp, err := websocket.Dial(testContext(t), f.url, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {"http://evil.example"}},
	})
	if err == nil {
		_ = conn.CloseNow()
		t.Fatal("cross-origin connection was accepted")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("response = %+v", resp)
	}
}
