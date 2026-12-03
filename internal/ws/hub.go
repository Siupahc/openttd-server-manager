// Package ws serves the manager's single WebSocket endpoint and relays events
// from the in-process bus to connected clients.
package ws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"openttd-server-manager/internal/events"
)

// errInternal is all a client learns of a panicking handler.
var errInternal = errors.New("internal error")

// SnapshotProvider supplies the full state sent to every new connection.
type SnapshotProvider interface {
	GetSnapshot(ctx context.Context) (any, error)
}

type emptySnapshot struct{}

func (emptySnapshot) GetSnapshot(context.Context) (any, error) {
	return map[string]any{"servers": []any{}}, nil
}

// CommandHandler runs the console commands that clients send.
//
// ExecuteConsoleCommand must return once ctx is done: a connection is only
// released after its commands have finished. The text of a returned error is
// shown to the client, so it must not carry internal details or secrets.
type CommandHandler interface {
	ExecuteConsoleCommand(ctx context.Context, serverID, command string) ([]RconLine, error)
}

// Options configures a Hub. Bus is required; zero values select the defaults.
type Options struct {
	Bus      *events.Bus
	Snapshot SnapshotProvider
	Version  string
	Logger   *slog.Logger
	// Commands serves "console.command" messages. Without it they are
	// answered with an UNSUPPORTED error.
	Commands CommandHandler
	// Chat serves "chat.send" messages. Without it they are answered with an
	// UNSUPPORTED error.
	Chat ChatHandler

	// SessionExtractor identifies the login session behind an upgrade request,
	// so that its connections can be closed by DisconnectSession and when it
	// expires. An empty ID cannot be disconnected, a zero time never expires.
	// Without an extractor connections are not tied to any session.
	SessionExtractor func(r *http.Request) (sessionID string, expiresAt time.Time)

	// ActorExtractor names the user behind an upgrade request, who is the actor
	// of what its connection does, such as "chat.send". Empty or without an
	// extractor, the actor is unknown.
	ActorExtractor func(r *http.Request) string

	// OriginPatterns lists additional allowed Origin hosts. By default only
	// same-origin browser connections are accepted.
	OriginPatterns []string

	// SendBuffer is the number of messages queued per client before it is
	// considered too slow and disconnected.
	SendBuffer      int
	BusBuffer       int
	ReadLimit       int64
	WriteTimeout    time.Duration
	PingInterval    time.Duration
	PongTimeout     time.Duration
	SnapshotTimeout time.Duration
	// CommandTimeout bounds each console command and chat message.
	CommandTimeout time.Duration
}

const (
	defaultSendBuffer      = 1024
	defaultBusBuffer       = 4096
	defaultReadLimit       = 32 << 10
	defaultWriteTimeout    = 10 * time.Second
	defaultPingInterval    = 30 * time.Second
	defaultPongTimeout     = 10 * time.Second
	defaultSnapshotTimeout = 10 * time.Second
	defaultCommandTimeout  = 15 * time.Second

	maxSubscriptions = 1024
	maxServerIDLen   = 128
	maxRequestIDLen  = 128
	// maxInFlightCommands bounds the commands one client can have running, and
	// likewise, counted separately, its chat messages being sent.
	maxInFlightCommands = 4

	// revocationTTL is how long a revoked session is remembered, to refuse
	// connections that were authenticated just before it was revoked but
	// register only afterwards.
	revocationTTL = time.Minute
	// maxRevocations bounds the memory used to remember revoked sessions.
	maxRevocations = 4096

	reasonShutdown       = "server shutting down"
	reasonSessionRevoked = "session revoked"
	reasonSessionExpired = "session expired"
)

func (o *Options) setDefaults() {
	if o.Snapshot == nil {
		o.Snapshot = emptySnapshot{}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.SendBuffer <= 0 {
		o.SendBuffer = defaultSendBuffer
	}
	if o.BusBuffer <= 0 {
		o.BusBuffer = defaultBusBuffer
	}
	if o.ReadLimit <= 0 {
		o.ReadLimit = defaultReadLimit
	}
	if o.WriteTimeout <= 0 {
		o.WriteTimeout = defaultWriteTimeout
	}
	if o.PingInterval <= 0 {
		o.PingInterval = defaultPingInterval
	}
	if o.PongTimeout <= 0 {
		o.PongTimeout = defaultPongTimeout
	}
	if o.SnapshotTimeout <= 0 {
		o.SnapshotTimeout = defaultSnapshotTimeout
	}
	if o.CommandTimeout <= 0 {
		o.CommandTimeout = defaultCommandTimeout
	}
}

// Hub tracks WebSocket clients and relays bus events to them.
type Hub struct {
	opts        Options
	unsubscribe func()
	relayDone   chan struct{}

	mu      sync.RWMutex
	clients map[*client]struct{}
	// revoked maps recently revoked session IDs to the time of revocation.
	revoked  map[string]time.Time
	closed   bool
	handlers sync.WaitGroup
}

// NewHub creates a hub and starts relaying events from opts.Bus. Call Shutdown
// to release it.
func NewHub(opts Options) (*Hub, error) {
	if opts.Bus == nil {
		return nil, errors.New("new hub: nil event bus")
	}
	opts.setDefaults()
	ch, unsubscribe := opts.Bus.Subscribe(events.Filter{Buffer: opts.BusBuffer})
	h := &Hub{
		opts:        opts,
		unsubscribe: unsubscribe,
		relayDone:   make(chan struct{}),
		clients:     make(map[*client]struct{}),
		revoked:     make(map[string]time.Time),
	}
	go h.relay(ch)
	return h, nil
}

// ClientCount returns the number of connected clients.
func (h *Hub) ClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

// Shutdown stops relaying events, closes every connection and waits for their
// handlers to return. If ctx expires first, connections are dropped abruptly.
func (h *Hub) Shutdown(ctx context.Context) error {
	h.mu.Lock()
	h.closed = true
	for c := range h.clients {
		c.stop(websocket.StatusGoingAway, reasonShutdown)
	}
	h.mu.Unlock()
	h.unsubscribe()

	done := make(chan struct{})
	go func() {
		h.handlers.Wait()
		<-h.relayDone
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		h.mu.RLock()
		for c := range h.clients {
			c.abort()
		}
		h.mu.RUnlock()
		return fmt.Errorf("shut down websocket hub: %w", ctx.Err())
	}
}

// DisconnectSession closes every connection of the session sessionID with
// StatusSessionEnded and cancels their running commands. Messages they receive
// from then on are ignored, and connections of that session that are still
// being set up are refused. It does not wait for the close handshakes. An empty
// ID matches nothing.
func (h *Hub) DisconnectSession(sessionID string) {
	if sessionID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.rememberRevocationLocked(sessionID, time.Now())
	for c := range h.clients {
		if c.sessionID == sessionID {
			c.endSession(reasonSessionRevoked)
		}
	}
}

// rememberRevocationLocked records a revocation, discarding outdated ones and,
// if there are still too many, the oldest.
func (h *Hub) rememberRevocationLocked(sessionID string, now time.Time) {
	var oldest string
	for id, at := range h.revoked {
		if now.Sub(at) >= revocationTTL {
			delete(h.revoked, id)
		} else if oldest == "" || at.Before(h.revoked[oldest]) {
			oldest = id
		}
	}
	if len(h.revoked) >= maxRevocations {
		delete(h.revoked, oldest)
	}
	h.revoked[sessionID] = now
}

func (h *Hub) relay(ch <-chan events.Event) {
	defer close(h.relayDone)
	for evt := range ch {
		h.broadcast(evt)
	}
}

func (h *Hub) broadcast(evt events.Event) {
	payload, err := encode(evt.Type, evt.ServerID, evt.Timestamp, evt.Data)
	if err != nil {
		h.opts.Logger.Error("dropping event", "type", evt.Type, "serverId", evt.ServerID, "error", err)
		return
	}
	topic, scoped := topicFor(evt.Type)

	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients {
		if !scoped || c.wants(evt.ServerID, topic) {
			c.enqueue(payload)
		}
	}
}

// register adds c to the hub. If the connection must be refused instead, it
// returns false and how to close it.
func (h *Hub) register(c *client) (code websocket.StatusCode, reason string, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return websocket.StatusGoingAway, reasonShutdown, false
	}
	if at, found := h.revoked[c.sessionID]; found && time.Since(at) < revocationTTL {
		return StatusSessionEnded, reasonSessionRevoked, false
	}
	if c.expired(time.Now()) {
		return StatusSessionEnded, reasonSessionExpired, false
	}
	h.clients[c] = struct{}{}
	h.handlers.Add(1)
	return 0, "", true
}

func (h *Hub) unregister(c *client) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
	h.handlers.Done()
}

// ServeHTTP upgrades the request and serves the connection until it ends.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: h.opts.OriginPatterns})
	if err != nil {
		// Accept has already written the HTTP error response.
		h.opts.Logger.Debug("websocket upgrade rejected", "error", err)
		return
	}
	conn.SetReadLimit(h.opts.ReadLimit)

	// Commands and chat messages run under their own context, so that ending the
	// session aborts them without waiting for the close handshake.
	commandCtx, cancelCommands := context.WithCancel(r.Context())
	defer cancelCommands()

	c := &client{
		conn: conn,
		send: make(chan []byte, h.opts.SendBuffer),
		quit: make(chan struct{}),
		subs: make(map[subscription]struct{}),

		commandSlots:   make(chan struct{}, maxInFlightCommands),
		chatSlots:      make(chan struct{}, maxInFlightCommands),
		commandCtx:     commandCtx,
		cancelCommands: cancelCommands,
	}
	if h.opts.SessionExtractor != nil {
		c.sessionID, c.expiresAt = h.opts.SessionExtractor(r)
	}
	if h.opts.ActorExtractor != nil {
		c.actor = h.opts.ActorExtractor(r)
	}
	// Registering before the snapshot is built means no event published in
	// the meantime gets lost; it is queued and sent after the snapshot.
	if code, reason, ok := h.register(c); !ok {
		h.closeConn(conn, code, reason)
		return
	}
	defer h.unregister(c)
	if !c.expiresAt.IsZero() {
		timer := time.AfterFunc(time.Until(c.expiresAt), func() { c.endSession(reasonSessionExpired) })
		defer timer.Stop()
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	if err := h.greet(ctx, c); err != nil {
		h.opts.Logger.Warn("websocket handshake failed", "error", err)
		h.closeConn(conn, websocket.StatusInternalError, "handshake failed")
		return
	}

	var wg sync.WaitGroup
	wg.Go(func() { h.writeLoop(ctx, c) })
	wg.Go(func() { h.keepAlive(ctx, c) })

	// Running commands and chat messages join wg too; cancelling their context
	// below aborts them.
	err = h.readLoop(ctx, c, &wg)
	h.opts.Logger.Debug("websocket connection ended", "error", err)

	c.stop(websocket.StatusNormalClosure, "")
	cancel()
	cancelCommands()
	wg.Wait()
	c.abort()
}

// greet sends system.hello followed by the snapshot.
func (h *Hub) greet(ctx context.Context, c *client) error {
	now := time.Now().UTC()
	hello, err := encode(events.TypeSystemHello, "", now, HelloData{
		Version:    h.opts.Version,
		ServerTime: now.Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	if err := h.write(ctx, c, hello); err != nil {
		return fmt.Errorf("send hello: %w", err)
	}

	snapshot, err := h.snapshot(ctx)
	if !c.active() {
		// Stopped in the meantime, for instance by a logout: send nothing more
		// and leave closing to the write loop.
		return nil
	}
	if err != nil {
		// The client only gets a generic message; details stay in our logs.
		if msg, encErr := errorMessage("", CodeSnapshotFailed, "failed to build snapshot"); encErr == nil {
			err = errors.Join(err, h.write(ctx, c, msg))
		}
		return err
	}
	if err := h.write(ctx, c, snapshot); err != nil {
		return fmt.Errorf("send snapshot: %w", err)
	}
	return nil
}

func (h *Hub) snapshot(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, h.opts.SnapshotTimeout)
	defer cancel()
	data, err := h.opts.Snapshot.GetSnapshot(ctx)
	if err != nil {
		return nil, fmt.Errorf("get snapshot: %w", err)
	}
	return encode(events.TypeSnapshot, "", time.Now(), data)
}

func (h *Hub) write(ctx context.Context, c *client, payload []byte) error {
	ctx, cancel := context.WithTimeout(ctx, h.opts.WriteTimeout)
	defer cancel()
	if err := c.conn.Write(ctx, websocket.MessageText, payload); err != nil {
		return fmt.Errorf("write message: %w", err)
	}
	return nil
}

// writeLoop is the only writer once the greeting has been sent. It also
// performs the close handshake when the client is stopped.
func (h *Hub) writeLoop(ctx context.Context, c *client) {
	for {
		// Stopping takes priority over draining the queue.
		select {
		case <-c.quit:
			h.closeConn(c.conn, c.closeCode, c.closeReason)
			return
		default:
		}
		select {
		case <-c.quit:
		case <-ctx.Done():
			// ctx is cancelled only after quit is closed, or when the HTTP
			// server abandons the request.
			select {
			case <-c.quit:
			default:
				c.abort()
				return
			}
		case payload := <-c.send:
			if err := h.write(ctx, c, payload); err != nil {
				h.opts.Logger.Debug("websocket write failed", "error", err)
				c.abort() // unblocks the read loop
				return
			}
		}
	}
}

// keepAlive pings the peer so that dead connections are detected. Pongs are
// processed by the concurrently running read loop.
func (h *Hub) keepAlive(ctx context.Context, c *client) {
	ticker := time.NewTicker(h.opts.PingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.quit:
			return
		case <-ticker.C:
			// The expiry timer runs on the monotonic clock, which may lag the
			// wall clock, for instance after the host was suspended.
			if !c.active() {
				return
			}
			pingCtx, cancel := context.WithTimeout(ctx, h.opts.PongTimeout)
			err := c.conn.Ping(pingCtx)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					h.opts.Logger.Debug("websocket ping failed", "error", err)
					c.abort()
				}
				return
			}
		}
	}
}

func (h *Hub) readLoop(ctx context.Context, c *client, tasks *sync.WaitGroup) error {
	for {
		typ, data, err := c.conn.Read(ctx)
		if err != nil {
			return fmt.Errorf("read message: %w", err)
		}
		if typ != websocket.MessageText {
			h.replyError(c, "", CodeInvalidMessage, "messages must be UTF-8 JSON text")
			continue
		}
		h.handle(c, tasks, data)
	}
}

// handle processes one client message. Work that may take long runs in a
// goroutine of tasks, so that reading never stalls.
func (h *Hub) handle(c *client, tasks *sync.WaitGroup, data []byte) {
	// Messages may still arrive while the connection is being closed.
	if !c.active() {
		return
	}
	var msg ClientMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		h.replyError(c, "", CodeInvalidMessage, "message is not a valid JSON object")
		return
	}
	switch msg.Type {
	case ClientPing:
		now := time.Now().UTC()
		h.reply(c, events.TypePong, msg.ServerID, PongData{Timestamp: now.Format(time.RFC3339)})
	case ClientSubscribe, ClientUnsubscribe:
		h.updateSubscriptions(c, msg)
	case ClientConsoleCommand:
		h.consoleCommand(c, tasks, msg)
	case ClientChatSend:
		h.chatSend(c, tasks, msg)
	case "":
		h.replyError(c, msg.ServerID, CodeInvalidMessage, `missing "type"`)
	default:
		h.replyError(c, msg.ServerID, CodeUnsupported, fmt.Sprintf("unknown message type %q", truncate(msg.Type)))
	}
}

// consoleCommand validates a "console.command" message and runs it in the
// background. The result goes to the sender only. Every well formed command is
// answered with a "server.rcon_result", even if it is not run.
func (h *Hub) consoleCommand(c *client, tasks *sync.WaitGroup, msg ClientMessage) {
	if h.opts.Commands == nil {
		h.replyError(c, msg.ServerID, CodeUnsupported, fmt.Sprintf("%q is not supported", msg.Type))
		return
	}
	if msg.ServerID == "" || len(msg.ServerID) > maxServerIDLen {
		h.replyError(c, "", CodeInvalidMessage, fmt.Sprintf(`%s requires a valid "serverId"`, msg.Type))
		return
	}
	var request CommandData
	if err := json.Unmarshal(msg.Data, &request); err != nil {
		h.replyError(c, msg.ServerID, CodeInvalidMessage,
			fmt.Sprintf(`%s requires "data" of the form {"command": string, "requestId": string}`, msg.Type))
		return
	}
	if strings.TrimSpace(request.Command) == "" {
		h.replyError(c, msg.ServerID, CodeInvalidMessage, fmt.Sprintf(`%s requires a non-empty "command"`, msg.Type))
		return
	}
	if len(request.RequestID) > maxRequestIDLen {
		h.replyError(c, msg.ServerID, CodeInvalidMessage, `"requestId" is too long`)
		return
	}
	select {
	case c.commandSlots <- struct{}{}:
	default:
		// Not an "error" message, which would lack the request ID that the
		// client waits for.
		result := newResult(request)
		result.Error = "too many commands in progress"
		h.reply(c, events.TypeServerRconResult, msg.ServerID, result)
		return
	}
	tasks.Go(func() {
		result := h.execute(c.commandCtx, msg.ServerID, request)
		// Free the slot first: the client may send its next command as soon
		// as it sees the result.
		<-c.commandSlots
		h.reply(c, events.TypeServerRconResult, msg.ServerID, result)
	})
}

// execute runs one console command. It runs outside of the HTTP server's
// goroutine, so it has to contain panics itself.
func (h *Hub) execute(ctx context.Context, serverID string, request CommandData) (result RconResultData) {
	result = newResult(request)
	defer func() {
		if v := recover(); v != nil {
			h.opts.Logger.Error("panic while running console command",
				"serverId", serverID, "panic", v, "stack", string(debug.Stack()))
			result.Error = errInternal.Error()
		}
	}()

	ctx, cancel := context.WithTimeout(ctx, h.opts.CommandTimeout)
	defer cancel()
	lines, err := h.opts.Commands.ExecuteConsoleCommand(ctx, serverID, request.Command)
	if len(lines) > 0 {
		result.Lines = lines
	}
	if err != nil {
		result.Error = err.Error()
	}
	return result
}

// newResult returns the result of request without any output.
func newResult(request CommandData) RconResultData {
	return RconResultData{RequestID: request.RequestID, Command: request.Command, Lines: []RconLine{}}
}

// updateSubscriptions applies every valid topic of msg and reports the unknown
// ones.
func (h *Hub) updateSubscriptions(c *client, msg ClientMessage) {
	if msg.ServerID == "" || len(msg.ServerID) > maxServerIDLen {
		h.replyError(c, "", CodeInvalidMessage, fmt.Sprintf(`%s requires a "serverId" (or %q)`, msg.Type, Wildcard))
		return
	}
	if len(msg.Topics) == 0 {
		h.replyError(c, msg.ServerID, CodeInvalidMessage, fmt.Sprintf(`%s requires a non-empty "topics" array`, msg.Type))
		return
	}
	var known, unknown []string
	for _, topic := range msg.Topics {
		if validTopic(topic) {
			known = append(known, topic)
		} else {
			unknown = append(unknown, truncate(topic))
		}
	}
	if msg.Type == ClientUnsubscribe {
		c.unsubscribe(msg.ServerID, known)
	} else if !c.subscribe(msg.ServerID, known) {
		h.replyError(c, msg.ServerID, CodeLimitExceeded, "too many subscriptions")
		return
	}
	if len(unknown) > 0 {
		h.replyError(c, msg.ServerID, CodeUnknownTopic, "unknown topics: "+truncate(strings.Join(unknown, ", ")))
	}
}

func (h *Hub) reply(c *client, t events.EventType, serverID string, data any) {
	payload, err := encode(t, serverID, time.Now(), data)
	if err != nil {
		h.opts.Logger.Error("dropping reply", "type", t, "error", err)
		return
	}
	c.enqueue(payload)
}

func (h *Hub) replyError(c *client, serverID, code, message string) {
	h.reply(c, events.TypeError, serverID, ErrorData{Code: code, Message: message})
}

func errorMessage(serverID, code, message string) ([]byte, error) {
	return encode(events.TypeError, serverID, time.Now(), ErrorData{Code: code, Message: message})
}

func (h *Hub) closeConn(conn *websocket.Conn, code websocket.StatusCode, reason string) {
	if err := conn.Close(code, reason); err != nil {
		h.opts.Logger.Debug("websocket close", "error", err)
	}
}

// truncate bounds client-controlled strings that are echoed back.
func truncate(s string) string {
	const limit = 64
	if len(s) <= limit {
		return s
	}
	return strings.ToValidUTF8(s[:limit], "") + "..."
}

type subscription struct {
	serverID string
	topic    string
}

type client struct {
	conn *websocket.Conn
	send chan []byte

	// quit is closed once by stop, after closeCode and closeReason are set.
	quit        chan struct{}
	stopOnce    sync.Once
	closeCode   websocket.StatusCode
	closeReason string

	mu   sync.RWMutex
	subs map[subscription]struct{}

	// sessionID and expiresAt describe the login session of the connection.
	// Both are optional and never change.
	sessionID string
	expiresAt time.Time
	// actor names the user of the connection. It is optional and never changes.
	actor string

	// commandSlots holds one token per console command in progress, chatSlots
	// one per chat message being sent.
	commandSlots chan struct{}
	chatSlots    chan struct{}
	// commandCtx is the context of both.
	commandCtx     context.Context
	cancelCommands context.CancelFunc
}

// expired reports whether the session of the client has run out at now.
func (c *client) expired(now time.Time) bool {
	return !c.expiresAt.IsZero() && !now.Before(c.expiresAt)
}

// active reports whether the client may still be served. It ends the
// connection of an expired session.
func (c *client) active() bool {
	if c.expired(time.Now()) {
		c.endSession(reasonSessionExpired)
		return false
	}
	select {
	case <-c.quit:
		return false
	default:
		return true
	}
}

// endSession stops a client that is no longer authorised and aborts its
// commands and chat messages. It never blocks.
func (c *client) endSession(reason string) {
	// Stop first: the results of the aborted commands must not be sent.
	c.stop(StatusSessionEnded, reason)
	c.cancelCommands()
}

// stop asks the write loop to close the connection gracefully. It never blocks.
func (c *client) stop(code websocket.StatusCode, reason string) {
	c.stopOnce.Do(func() {
		c.closeCode, c.closeReason = code, reason
		close(c.quit)
	})
}

// abort drops the connection without a close handshake.
func (c *client) abort() {
	// The only possible error is that the connection is already closed.
	_ = c.conn.CloseNow()
}

// enqueue queues a message without blocking. A client that cannot keep up is
// disconnected, so that it reconnects and starts again from a fresh snapshot
// instead of silently missing state changes.
func (c *client) enqueue(payload []byte) {
	select {
	case c.send <- payload:
	default:
		c.stop(websocket.StatusTryAgainLater, "client too slow")
	}
}

// subscribe adds the topics for serverID. It changes nothing and returns false
// if the per-client limit would be exceeded.
func (c *client) subscribe(serverID string, topics []string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	added := make(map[subscription]struct{}, len(topics))
	for _, topic := range topics {
		key := subscription{serverID, topic}
		if _, ok := c.subs[key]; !ok {
			added[key] = struct{}{}
		}
	}
	if len(c.subs)+len(added) > maxSubscriptions {
		return false
	}
	for key := range added {
		c.subs[key] = struct{}{}
	}
	return true
}

// unsubscribe removes the topics for serverID. The wildcard topic removes every
// topic of that server ID, and serverID "*" together with topic "*" removes all
// subscriptions.
func (c *client) unsubscribe(serverID string, topics []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, topic := range topics {
		if topic != Wildcard {
			delete(c.subs, subscription{serverID, topic})
			continue
		}
		for key := range c.subs {
			if serverID == Wildcard || key.serverID == serverID {
				delete(c.subs, key)
			}
		}
	}
}

func (c *client) wants(serverID, topic string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, key := range [...]subscription{
		{serverID, topic},
		{serverID, Wildcard},
		{Wildcard, topic},
		{Wildcard, Wildcard},
	} {
		if _, ok := c.subs[key]; ok {
			return true
		}
	}
	return false
}
