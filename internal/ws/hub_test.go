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
	"sync"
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
	t.Parallel()
	if _, err := NewHub(Options{}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestHandshake(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	f := newFixture(t, Options{})
	conn := dial(t, f.url)
	send(t, conn, `{"type":"ping"}`)
	pong := expect(t, conn, "pong")
	if _, err := time.Parse(time.RFC3339, pong.Data["timestamp"].(string)); err != nil {
		t.Errorf("timestamp: %v", err)
	}
}

func TestInvalidMessagesKeepConnectionOpen(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	f := newFixture(t, Options{PingInterval: 10 * time.Millisecond, PongTimeout: 50 * time.Millisecond})
	dial(t, f.url) // never reads again, so pings go unanswered
	waitFor(t, "client removal", func() bool { return f.hub.ClientCount() == 0 })
}

func TestCleanDisconnect(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

type commandFunc func(ctx context.Context, serverID, command string) ([]RconLine, error)

func (f commandFunc) ExecuteConsoleCommand(ctx context.Context, serverID, command string) ([]RconLine, error) {
	return f(ctx, serverID, command)
}

func TestConsoleCommandSuccess(t *testing.T) {
	t.Parallel()
	calls := make(chan string, 1)
	f := newFixture(t, Options{Commands: commandFunc(func(ctx context.Context, serverID, command string) ([]RconLine, error) {
		if _, ok := ctx.Deadline(); !ok {
			return nil, errors.New("no deadline")
		}
		calls <- serverID + " " + command
		return []RconLine{{Colour: 3, Output: "line one"}, {Output: "line two"}}, nil
	})})
	sender, other := dial(t, f.url), dial(t, f.url)

	send(t, sender, `{"type":"console.command","serverId":"srv_a","data":{"command":"status","requestId":"r1"}}`)
	msg := expect(t, sender, "server.rcon_result")
	if got := <-calls; got != "srv_a status" {
		t.Errorf("handler called with %q", got)
	}
	if msg.ServerID != "srv_a" || msg.Data["requestId"] != "r1" || msg.Data["command"] != "status" {
		t.Errorf("result = %+v", msg)
	}
	if _, ok := msg.Data["error"]; ok {
		t.Errorf("unexpected error field: %+v", msg.Data)
	}
	lines := msg.Data["lines"].([]any)
	if len(lines) != 2 {
		t.Fatalf("lines = %v", lines)
	}
	if first := lines[0].(map[string]any); first["colour"] != float64(3) || first["output"] != "line one" {
		t.Errorf("first line = %v", first)
	}
	// The result is private to the sender.
	roundTrip(t, other)
}

func TestConsoleCommandError(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Options{Commands: commandFunc(func(context.Context, string, string) ([]RconLine, error) {
		return nil, errors.New("server is not running")
	})})
	conn := dial(t, f.url)
	send(t, conn, `{"type":"console.command","serverId":"a","data":{"command":"status"}}`)
	msg := expect(t, conn, "server.rcon_result")
	if msg.Data["error"] != "server is not running" || msg.Data["command"] != "status" {
		t.Errorf("result = %+v", msg.Data)
	}
	if lines, ok := msg.Data["lines"].([]any); !ok || len(lines) != 0 {
		t.Errorf("lines = %#v, want an empty array", msg.Data["lines"])
	}
	if _, ok := msg.Data["requestId"]; ok {
		t.Errorf("requestId should be omitted: %+v", msg.Data)
	}
}

func TestConsoleCommandInvalid(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	f := newFixture(t, Options{Commands: commandFunc(func(context.Context, string, string) ([]RconLine, error) {
		calls.Add(1)
		return nil, nil
	})})
	conn := dial(t, f.url)
	long := strings.Repeat("x", maxServerIDLen+1)
	for _, raw := range []string{
		`{"type":"console.command","data":{"command":"status"}}`,
		`{"type":"console.command","serverId":"` + long + `","data":{"command":"status"}}`,
		`{"type":"console.command","serverId":"a"}`,
		`{"type":"console.command","serverId":"a","data":null}`,
		`{"type":"console.command","serverId":"a","data":"status"}`,
		`{"type":"console.command","serverId":"a","data":{"command":5}}`,
		`{"type":"console.command","serverId":"a","data":{"command":""}}`,
		`{"type":"console.command","serverId":"a","data":{"command":"  "}}`,
		`{"type":"console.command","serverId":"a","data":{"command":"help","requestId":"` + long + `"}}`,
	} {
		send(t, conn, raw)
		if got := expect(t, conn, "error").Data["code"]; got != CodeInvalidMessage {
			t.Errorf("%s: code = %v", raw, got)
		}
	}
	roundTrip(t, conn)
	if n := calls.Load(); n != 0 {
		t.Errorf("handler called %d times", n)
	}
}

func TestConsoleCommandConcurrencyLimit(t *testing.T) {
	t.Parallel()
	started := make(chan struct{}, 2*maxInFlightCommands)
	release := make(chan struct{})
	f := newFixture(t, Options{Commands: commandFunc(func(ctx context.Context, _, _ string) ([]RconLine, error) {
		started <- struct{}{}
		select {
		case <-release:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})})
	conn, other := dial(t, f.url), dial(t, f.url)
	const command = `{"type":"console.command","serverId":"a","data":{"command":"status"}}`
	wait := func() {
		t.Helper()
		select {
		case <-started:
		case <-time.After(testTimeout):
			t.Fatal("command did not start")
		}
	}
	for range maxInFlightCommands {
		send(t, conn, command)
		wait()
	}
	// Even a rejected command is answered with a result, carrying its ID.
	for requestID, raw := range map[string]string{
		"over": `{"type":"console.command","serverId":"a","data":{"command":"status","requestId":"over"}}`,
		"":     command,
	} {
		send(t, conn, raw)
		msg := expect(t, conn, "server.rcon_result")
		if got, _ := msg.Data["requestId"].(string); got != requestID || msg.ServerID != "a" ||
			msg.Data["command"] != "status" || msg.Data["error"] != "too many commands in progress" {
			t.Errorf("rejection = %+v", msg)
		}
		if lines, ok := msg.Data["lines"].([]any); !ok || len(lines) != 0 {
			t.Errorf("lines = %#v, want an empty array", msg.Data["lines"])
		}
	}
	// The read loop is not stalled, and other clients have their own limit.
	roundTrip(t, conn)
	send(t, other, command)
	wait()

	close(release)
	for range maxInFlightCommands {
		expect(t, conn, "server.rcon_result")
	}
	expect(t, other, "server.rcon_result")
	send(t, conn, command)
	expect(t, conn, "server.rcon_result")
}

func TestConsoleCommandTimeout(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Options{
		CommandTimeout: 20 * time.Millisecond,
		Commands: commandFunc(func(ctx context.Context, _, _ string) ([]RconLine, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}),
	})
	conn := dial(t, f.url)
	send(t, conn, `{"type":"console.command","serverId":"a","data":{"command":"status"}}`)
	if got := expect(t, conn, "server.rcon_result").Data["error"]; got != context.DeadlineExceeded.Error() {
		t.Errorf("error = %v", got)
	}
}

// A disconnect and a hub shutdown both cancel running commands.
func TestConsoleCommandCancelled(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*testing.T, fixture, *websocket.Conn){
		"disconnect": func(_ *testing.T, _ fixture, conn *websocket.Conn) { _ = conn.CloseNow() },
		"shutdown": func(t *testing.T, f fixture, conn *websocket.Conn) {
			readCtx := testContext(t)
			go func() { _, _, _ = conn.Read(readCtx) }() // answers the close handshake
			if err := f.hub.Shutdown(testContext(t)); err != nil {
				t.Errorf("Shutdown: %v", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			started, cancelled := make(chan struct{}), make(chan error, 1)
			f := newFixture(t, Options{CommandTimeout: time.Hour, Commands: commandFunc(func(ctx context.Context, _, _ string) ([]RconLine, error) {
				close(started)
				<-ctx.Done()
				cancelled <- ctx.Err()
				return nil, ctx.Err()
			})})
			conn := dial(t, f.url)
			send(t, conn, `{"type":"console.command","serverId":"a","data":{"command":"status"}}`)
			<-started
			end(t, f, conn)
			select {
			case err := <-cancelled:
				if !errors.Is(err, context.Canceled) {
					t.Errorf("ctx.Err() = %v", err)
				}
			case <-time.After(testTimeout):
				t.Fatal("command was not cancelled")
			}
			waitFor(t, "unregistration", func() bool { return f.hub.ClientCount() == 0 })
		})
	}
}

func TestConsoleCommandPanic(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Options{Commands: commandFunc(func(context.Context, string, string) ([]RconLine, error) {
		panic("secret detail")
	})})
	conn := dial(t, f.url)
	send(t, conn, `{"type":"console.command","serverId":"a","data":{"command":"status"}}`)
	if got := expect(t, conn, "server.rcon_result").Data["error"]; got != "internal error" {
		t.Errorf("error = %v", got)
	}
	roundTrip(t, conn)
}

// Creation and deletion concern every client, whatever it subscribed to.
func TestServerCreatedAndDeletedReachAllClients(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Options{})
	subscribed, plain := dial(t, f.url), dial(t, f.url)
	send(t, subscribed, `{"type":"subscribe","serverId":"other","topics":["logs"]}`)
	roundTrip(t, subscribed)

	f.bus.Publish(events.Event{Type: events.TypeServerCreated, ServerID: "a", Data: map[string]any{"id": "a"}})
	f.bus.Publish(events.Event{Type: events.TypeServerDeleted, ServerID: "a", Data: map[string]any{"id": "a"}})
	for _, conn := range []*websocket.Conn{subscribed, plain} {
		for _, typ := range []events.EventType{events.TypeServerCreated, events.TypeServerDeleted} {
			if msg := expect(t, conn, string(typ)); msg.ServerID != "a" || msg.Data["id"] != "a" {
				t.Errorf("event = %+v", msg)
			}
		}
	}
}

// sessionFromQuery is a SessionExtractor for tests: the session ID comes from
// the "session" parameter, and its lifetime from "ttl".
func sessionFromQuery(r *http.Request) (string, time.Time) {
	var expiresAt time.Time
	if ttl, err := time.ParseDuration(r.URL.Query().Get("ttl")); err == nil {
		expiresAt = time.Now().Add(ttl)
	}
	return r.URL.Query().Get("session"), expiresAt
}

const statusCommand = `{"type":"console.command","serverId":"a","data":{"command":"status"}}`

func expectClosed(t *testing.T, conn *websocket.Conn, reason string) {
	t.Helper()
	_, data, err := conn.Read(testContext(t))
	var closed websocket.CloseError
	if !errors.As(err, &closed) || closed.Code != StatusSessionEnded || closed.Reason != reason {
		t.Errorf("read = %q, %v; want close %d %q", data, err, StatusSessionEnded, reason)
	}
}

// blockingCommands returns a handler whose single command runs until cancelled.
func blockingCommands() (handler commandFunc, started chan struct{}, cancelled chan error) {
	started, cancelled = make(chan struct{}, 1), make(chan error, 1)
	return func(ctx context.Context, _, _ string) ([]RconLine, error) {
		started <- struct{}{}
		<-ctx.Done()
		cancelled <- ctx.Err()
		return nil, ctx.Err()
	}, started, cancelled
}

func expectCancelled(t *testing.T, cancelled <-chan error) {
	t.Helper()
	select {
	case err := <-cancelled:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("ctx.Err() = %v", err)
		}
	case <-time.After(testTimeout):
		t.Fatal("command was not cancelled")
	}
}

func TestDisconnectSession(t *testing.T) {
	t.Parallel()
	handler, started, cancelled := blockingCommands()
	f := newFixture(t, Options{SessionExtractor: sessionFromQuery, Commands: handler, CommandTimeout: time.Hour})
	first, second := dial(t, f.url+"?session=gone&ttl=1000000h"), dial(t, f.url+"?session=gone")
	other, anonymous := dial(t, f.url+"?session=kept&ttl=1h"), dial(t, f.url)
	send(t, first, statusCommand)
	<-started

	f.hub.DisconnectSession("")
	f.hub.DisconnectSession("unknown")
	roundTrip(t, second)
	roundTrip(t, anonymous)

	f.hub.DisconnectSession("gone")
	// The running command is aborted before the client takes part in the close
	// handshake, and its result is not delivered.
	expectCancelled(t, cancelled)
	expectClosed(t, first, reasonSessionRevoked)
	expectClosed(t, second, reasonSessionRevoked)
	roundTrip(t, other)
	roundTrip(t, anonymous)
	waitFor(t, "unregistration", func() bool { return f.hub.ClientCount() == 2 })

	// An upgrade authenticated just before the revocation is refused.
	expectClosed(t, dialRaw(t, f.url+"?session=gone"), reasonSessionRevoked)
}

func TestIdleConnectionClosesAtSessionExpiry(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Options{SessionExtractor: sessionFromQuery})
	lasting := dial(t, f.url+"?session=b&ttl=1h")
	start := time.Now()
	expiring := dial(t, f.url+"?session=a&ttl=500ms")
	expectClosed(t, expiring, reasonSessionExpired)
	if elapsed := time.Since(start); elapsed < 500*time.Millisecond {
		t.Errorf("closed after %v, before the expiry", elapsed)
	}
	roundTrip(t, lasting)
	waitFor(t, "unregistration", func() bool { return f.hub.ClientCount() == 1 })
}

func TestSessionExpiryCancelsCommands(t *testing.T) {
	t.Parallel()
	handler, _, cancelled := blockingCommands()
	f := newFixture(t, Options{SessionExtractor: sessionFromQuery, Commands: handler, CommandTimeout: time.Hour})
	conn := dial(t, f.url+"?session=a&ttl=500ms")
	send(t, conn, statusCommand)
	expectCancelled(t, cancelled)
	expectClosed(t, conn, reasonSessionExpired)
}

func TestExpiredSessionIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Options{SessionExtractor: sessionFromQuery})
	expectClosed(t, dialRaw(t, f.url+"?session=a&ttl=-1s"), reasonSessionExpired)
}

// The expiry is checked before every message, whether or not the timer, which
// may lag behind the wall clock, has fired.
func TestExpiredClientCannotRunCommands(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	hub := &Hub{opts: Options{Commands: commandFunc(func(context.Context, string, string) ([]RconLine, error) {
		calls.Add(1)
		return nil, nil
	})}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := &client{
		send: make(chan []byte, 1), quit: make(chan struct{}),
		commandSlots: make(chan struct{}, 1), commandCtx: ctx, cancelCommands: cancel,
		expiresAt: time.Now().Add(-time.Second),
	}
	var tasks sync.WaitGroup
	hub.handle(c, &tasks, []byte(statusCommand))
	tasks.Wait()

	select {
	case <-c.quit:
	default:
		t.Fatal("expired client was not stopped")
	}
	if c.closeCode != StatusSessionEnded || c.closeReason != reasonSessionExpired {
		t.Errorf("closed with %d %q", c.closeCode, c.closeReason)
	}
	if calls.Load() != 0 || len(c.send) != 0 || ctx.Err() == nil {
		t.Errorf("calls = %d, replies = %d, ctx.Err() = %v", calls.Load(), len(c.send), ctx.Err())
	}
}

func TestNoSnapshotAfterDisconnect(t *testing.T) {
	t.Parallel()
	var hub *Hub
	ready := make(chan struct{})
	f := newFixture(t, Options{
		SessionExtractor: sessionFromQuery,
		Snapshot: snapshotFunc(func(context.Context) (any, error) {
			<-ready
			hub.DisconnectSession("a")
			return map[string]any{"servers": []any{}}, nil
		}),
	})
	hub = f.hub
	close(ready)
	conn := dialRaw(t, f.url+"?session=a")
	expect(t, conn, "system.hello")
	expectClosed(t, conn, reasonSessionRevoked)
}

func TestRevocationsAreBounded(t *testing.T) {
	t.Parallel()
	h := &Hub{revoked: make(map[string]time.Time)}
	start := time.Now()
	for i := range maxRevocations + 10 {
		h.rememberRevocationLocked(strconv.Itoa(i), start.Add(time.Duration(i)))
	}
	if _, ok := h.revoked["0"]; ok || len(h.revoked) != maxRevocations {
		t.Errorf("revocations = %d, oldest kept = %v", len(h.revoked), ok)
	}
	h.rememberRevocationLocked("later", start.Add(2*revocationTTL))
	if len(h.revoked) != 1 {
		t.Errorf("outdated revocations kept: %d", len(h.revoked))
	}
}

// Chat, companies, bans and activity concern every client without it having to
// subscribe, whatever else it subscribed to.
func TestCommunityEventsReachAllClients(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Options{})
	subscribed, plain := dial(t, f.url), dial(t, f.url)
	send(t, subscribed, `{"type":"subscribe","serverId":"other","topics":["logs"]}`)
	roundTrip(t, subscribed)

	types := []events.EventType{
		events.TypeServerCompaniesUpdated,
		events.TypeServerChat,
		events.TypeServerBansChanged,
		events.TypeServerActivity,
	}
	for _, typ := range types {
		if topic, scoped := topicFor(typ); scoped {
			t.Errorf("%s requires topic %q", typ, topic)
		}
		f.bus.Publish(events.Event{Type: typ, ServerID: "a", Data: map[string]any{"n": 1}})
	}
	for _, conn := range []*websocket.Conn{subscribed, plain} {
		for _, typ := range types {
			if msg := expect(t, conn, string(typ)); msg.ServerID != "a" || msg.Data["n"] != float64(1) {
				t.Errorf("event = %+v", msg)
			}
		}
	}
}

type chatFunc func(ctx context.Context, serverID, actor string, req ChatRequest) error

func (f chatFunc) SendChat(ctx context.Context, serverID, actor string, req ChatRequest) error {
	return f(ctx, serverID, actor, req)
}

func actorFromQuery(r *http.Request) string { return r.URL.Query().Get("user") }

const chatMessage = `{"type":"chat.send","serverId":"a","data":{"message":"hi"}}`

func TestChatSendSuccess(t *testing.T) {
	t.Parallel()
	type call struct {
		serverID, actor string
		req             ChatRequest
	}
	calls := make(chan call, 1)
	var bus *events.Bus
	ready := make(chan struct{})
	f := newFixture(t, Options{ActorExtractor: actorFromQuery, Chat: chatFunc(
		func(ctx context.Context, serverID, actor string, req ChatRequest) error {
			<-ready
			if _, ok := ctx.Deadline(); !ok {
				return errors.New("no deadline")
			}
			calls <- call{serverID, actor, req}
			// As the server manager does.
			bus.Publish(events.Event{Type: events.TypeServerChat, ServerID: serverID,
				Data: map[string]any{"senderName": actor, "message": req.Message}})
			return nil
		})})
	bus = f.bus
	close(ready)
	sender, other := dial(t, f.url+"?user=alice"), dial(t, f.url+"?user=bob")

	for _, tc := range []struct {
		conn *websocket.Conn
		raw  string
		want call
	}{
		{sender, `{"type":"chat.send","serverId":"srv_a","data":{"scope":"company","targetId":3,"message":"hi"}}`,
			call{"srv_a", "alice", ChatRequest{Scope: "company", TargetID: 3, Message: "hi"}}},
		{other, `{"type":"chat.send","serverId":"srv_b","data":{"message":"yo"}}`,
			call{"srv_b", "bob", ChatRequest{Message: "yo"}}},
	} {
		send(t, tc.conn, tc.raw)
		for _, conn := range []*websocket.Conn{sender, other} {
			msg := expect(t, conn, "server.chat")
			if msg.ServerID != tc.want.serverID || msg.Data["senderName"] != tc.want.actor || msg.Data["message"] != tc.want.req.Message {
				t.Errorf("chat = %+v", msg)
			}
		}
		if got := <-calls; got != tc.want {
			t.Errorf("handler called with %+v, want %+v", got, tc.want)
		}
	}
	// Success is not answered otherwise.
	roundTrip(t, sender)
	roundTrip(t, other)
}

func TestChatSendWithoutActorExtractor(t *testing.T) {
	t.Parallel()
	actors := make(chan string, 1)
	f := newFixture(t, Options{Chat: chatFunc(func(_ context.Context, _, actor string, _ ChatRequest) error {
		actors <- actor
		return nil
	})})
	send(t, dial(t, f.url+"?user=alice"), chatMessage)
	if actor := <-actors; actor != "" {
		t.Errorf("actor = %q", actor)
	}
}

func TestChatSendUnsupported(t *testing.T) {
	t.Parallel()
	// Console commands do not bring chat with them.
	f := newFixture(t, Options{Commands: commandFunc(func(context.Context, string, string) ([]RconLine, error) {
		return nil, nil
	})})
	conn := dial(t, f.url)
	send(t, conn, chatMessage)
	msg := expect(t, conn, "error")
	if msg.Data["code"] != CodeUnsupported || msg.ServerID != "a" {
		t.Errorf("error = %+v", msg)
	}
	roundTrip(t, conn)
}

func TestChatSendInvalid(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	f := newFixture(t, Options{Chat: chatFunc(func(context.Context, string, string, ChatRequest) error {
		calls.Add(1)
		return nil
	})})
	conn := dial(t, f.url)
	long := strings.Repeat("x", maxServerIDLen+1)
	for _, raw := range []string{
		`{"type":"chat.send","data":{"message":"hi"}}`,
		`{"type":"chat.send","serverId":"` + long + `","data":{"message":"hi"}}`,
		`{"type":"chat.send","serverId":"a"}`,
		`{"type":"chat.send","serverId":"a","data":null}`,
		`{"type":"chat.send","serverId":"a","data":"hi"}`,
		`{"type":"chat.send","serverId":"a","data":["hi"]}`,
		`{"type":"chat.send","serverId":"a","data":{"message":5}}`,
		`{"type":"chat.send","serverId":"a","data":{"targetId":-1,"message":"hi"}}`,
		`{"type":"chat.send","serverId":"a","data":{"targetId":"3","message":"hi"}}`,
		`{"type":"chat.send","serverId":"a","data":{"message":}}`,
	} {
		send(t, conn, raw)
		if got := expect(t, conn, "error").Data["code"]; got != CodeInvalidMessage {
			t.Errorf("%s: code = %v", raw, got)
		}
	}
	roundTrip(t, conn)
	if n := calls.Load(); n != 0 {
		t.Errorf("handler called %d times", n)
	}
}

func TestChatSendFailure(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		handler chatFunc
		message string
	}{
		"error": {func(context.Context, string, string, ChatRequest) error {
			return errors.New("server is not running")
		}, "server is not running"},
		"timeout": {func(ctx context.Context, _, _ string, _ ChatRequest) error {
			<-ctx.Done()
			return ctx.Err()
		}, context.DeadlineExceeded.Error()},
		"panic": {func(context.Context, string, string, ChatRequest) error {
			panic("secret detail")
		}, "internal error"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, Options{Chat: tc.handler, CommandTimeout: 20 * time.Millisecond})
			sender, other := dial(t, f.url), dial(t, f.url)
			send(t, sender, chatMessage)
			msg := expect(t, sender, "error")
			if msg.ServerID != "a" || msg.Data["code"] != CodeChatFailed || msg.Data["message"] != tc.message {
				t.Errorf("error = %+v", msg)
			}
			// Only the sender learns of it, and its connection survives.
			roundTrip(t, other)
			roundTrip(t, sender)
		})
	}
}

func TestChatSendConcurrencyLimit(t *testing.T) {
	t.Parallel()
	started := make(chan struct{}, 2*maxInFlightCommands)
	release := make(chan struct{})
	f := newFixture(t, Options{
		Chat: chatFunc(func(ctx context.Context, _, _ string, _ ChatRequest) error {
			started <- struct{}{}
			select {
			case <-release:
				return errors.New("released")
			case <-ctx.Done():
				return ctx.Err()
			}
		}),
		Commands: commandFunc(func(context.Context, string, string) ([]RconLine, error) { return nil, nil }),
	})
	conn, other := dial(t, f.url), dial(t, f.url)
	wait := func() {
		t.Helper()
		select {
		case <-started:
		case <-time.After(testTimeout):
			t.Fatal("chat message was not handled")
		}
	}
	for range maxInFlightCommands {
		send(t, conn, chatMessage)
		wait()
	}
	send(t, conn, chatMessage)
	msg := expect(t, conn, "error")
	if msg.ServerID != "a" || msg.Data["code"] != CodeLimitExceeded {
		t.Errorf("rejection = %+v", msg)
	}
	// Neither the read loop, nor console commands, nor other clients are held up.
	roundTrip(t, conn)
	send(t, conn, statusCommand)
	if result := expect(t, conn, "server.rcon_result"); result.Data["error"] != nil {
		t.Errorf("result = %+v", result)
	}
	send(t, other, chatMessage)
	wait()

	close(release)
	for range maxInFlightCommands {
		if got := expect(t, conn, "error").Data["code"]; got != CodeChatFailed {
			t.Errorf("code = %v", got)
		}
	}
	expect(t, other, "error")
	// The slots are free again.
	send(t, conn, chatMessage)
	if got := expect(t, conn, "error").Data["code"]; got != CodeChatFailed {
		t.Errorf("code = %v", got)
	}
}

// A disconnect, the end of the session and a hub shutdown all cancel chat
// messages under way.
func TestChatSendCancelled(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*testing.T, fixture, *websocket.Conn){
		"disconnect": func(_ *testing.T, _ fixture, conn *websocket.Conn) { _ = conn.CloseNow() },
		"logout": func(t *testing.T, f fixture, conn *websocket.Conn) {
			f.hub.DisconnectSession("s")
			expectClosed(t, conn, reasonSessionRevoked)
		},
		"shutdown": func(t *testing.T, f fixture, conn *websocket.Conn) {
			readCtx := testContext(t)
			go func() { _, _, _ = conn.Read(readCtx) }() // answers the close handshake
			if err := f.hub.Shutdown(testContext(t)); err != nil {
				t.Errorf("Shutdown: %v", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			started, cancelled := make(chan struct{}), make(chan error, 1)
			f := newFixture(t, Options{
				SessionExtractor: sessionFromQuery,
				CommandTimeout:   time.Hour,
				Chat: chatFunc(func(ctx context.Context, _, _ string, _ ChatRequest) error {
					close(started)
					<-ctx.Done()
					cancelled <- ctx.Err()
					return ctx.Err()
				}),
			})
			conn := dial(t, f.url+"?session=s")
			send(t, conn, chatMessage)
			<-started
			end(t, f, conn)
			expectCancelled(t, cancelled)
			waitFor(t, "unregistration", func() bool { return f.hub.ClientCount() == 0 })
		})
	}
}
