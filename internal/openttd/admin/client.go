package admin

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Defaults applied to zero fields of Config.
const (
	DefaultBotName      = "openttd-server-manager"
	DefaultBotVersion   = "0.1.0"
	DefaultDialTimeout  = 5 * time.Second
	DefaultAuthTimeout  = 10 * time.Second
	DefaultWriteTimeout = 5 * time.Second
	DefaultEventBuffer  = 256
)

const (
	// closeLinger is how long Close waits for the server to hang up after
	// ADMIN_QUIT before closing the socket itself.
	closeLinger = time.Second
	// dropLogEvery limits the log volume caused by a slow event consumer.
	dropLogEvery = 1000
)

// Config configures Connect.
type Config struct {
	// Addr is the host:port of the admin port.
	Addr string
	// Password is the admin_password of the server (secrets.cfg), at most
	// MaxPasswordLength bytes.
	Password string
	// BotName identifies us in the server log. The server keeps 24 bytes.
	BotName string
	// BotVersion is our version string. The server keeps 32 bytes.
	BotVersion string
	// DialTimeout bounds the TCP connect.
	DialTimeout time.Duration
	// AuthTimeout bounds the handshake up to SERVER_WELCOME.
	AuthTimeout time.Duration
	// WriteTimeout bounds the write of a single packet.
	WriteTimeout time.Duration
	// EventBuffer is the number of events buffered for a consumer.
	EventBuffer int
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

func (c Config) withDefaults() Config {
	if c.BotName == "" {
		c.BotName = DefaultBotName
	}
	if c.BotVersion == "" {
		c.BotVersion = DefaultBotVersion
	}
	if c.DialTimeout <= 0 {
		c.DialTimeout = DefaultDialTimeout
	}
	if c.AuthTimeout <= 0 {
		c.AuthTimeout = DefaultAuthTimeout
	}
	if c.WriteTimeout <= 0 {
		c.WriteTimeout = DefaultWriteTimeout
	}
	if c.EventBuffer <= 0 {
		c.EventBuffer = DefaultEventBuffer
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	return c
}

// RconLine is one line of output of a remote console command.
type RconLine struct {
	// Colour is the OpenTTD TextColour of the line.
	Colour uint16
	Output string
}

// rconCall collects the answer to one ADMIN_RCON packet. lines belongs to the
// read loop until done is closed.
type rconCall struct {
	lines []RconLine
	done  chan struct{}
}

// Client is an authenticated admin session. All methods are safe for
// concurrent use. A Client does not reconnect; once Done is closed, create a
// new one with Connect.
type Client struct {
	conn         net.Conn
	reader       *bufio.Reader // owned by the handshake, then by the read loop
	logger       *slog.Logger
	writeTimeout time.Duration
	eventBuffer  int

	writeMu  sync.Mutex
	sendKey  *sessionCipher // guarded by writeMu once the read loop runs
	writeErr error          // guarded by writeMu
	recvKey  *sessionCipher // owned like reader

	protocolVersion uint8
	frequencies     map[UpdateType]UpdateFrequency // immutable after Connect
	commandNames    map[uint16]string              // owned by the read loop

	rconTurn chan struct{} // one token: held while an Rcon call is waiting

	mu      sync.Mutex
	welcome WelcomeInfo
	// rconQueue holds the commands on the wire that have not seen their
	// RCON_END yet, in send order. It can hold more than one entry when a
	// caller gave up waiting.
	rconQueue []*rconCall
	pings     map[uint32][]chan struct{}

	events  chan Event
	dropped atomic.Uint64

	closing   atomic.Bool
	closeOnce sync.Once
	done      chan struct{}
	err       error // written before done is closed
}

// Connect dials the admin port, authenticates and waits for SERVER_WELCOME.
// ctx only governs the connection setup; use Close to end the session.
func Connect(ctx context.Context, cfg Config) (*Client, error) {
	cfg = cfg.withDefaults()
	if cfg.Password == "" {
		return nil, fmt.Errorf("%w: empty admin password", ErrInvalidArgument)
	}
	if len(cfg.Password) > MaxPasswordLength {
		return nil, fmt.Errorf("%w: admin password exceeds %d bytes", ErrInvalidArgument, MaxPasswordLength)
	}

	dialer := net.Dialer{Timeout: cfg.DialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", cfg.Addr)
	if err != nil {
		return nil, fmt.Errorf("openttd admin: dial %s: %w", cfg.Addr, err)
	}

	c := &Client{
		conn:         conn,
		reader:       bufio.NewReader(conn),
		logger:       cfg.Logger.With("component", "openttd-admin", "addr", cfg.Addr),
		writeTimeout: cfg.WriteTimeout,
		eventBuffer:  cfg.EventBuffer,
		frequencies:  make(map[UpdateType]UpdateFrequency),
		commandNames: make(map[uint16]string),
		rconTurn:     make(chan struct{}, 1),
		pings:        make(map[uint32][]chan struct{}),
		// One extra slot is reserved for the DisconnectEvent.
		events: make(chan Event, cfg.EventBuffer+1),
		done:   make(chan struct{}),
	}
	c.rconTurn <- struct{}{}

	if err := c.handshake(ctx, cfg); err != nil {
		if closeErr := conn.Close(); closeErr != nil {
			c.logger.Debug("close after failed handshake", "error", closeErr)
		}
		return nil, fmt.Errorf("openttd admin: connect %s: %w", cfg.Addr, err)
	}

	c.emit(WelcomeEvent{c.welcome})
	go c.readLoop()
	return c, nil
}

// handshake runs the exchange under both AuthTimeout and ctx.
func (c *Client) handshake(ctx context.Context, cfg Config) error {
	ctx, cancel := context.WithTimeout(ctx, cfg.AuthTimeout)
	defer cancel()

	// Cancellation interrupts blocking socket calls by expiring the deadline.
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(interrupted)
		if err := c.conn.SetDeadline(time.Unix(1, 0)); err != nil {
			c.logger.Debug("interrupt handshake", "error", err)
		}
	})

	err := c.exchange(cfg)

	if !stop() {
		<-interrupted
		if err == nil {
			err = ctx.Err()
		} else {
			err = fmt.Errorf("%w: %w", ctx.Err(), err)
		}
	}
	return err
}

// exchange performs the packets of the handshake.
func (c *Client) exchange(cfg Config) error {
	join := newPacket(packetAdminJoinSecure)
	join.string(cfg.BotName)
	join.string(cfg.BotVersion)
	join.uint16(1 << authMethodPAKE)
	if err := c.write(join); err != nil {
		return fmt.Errorf("send join: %w", err)
	}

	r, err := c.expect(packetServerAuthRequest)
	if err != nil {
		return fmt.Errorf("await authentication request: %w", err)
	}
	if method := authMethod(r.uint8()); r.err == nil && method != authMethodPAKE {
		return fmt.Errorf("%w: server requested unsupported authentication method %d", ErrProtocol, method)
	}
	if r.err == nil && r.remaining() != keyLen+nonceLen {
		return fmt.Errorf("%w: authentication request of unexpected size", ErrProtocol)
	}
	var challenge authChallenge
	r.bytes(challenge.serverKey[:])
	r.bytes(challenge.nonce[:])
	if r.err != nil {
		return r.err
	}

	response, keys, err := answerChallenge(challenge, cfg.Password)
	if err != nil {
		return err
	}
	auth := newPacket(packetAdminAuthResponse)
	auth.bytes(response)
	if err := c.write(auth); err != nil {
		return fmt.Errorf("send authentication response: %w", err)
	}

	r, err = c.expect(packetServerEnableEncryption)
	if err != nil {
		// OpenTTD 15.3 queues SERVER_ERROR(wrong password) but destroys the
		// socket handler before flushing it, so a bad password shows up as
		// the connection being closed.
		if isDisconnect(err) {
			return fmt.Errorf("%w: server closed the connection after our response, most likely a wrong password: %w", ErrAuthFailed, err)
		}
		return fmt.Errorf("await encryption: %w", err)
	}
	var nonce [nonceLen]byte
	r.bytes(nonce[:])
	if r.err != nil {
		return r.err
	}

	sendKey, err := newSessionCipher(keys.clientToServer, nonce)
	if err != nil {
		return err
	}
	recvKey, err := newSessionCipher(keys.serverToClient, nonce)
	if err != nil {
		return err
	}
	c.sendKey, c.recvKey = sendKey, recvKey

	r, err = c.expect(packetServerProtocol)
	if err != nil {
		return fmt.Errorf("await protocol: %w", err)
	}
	if err := c.parseProtocol(r); err != nil {
		return err
	}

	r, err = c.expect(packetServerWelcome)
	if err != nil {
		return fmt.Errorf("await welcome: %w", err)
	}
	welcome, err := parseWelcome(r)
	if err != nil {
		return err
	}
	c.welcome = welcome

	if err := c.conn.SetDeadline(time.Time{}); err != nil {
		return fmt.Errorf("clear deadline: %w", err)
	}
	return nil
}

// expect reads the next packet of the handshake and requires it to be want.
func (c *Client) expect(want packetType) (*packetReader, error) {
	got, payload, err := readFrame(c.reader, c.recvKey)
	if err != nil {
		if isDisconnect(err) {
			return nil, fmt.Errorf("%w: %w", ErrClosed, err)
		}
		return nil, err
	}
	r := newReader(payload)
	if got == want {
		return r, nil
	}
	if err := refusal(got, r); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%w: expected packet type %d, got %d", ErrProtocol, want, got)
}

// refusal translates the packets with which a server turns us away.
func refusal(t packetType, r *packetReader) error {
	switch t {
	case packetServerFull:
		return ErrServerFull
	case packetServerBanned:
		return ErrServerBanned
	case packetServerError:
		code := NetworkErrorCode(r.uint8())
		if r.err != nil {
			return r.err
		}
		return &ServerError{Code: code}
	default:
		return nil
	}
}

// isDisconnect reports whether a read failed because the connection is gone,
// as opposed to a timeout or bad data. Matching *net.OpError covers connection
// resets, whose error numbers differ between platforms.
func isDisconnect(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var opErr *net.OpError
	return errors.As(err, &opErr) && !opErr.Timeout()
}

func (c *Client) parseProtocol(r *packetReader) error {
	c.protocolVersion = r.uint8()
	for r.bool() {
		typ := r.uint16()
		freq := UpdateFrequency(r.uint16())
		if typ <= 0xFF {
			c.frequencies[UpdateType(typ)] = freq
		}
	}
	return r.err
}

func parseWelcome(r *packetReader) (WelcomeInfo, error) {
	w := WelcomeInfo{
		ServerName: r.string(),
		Version:    r.string(),
		Dedicated:  r.bool(),
		MapName:    r.string(),
		Seed:       r.uint32(),
		Landscape:  Landscape(r.uint8()),
		StartDate:  r.uint32(),
		MapWidth:   r.uint16(),
		MapHeight:  r.uint16(),
	}
	return w, r.err
}

func parseCompanyEconomy(r *packetReader) CompanyEconomyEvent {
	e := CompanyEconomyEvent{
		CompanyID:      r.uint8(),
		Money:          r.int64(),
		Loan:           r.int64(),
		Income:         r.int64(),
		DeliveredCargo: r.uint16(),
	}
	for i := range e.History {
		e.History[i] = EconomyQuarter{
			CompanyValue:   r.int64(),
			Performance:    r.uint16(),
			DeliveredCargo: r.uint16(),
		}
	}
	return e
}

// parseVehicleCounts reads one count per NetworkVehicleType, in the order of
// that enum.
func parseVehicleCounts(r *packetReader) VehicleCounts {
	return VehicleCounts{
		Trains: r.uint16(),
		Trucks: r.uint16(),
		Buses:  r.uint16(),
		Planes: r.uint16(),
		Ships:  r.uint16(),
	}
}

// Welcome returns the most recent SERVER_WELCOME information.
func (c *Client) Welcome() WelcomeInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.welcome
}

// ProtocolVersion returns the admin protocol version of the server (3 for
// OpenTTD 15.3).
func (c *Client) ProtocolVersion() uint8 { return c.protocolVersion }

// SupportedFrequencies returns the frequencies the server announced for each
// update type.
func (c *Client) SupportedFrequencies() map[UpdateType]UpdateFrequency {
	return maps.Clone(c.frequencies)
}

// Events returns the stream of server events. The first one is the
// WelcomeEvent, the last one a DisconnectEvent, after which the channel is
// closed. The client never blocks on a slow consumer: events that do not fit
// in the buffer are discarded and counted by Dropped. The DisconnectEvent is
// never discarded.
func (c *Client) Events() <-chan Event { return c.events }

// Dropped returns the number of events discarded because the buffer was full.
func (c *Client) Dropped() uint64 { return c.dropped.Load() }

// Done is closed when the session has ended.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err returns why the session ended, or nil while it is alive.
func (c *Client) Err() error {
	select {
	case <-c.done:
		return c.err
	default:
		return nil
	}
}

// Subscribe asks the server to push updates of a type at the given frequency.
// FrequencyNone cancels the subscription. The server does not acknowledge.
//
// Subscribing to UpdateCmdLogging also asks for the names of the commands, which
// the server sends before the first CommandEvent.
func (c *Client) Subscribe(ctx context.Context, typ UpdateType, freq UpdateFrequency) error {
	supported, ok := c.frequencies[typ]
	if !ok {
		return fmt.Errorf("%w: server does not offer update type %d", ErrInvalidArgument, typ)
	}
	// The server disconnects on unsupported frequencies. A set containing
	// Poll would also silently disable company updates, which OpenTTD only
	// sends when the set is exactly Automatic.
	if freq&FrequencyPoll != 0 || freq&^supported != 0 {
		return fmt.Errorf("%w: frequency %#x cannot be subscribed for update type %d", ErrInvalidArgument, freq, typ)
	}
	if typ == UpdateCmdLogging && freq != FrequencyNone {
		if err := c.Poll(ctx, UpdateCmdNames, 0); err != nil {
			return err
		}
	}
	p := newPacket(packetAdminUpdateFrequency)
	p.uint16(uint16(typ))
	p.uint16(uint16(freq))
	return c.send(ctx, p)
}

// Poll asks the server to send a type of information once. extra selects the
// client or company for UpdateClientInfo and UpdateCompanyInfo (PollAll for
// every one) and is ignored otherwise. The answer arrives on Events.
func (c *Client) Poll(ctx context.Context, typ UpdateType, extra uint32) error {
	if c.frequencies[typ]&FrequencyPoll == 0 {
		return fmt.Errorf("%w: update type %d cannot be polled", ErrInvalidArgument, typ)
	}
	p := newPacket(packetAdminPoll)
	p.uint8(uint8(typ)) // one byte here, two in ADMIN_UPDATE_FREQUENCY
	p.uint32(extra)
	return c.send(ctx, p)
}

// Rcon runs a console command on the server and returns its output. Calls are
// serialized. When ctx is cancelled the command has already been sent and may
// still run; its output is discarded.
//
// Commands whose effect is asynchronous, such as pause or the content
// commands, print some or all of their output to the console (UpdateConsole)
// after the call has returned.
func (c *Client) Rcon(ctx context.Context, command string) ([]RconLine, error) {
	if command == "" || len(command) > MaxRconCommandLength {
		return nil, fmt.Errorf("%w: rcon command must be 1 to %d bytes", ErrInvalidArgument, MaxRconCommandLength)
	}
	p := newPacket(packetAdminRcon)
	p.string(command)
	if p.err != nil {
		return nil, p.err
	}

	select {
	case <-c.rconTurn:
	case <-ctx.Done():
		return nil, fmt.Errorf("openttd admin: rcon: %w", ctx.Err())
	case <-c.done:
		return nil, c.closedError()
	}
	defer func() { c.rconTurn <- struct{}{} }()

	if err := c.usable(ctx); err != nil {
		return nil, err
	}
	call := &rconCall{done: make(chan struct{})}
	// Register before writing so that the answer cannot overtake us. Holding
	// rconTurn keeps queue order and wire order the same.
	c.mu.Lock()
	c.rconQueue = append(c.rconQueue, call)
	c.mu.Unlock()
	if err := c.write(p); err != nil {
		return nil, err // the session is over, the queue no longer matters
	}

	select {
	case <-call.done:
		return call.lines, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("openttd admin: rcon: %w", ctx.Err())
	case <-c.done:
		// The answer may have completed just before the session ended.
		select {
		case <-call.done:
			return call.lines, nil
		default:
			return nil, c.closedError()
		}
	}
}

// SendChat sends a chat message as the server. dest is a client or company ID
// and is ignored for DestBroadcast.
func (c *Client) SendChat(ctx context.Context, action NetworkAction, destType DestType, dest uint32, message string) error {
	switch action {
	case ActionServerMessage, ActionChat, ActionChatCompany, ActionChatClient:
	default:
		return fmt.Errorf("%w: network action %d cannot be sent as chat", ErrInvalidArgument, action)
	}
	if destType > DestClient {
		return fmt.Errorf("%w: unknown chat destination %d", ErrInvalidArgument, destType)
	}
	if len(message) > MaxChatLength {
		return fmt.Errorf("%w: chat message exceeds %d bytes", ErrInvalidArgument, MaxChatLength)
	}
	p := newPacket(packetAdminChat)
	p.uint8(uint8(action))
	p.uint8(uint8(destType))
	p.uint32(dest)
	p.string(message)
	return c.send(ctx, p)
}

// Ping sends a ping and waits for the pong carrying the same payload.
func (c *Client) Ping(ctx context.Context, payload uint32) error {
	if err := c.usable(ctx); err != nil {
		return err
	}
	pong := make(chan struct{})
	c.mu.Lock()
	// Waiters are served in order and stay registered if their caller gives
	// up, so that a late pong is not credited to a newer ping.
	c.pings[payload] = append(c.pings[payload], pong)
	c.mu.Unlock()

	p := newPacket(packetAdminPing)
	p.uint32(payload)
	if err := c.write(p); err != nil {
		return err
	}

	select {
	case <-pong:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("openttd admin: ping: %w", ctx.Err())
	case <-c.done:
		return c.closedError()
	}
}

// Close ends the session: it says goodbye with ADMIN_QUIT, closes the socket
// and waits for the read loop. It is safe to call repeatedly.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.closing.Store(true)
		select {
		case <-c.done:
			return
		default:
		}
		if err := c.write(newPacket(packetAdminQuit)); err != nil {
			c.logger.Debug("send quit", "error", err)
		} else {
			// Let the server hang up first; closing a socket with unread
			// data would reset the connection and could lose the goodbye.
			timer := time.NewTimer(closeLinger)
			defer timer.Stop()
			select {
			case <-c.done:
			case <-timer.C:
			}
		}
		c.closeConn()
	})
	<-c.done
	return nil
}

// usable reports whether a new request may be started.
func (c *Client) usable(ctx context.Context) error {
	if c.closing.Load() {
		return fmt.Errorf("%w: client is closing", ErrClosed)
	}
	select {
	case <-c.done:
		return c.closedError()
	default:
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("openttd admin: %w", err)
	}
	return nil
}

// closedError describes an ended session; it always matches ErrClosed. It may
// only be called after done is closed.
func (c *Client) closedError() error {
	if errors.Is(c.err, ErrClosed) {
		return c.err
	}
	return fmt.Errorf("%w: %w", ErrClosed, c.err)
}

func (c *Client) send(ctx context.Context, p *packetBuilder) error {
	if err := c.usable(ctx); err != nil {
		return err
	}
	return c.write(p)
}

// write encrypts and sends one packet. Encryption and transmission happen
// under one lock because the cipher state depends on the order. A failed write
// may leave a partial packet behind, so it ends the session.
func (c *Client) write(p *packetBuilder) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	if c.writeErr != nil {
		return c.writeErr
	}
	frame, err := encodeFrame(p, c.sendKey)
	if err != nil {
		return err
	}
	// Until encryption starts, the deadline of the handshake applies.
	if c.sendKey != nil {
		err = c.conn.SetWriteDeadline(time.Now().Add(c.writeTimeout))
	}
	if err == nil {
		_, err = c.conn.Write(frame)
	}
	if err != nil {
		c.writeErr = fmt.Errorf("%w: write: %w", ErrClosed, err)
		c.closeConn()
		return c.writeErr
	}
	return nil
}

func (c *Client) closeConn() {
	if err := c.conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		c.logger.Debug("close connection", "error", err)
	}
}

// emit delivers an event without ever blocking. It is only called by Connect
// before the read loop starts and then by the read loop, so the length check
// cannot be invalidated by another producer.
func (c *Client) emit(e Event) {
	if len(c.events) < c.eventBuffer {
		c.events <- e
		return
	}
	if n := c.dropped.Add(1); n%dropLogEvery == 1 {
		c.logger.Warn("event consumer too slow, dropping admin events", "dropped", n)
	}
}

func (c *Client) readLoop() {
	var err error
	for err == nil {
		var (
			t       packetType
			payload []byte
		)
		t, payload, err = readFrame(c.reader, c.recvKey)
		if err == nil {
			err = c.handle(t, newReader(payload))
		}
	}
	c.finish(err)
}

// finish publishes the end of the session.
func (c *Client) finish(cause error) {
	c.closeConn()

	// A failed write closes the socket, so the read fails with net.ErrClosed
	// and the write error is the real cause.
	c.writeMu.Lock()
	writeErr := c.writeErr
	if writeErr == nil {
		c.writeErr = ErrClosed
	}
	c.writeMu.Unlock()

	var serverErr *ServerError
	switch {
	case c.closing.Load():
		c.err = ErrClosed
	case errors.As(cause, &serverErr), errors.Is(cause, ErrProtocol), errors.Is(cause, ErrServerFull), errors.Is(cause, ErrServerBanned):
		c.err = cause
	case writeErr != nil && errors.Is(cause, net.ErrClosed):
		c.err = writeErr
	default:
		c.err = fmt.Errorf("%w: connection lost: %w", ErrClosed, cause)
	}

	c.events <- DisconnectEvent{Err: c.err} // uses the reserved slot
	close(c.events)
	close(c.done)
}

// handle processes one packet. An error ends the session.
func (c *Client) handle(t packetType, r *packetReader) error {
	var event Event
	switch t {
	case packetServerFull, packetServerBanned:
		return refusal(t, r)
	case packetServerError:
		err := refusal(t, r)
		var serverErr *ServerError
		if errors.As(err, &serverErr) {
			c.emit(ErrorEvent{Code: serverErr.Code})
		}
		return err
	case packetServerWelcome:
		welcome, err := parseWelcome(r)
		if err != nil {
			return err
		}
		c.mu.Lock()
		c.welcome = welcome
		c.mu.Unlock()
		event = WelcomeEvent{welcome}
	case packetServerNewGame:
		event = NewGameEvent{}
	case packetServerShutdown:
		event = ShutdownEvent{}
	case packetServerDate:
		event = DateEvent{Date: r.uint32()}
	case packetServerClientJoin:
		event = ClientJoinEvent{ClientID: r.uint32()}
	case packetServerClientInfo:
		event = ClientInfoEvent{
			ClientID:  r.uint32(),
			Hostname:  r.string(),
			Name:      r.string(),
			Language:  r.uint8(),
			JoinDate:  r.uint32(),
			CompanyID: r.uint8(),
		}
	case packetServerClientUpdate:
		event = ClientUpdateEvent{ClientID: r.uint32(), Name: r.string(), CompanyID: r.uint8()}
	case packetServerClientQuit:
		event = ClientQuitEvent{ClientID: r.uint32()}
	case packetServerClientError:
		event = ClientErrorEvent{ClientID: r.uint32(), ErrorCode: NetworkErrorCode(r.uint8())}
	case packetServerCompanyNew:
		event = CompanyNewEvent{CompanyID: r.uint8()}
	case packetServerCompanyInfo:
		event = CompanyInfoEvent{
			CompanyID:            r.uint8(),
			Name:                 r.string(),
			ManagerName:          r.string(),
			Colour:               r.uint8(),
			Protected:            r.bool(),
			InauguratedYear:      r.uint32(),
			IsAI:                 r.bool(),
			QuartersOfBankruptcy: r.uint8(),
		}
	case packetServerCompanyUpdate:
		event = CompanyUpdateEvent{
			CompanyID:            r.uint8(),
			Name:                 r.string(),
			ManagerName:          r.string(),
			Colour:               r.uint8(),
			Protected:            r.bool(),
			QuartersOfBankruptcy: r.uint8(),
		}
	case packetServerCompanyRemove:
		event = CompanyRemoveEvent{CompanyID: r.uint8(), Reason: CompanyRemoveReason(r.uint8())}
	case packetServerCompanyEconomy:
		event = parseCompanyEconomy(r)
	case packetServerCompanyStats:
		event = CompanyStatsEvent{
			CompanyID: r.uint8(),
			Vehicles:  parseVehicleCounts(r),
			Stations:  parseVehicleCounts(r),
		}
	case packetServerChat:
		event = ChatEvent{
			Action:   NetworkAction(r.uint8()),
			DestType: DestType(r.uint8()),
			ClientID: r.uint32(),
			Message:  r.string(),
			Data:     r.uint64(),
		}
	case packetServerCmdNames:
		for r.bool() {
			id, name := r.uint16(), r.string()
			if r.err == nil {
				c.commandNames[id] = name
			}
		}
	case packetServerCmdLogging:
		// The parameters and the frame that follow are of no use to us, and their
		// layout depends on the release.
		client, company, command := r.uint32(), r.uint8(), r.uint16()
		if client != ServerClientID {
			event = CommandEvent{ClientID: client, CompanyID: company, Name: c.commandNames[command]}
		}
	case packetServerConsole:
		event = ConsoleEvent{Origin: r.string(), Message: r.string()}
	case packetServerRcon:
		line := RconLine{Colour: r.uint16(), Output: r.string()}
		if r.err == nil {
			c.addRconLine(line)
		}
	case packetServerRconEnd:
		c.endRcon()
	case packetServerPong:
		payload := r.uint32()
		if r.err == nil {
			c.pong(payload)
		}
	default:
		// docs/admin_network.md: ignore packets we do not know.
		c.logger.Debug("ignoring admin packet", "type", uint8(t))
	}
	if r.err != nil {
		return fmt.Errorf("packet type %d: %w", t, r.err)
	}
	if event != nil {
		c.emit(event)
	}
	return nil
}

// addRconLine and endRcon assign output to the oldest unanswered command: the
// server executes commands one after the other and ends each with RCON_END.
func (c *Client) addRconLine(line RconLine) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.rconQueue) == 0 {
		c.logger.Debug("rcon output without a pending command")
		return
	}
	c.rconQueue[0].lines = append(c.rconQueue[0].lines, line)
}

func (c *Client) endRcon() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.rconQueue) == 0 {
		c.logger.Debug("rcon end without a pending command")
		return
	}
	call := c.rconQueue[0]
	c.rconQueue[0] = nil
	c.rconQueue = c.rconQueue[1:]
	close(call.done)
}

func (c *Client) pong(payload uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	waiters := c.pings[payload]
	if len(waiters) == 0 {
		return
	}
	close(waiters[0])
	if len(waiters) == 1 {
		delete(c.pings, payload)
		return
	}
	c.pings[payload] = waiters[1:]
}
