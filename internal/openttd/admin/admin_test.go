package admin

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

const testPassword = "s3cret-admin-password"

// ---- packets ----------------------------------------------------------------

func TestPacketRoundTrip(t *testing.T) {
	p := newPacket(packetAdminChat)
	p.uint8(0x11)
	p.uint16(0x2233)
	p.uint32(0x44556677)
	p.uint64(0x8899aabbccddeeff)
	p.bool(true)
	p.bool(false)
	p.string("héllo")
	p.bytes([]byte{1, 2, 3})

	frame, err := encodeFrame(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{
		30, 0, byte(packetAdminChat),
		0x11,
		0x33, 0x22,
		0x77, 0x66, 0x55, 0x44,
		0xff, 0xee, 0xdd, 0xcc, 0xbb, 0xaa, 0x99, 0x88,
		1, 0,
		'h', 0xc3, 0xa9, 'l', 'l', 'o', 0,
		1, 2, 3,
	}
	if !bytes.Equal(frame, want) {
		t.Fatalf("frame\n got %x\nwant %x", frame, want)
	}

	typ, payload, err := readFrame(bytes.NewReader(frame), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := newReader(payload)
	var tail [3]byte
	got := []any{r.uint8(), r.uint16(), r.uint32(), r.uint64(), r.bool(), r.bool(), r.string()}
	r.bytes(tail[:])
	wantValues := []any{uint8(0x11), uint16(0x2233), uint32(0x44556677), uint64(0x8899aabbccddeeff), true, false, "héllo"}
	if typ != packetAdminChat || r.err != nil || r.remaining() != 0 || tail != [3]byte{1, 2, 3} || !reflect.DeepEqual(got, wantValues) {
		t.Fatalf("decoded type %d, values %v, tail %v, err %v", typ, got, tail, r.err)
	}
}

func TestReadFrameRejectsMalformed(t *testing.T) {
	encrypted := &sessionCipher{}
	for name, tc := range map[string]struct {
		data   []byte
		cipher *sessionCipher
		want   error
	}{
		"zero size":          {[]byte{0, 0}, nil, ErrProtocol},
		"no type byte":       {[]byte{2, 0}, nil, ErrProtocol},
		"above TCP MTU":      {[]byte{0x00, 0x80}, nil, ErrProtocol},
		"maximum uint16":     {[]byte{0xff, 0xff}, nil, ErrProtocol},
		"no room for mac":    {append([]byte{18, 0}, make([]byte, 16)...), encrypted, ErrProtocol},
		"forged ciphertext":  {append([]byte{19, 0}, make([]byte, 17)...), encrypted, ErrProtocol},
		"truncated body":     {[]byte{10, 0, 1}, nil, io.ErrUnexpectedEOF},
		"missing body":       {[]byte{10, 0}, nil, io.ErrUnexpectedEOF},
		"truncated size":     {[]byte{10}, nil, io.ErrUnexpectedEOF},
		"clean end of input": {nil, nil, io.EOF},
	} {
		if _, _, err := readFrame(bytes.NewReader(tc.data), tc.cipher); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
	}
}

func TestEncodeFrameLimits(t *testing.T) {
	cipher := &sessionCipher{}
	p := newPacket(packetAdminRcon)
	p.bytes(make([]byte, maxPacketSize))
	if _, err := encodeFrame(p, cipher); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("oversized packet: got %v", err)
	}
	if *cipher != (sessionCipher{}) {
		t.Fatal("rejected packet advanced the cipher")
	}

	bad := newPacket(packetAdminRcon)
	bad.string("a\x00b")
	if _, err := encodeFrame(bad, nil); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("embedded NUL: got %v", err)
	}
}

func TestPacketReaderTruncation(t *testing.T) {
	r := newReader([]byte{1, 2, 3})
	if r.uint32() != 0 || !errors.Is(r.err, ErrProtocol) {
		t.Fatalf("short read: err %v", r.err)
	}
	if r.uint8() != 0 || r.bool() || r.string() != "" {
		t.Fatal("reads after an error must yield zero values")
	}

	r = newReader([]byte("no terminator"))
	if r.string() != "" || !errors.Is(r.err, ErrProtocol) {
		t.Fatalf("unterminated string: err %v", r.err)
	}
}

// ---- dates ------------------------------------------------------------------

func TestDates(t *testing.T) {
	// startOfYear is TimerGame::DateAtStartOfYear from OpenTTD.
	startOfYear := func(y int) uint32 {
		leap := 0
		if y != 0 {
			leap = (y-1)/4 - (y-1)/100 + (y-1)/400 + 1
		}
		return uint32(365*y + leap)
	}
	for _, year := range []int{0, 1, 4, 100, 400, 1900, 1920, 1950, 2000, 2001, 2400, 9999, 12000} {
		if got, want := FormatDate(startOfYear(year)), fmt.Sprintf("%04d-01-01", year); got != want {
			t.Errorf("start of year %d: got %s, want %s", year, got, want)
		}
	}
	for date, want := range map[uint32]string{
		59:                      "0000-02-29",
		712223:                  "1950-01-01",
		startOfYear(2000) + 59:  "2000-02-29",
		startOfYear(1900) + 59:  "1900-03-01",
		startOfYear(1951) - 1:   "1950-12-31",
		startOfYear(2026) + 336: "2026-12-03",
	} {
		if got := (DateEvent{Date: date}).String(); got != want {
			t.Errorf("date %d: got %s, want %s", date, got, want)
		}
	}
	if got := (DateEvent{Date: 712223}).Time(); !got.Equal(time.Date(1950, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("Time() = %v", got)
	}
}

// ---- crypto -----------------------------------------------------------------

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The expected values were produced by compiling src/3rdparty/monocypher of
// OpenTTD 15.3 and performing the calls of network_crypto.cpp with the inputs
// below (crypto_x25519, crypto_blake2b, crypto_aead_lock, and
// crypto_aead_init_x followed by successive crypto_aead_write).
func TestMonocypherVectors(t *testing.T) {
	var clientSecret, serverSecret [keyLen]byte
	for i := range keyLen {
		clientSecret[i] = byte(i + 1)
		serverSecret[i] = byte(200 - i)
	}
	var challenge authChallenge
	var encryptionNonce [nonceLen]byte
	for i := range nonceLen {
		challenge.nonce[i] = byte(i*3 + 7)
		encryptionNonce[i] = byte(i*5 + 11)
	}
	var message [messageLen]byte
	for i := range messageLen {
		message[i] = byte(0xA0 + i)
	}

	client, err := ecdh.X25519().NewPrivateKey(clientSecret[:])
	if err != nil {
		t.Fatal(err)
	}
	server, err := ecdh.X25519().NewPrivateKey(serverSecret[:])
	if err != nil {
		t.Fatal(err)
	}
	copy(challenge.serverKey[:], server.PublicKey().Bytes())

	const clientPublic = "07a37cbc142093c8b755dc1b10e86cb426374ad16aa853ed0bdfc0b2b86d1c7c"
	if got, want := hex.EncodeToString(challenge.serverKey[:]), "8dafcfeeae9045ee9a78d78a99fcf32e7781e441eb073096c342b8e2dcc3b612"; got != want {
		t.Fatalf("server public key %s", got)
	}

	response, keys, err := buildAuthResponse(client, message, challenge, "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	gotKeys := hex.EncodeToString(keys.clientToServer[:]) + hex.EncodeToString(keys.serverToClient[:])
	if want := "555559f74bd0f94d3e4e238a63f24d478a03310bd6d7a9a88e23a1705801202f6175d03c0d64e5e34d9a886be706f25dc3fafa9c8ef94748466d4e52fd647a04"; gotKeys != want {
		t.Fatalf("derived keys %s", gotKeys)
	}
	if got, want := hex.EncodeToString(response), clientPublic+"41a76900539d9d4e60570cdab7b2dc49"+"8ae9ed6a6db506f0"; got != want {
		t.Fatalf("auth response\n got %s\nwant %s", got, want)
	}

	plaintexts := []string{"first", "", "a third message that is longer than one chacha20 block of sixty four bytes, to cross it", "fourth"}
	vectors := []struct {
		key      [keyLen]byte
		messages [][2]string // mac, ciphertext
	}{
		{keys.clientToServer, [][2]string{
			{"dc23feb172a11061b8c7cd0dcc395ac4", "dd9336faf8"},
			{"9df620ada29f107c946b652493506f33", ""},
			{"d846bf3bba05cd345d2c38767a254c00", "5d12f1f21126bde667ec9633ce09d591922d37e9e356a8f0c467dc23203c18f44ae51496e9c103df462a2dce0ce6a6595169b18fbb8b3d2f72790dc001408da778fe9197da713ea6fb3becf52cf0a17c69f3afca665c73"},
			{"db7d90e3ca904680b691799a271442b0", "0a015840215a"},
		}},
		{keys.serverToClient, [][2]string{
			{"6dbbe2ec69d917f5e379b7a055231542", "882c15f521"},
			{"1dc125a452a41fdab045722973faa083", ""},
			{"a2188b34538608eef79805f4c7070d3a", "7c3b39c25810b6adea453a987d4c70c023eeb5f581ee00f2d93a7135d5390cd60da3e852d8ace9b695c1b005900c6484c7ddd6106fa318c84f31c2c095a2b389532a89e847b488d70efe0d20bd672921798d16d1329b24"},
			{"203255c4ed4de6cb49e513ab90d8ba13", "24a5a3111e39"},
		}},
	}
	for dir, v := range vectors {
		sender, err := newSessionCipher(v.key, encryptionNonce)
		if err != nil {
			t.Fatal(err)
		}
		receiver, err := newSessionCipher(v.key, encryptionNonce)
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range v.messages {
			mac, ciphertext, err := sender.seal([]byte(plaintexts[i]))
			if err != nil {
				t.Fatal(err)
			}
			if hex.EncodeToString(mac[:]) != want[0] || hex.EncodeToString(ciphertext) != want[1] {
				t.Fatalf("direction %d message %d: mac %x ciphertext %x", dir, i, mac, ciphertext)
			}

			// A forgery fails and leaves the receiver in step.
			forged := unhex(t, want[0])
			forged[0] ^= 1
			if _, err := receiver.open(forged, ciphertext); !errors.Is(err, ErrProtocol) {
				t.Fatalf("forged mac accepted: %v", err)
			}
			plaintext, err := receiver.open(mac[:], ciphertext)
			if err != nil || string(plaintext) != plaintexts[i] {
				t.Fatalf("direction %d message %d: open = %q, %v", dir, i, plaintext, err)
			}
		}
	}
}

func TestAnswerChallengeRejectsLowOrderKey(t *testing.T) {
	if _, _, err := answerChallenge(authChallenge{}, testPassword); !errors.Is(err, ErrProtocol) {
		t.Fatalf("got %v, want ErrProtocol", err)
	}
}

// ---- mock server ------------------------------------------------------------

// mockPeer is the server side of one admin connection.
type mockPeer struct {
	t          *testing.T
	conn       net.Conn
	reader     *bufio.Reader
	send, recv *sessionCipher
}

// startMock listens on a local port and runs script for the first connection.
// The connection is closed when script returns.
func startMock(t *testing.T, script func(p *mockPeer)) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
			t.Error(err)
			return
		}
		script(&mockPeer{t: t, conn: conn, reader: bufio.NewReader(conn)})
	}()
	t.Cleanup(func() {
		listener.Close()
		select {
		case <-finished:
		case <-time.After(15 * time.Second):
			t.Error("mock server did not finish")
		}
	})
	return listener.Addr().String()
}

func (p *mockPeer) read(want packetType) *packetReader {
	got, payload, err := readFrame(p.reader, p.recv)
	if err != nil {
		p.t.Errorf("mock: reading packet %d: %v", want, err)
		return newReader(nil)
	}
	if got != want {
		p.t.Errorf("mock: got packet type %d, want %d", got, want)
	}
	return newReader(payload)
}

func (p *mockPeer) write(b *packetBuilder) {
	frame, err := encodeFrame(b, p.send)
	if err == nil {
		_, err = p.conn.Write(frame)
	}
	if err != nil {
		p.t.Errorf("mock: write: %v", err)
	}
}

// authenticate performs the server side of the handshake up to and including
// SERVER_ENABLE_ENCRYPTION. Like OpenTTD 15.3 it reports false, and the
// caller just hangs up, when the password does not match.
func (p *mockPeer) authenticate(password string) bool {
	join := p.read(packetAdminJoinSecure)
	name, version, mask := join.string(), join.string(), join.uint16()
	if join.err != nil || name != DefaultBotName || version != DefaultBotVersion || mask != 1<<authMethodPAKE {
		p.t.Errorf("mock: join = %q %q %#x (%v)", name, version, mask, join.err)
		return false
	}

	secret, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		p.t.Error(err)
		return false
	}
	serverKey := secret.PublicKey().Bytes()
	var kxNonce, encNonce [nonceLen]byte
	rand.Read(kxNonce[:])
	rand.Read(encNonce[:])
	request := newPacket(packetServerAuthRequest)
	request.uint8(uint8(authMethodPAKE))
	request.bytes(serverKey)
	request.bytes(kxNonce[:])
	p.write(request)

	response := p.read(packetAdminAuthResponse)
	var clientKey [keyLen]byte
	var mac [macLen]byte
	var message [messageLen]byte
	response.bytes(clientKey[:])
	response.bytes(mac[:])
	response.bytes(message[:])
	if response.err != nil || response.remaining() != 0 {
		p.t.Errorf("mock: bad auth response (%v)", response.err)
		return false
	}
	peer, err := ecdh.X25519().NewPublicKey(clientKey[:])
	if err != nil {
		p.t.Error(err)
		return false
	}
	shared, err := secret.ECDH(peer)
	if err != nil {
		p.t.Error(err)
		return false
	}
	keys := deriveKeys(shared, serverKey, clientKey[:], password)
	aead, err := chacha20poly1305.NewX(keys.clientToServer[:])
	if err != nil {
		p.t.Error(err)
		return false
	}
	if _, err := aead.Open(nil, kxNonce[:], append(message[:], mac[:]...), clientKey[:]); err != nil {
		return false
	}

	enable := newPacket(packetServerEnableEncryption)
	enable.bytes(encNonce[:])
	p.write(enable)
	if p.send, err = newSessionCipher(keys.serverToClient, encNonce); err != nil {
		p.t.Error(err)
		return false
	}
	if p.recv, err = newSessionCipher(keys.clientToServer, encNonce); err != nil {
		p.t.Error(err)
		return false
	}
	return true
}

var mockWelcome = WelcomeInfo{
	ServerName: "Mock Server",
	Version:    "15.3",
	Dedicated:  true,
	Seed:       0xdeadbeef,
	Landscape:  LandscapeTropic,
	StartDate:  712223,
	MapWidth:   256,
	MapHeight:  512,
}

var mockFrequencies = []UpdateFrequency{
	UpdateDate:           FrequencyPoll | FrequencyDaily | FrequencyWeekly | FrequencyMonthly | FrequencyQuarterly | FrequencyAnnually,
	UpdateClientInfo:     FrequencyPoll | FrequencyAutomatic,
	UpdateCompanyInfo:    FrequencyPoll | FrequencyAutomatic,
	UpdateCompanyEconomy: FrequencyPoll | FrequencyWeekly | FrequencyMonthly | FrequencyQuarterly | FrequencyAnnually,
	UpdateCompanyStats:   FrequencyPoll | FrequencyWeekly | FrequencyMonthly | FrequencyQuarterly | FrequencyAnnually,
	UpdateChat:           FrequencyAutomatic,
	UpdateConsole:        FrequencyAutomatic,
	UpdateCmdNames:       FrequencyPoll,
	UpdateCmdLogging:     FrequencyAutomatic,
	UpdateGameScript:     FrequencyAutomatic,
}

func welcomePacket(w WelcomeInfo) *packetBuilder {
	p := newPacket(packetServerWelcome)
	p.string(w.ServerName)
	p.string(w.Version)
	p.bool(w.Dedicated)
	p.string(w.MapName)
	p.uint32(w.Seed)
	p.uint8(uint8(w.Landscape))
	p.uint32(w.StartDate)
	p.uint16(w.MapWidth)
	p.uint16(w.MapHeight)
	return p
}

// join performs the complete handshake.
func (p *mockPeer) join() bool {
	if !p.authenticate(testPassword) {
		p.t.Error("mock: authentication failed")
		return false
	}
	protocol := newPacket(packetServerProtocol)
	protocol.uint8(3)
	for typ, freq := range mockFrequencies {
		protocol.bool(true)
		protocol.uint16(uint16(typ))
		protocol.uint16(uint16(freq))
	}
	protocol.bool(false)
	p.write(protocol)
	p.write(welcomePacket(mockWelcome))
	return true
}

// serve answers requests until the client quits. rcon may be nil.
func (p *mockPeer) serve(rcon func(command string)) {
	for {
		typ, payload, err := readFrame(p.reader, p.recv)
		if err != nil {
			if !isDisconnect(err) {
				p.t.Errorf("mock: %v", err)
			}
			return
		}
		r := newReader(payload)
		switch typ {
		case packetAdminQuit:
			return
		case packetAdminRcon:
			command := r.string()
			if rcon != nil {
				rcon(command)
			} else {
				p.answerRcon(command, "ran "+command)
			}
		case packetAdminPing:
			pong := newPacket(packetServerPong)
			pong.uint32(r.uint32())
			p.write(pong)
		default:
			p.t.Errorf("mock: unexpected packet type %d", typ)
		}
	}
}

func (p *mockPeer) answerRcon(command string, lines ...string) {
	for i, line := range lines {
		out := newPacket(packetServerRcon)
		out.uint16(uint16(i))
		out.string(line)
		p.write(out)
	}
	end := newPacket(packetServerRconEnd)
	end.string(command)
	p.write(end)
}

func testConfig(addr string) Config {
	return Config{
		Addr:     addr,
		Password: testPassword,
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func connect(t *testing.T, cfg Config) *Client {
	t.Helper()
	c, err := Connect(testContext(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func nextEvent(t *testing.T, c *Client) Event {
	t.Helper()
	select {
	case e, ok := <-c.Events():
		if !ok {
			t.Fatal("event channel closed")
		}
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for an event")
	}
	return nil
}

// drain reads events until the channel closes and returns them.
func drain(t *testing.T, c *Client) []Event {
	t.Helper()
	var events []Event
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e, ok := <-c.Events():
			if !ok {
				return events
			}
			events = append(events, e)
		case <-timeout:
			t.Fatal("event channel was not closed")
		}
	}
}

// ---- client -----------------------------------------------------------------

func TestConnectAndEvents(t *testing.T) {
	newGame := mockWelcome
	newGame.ServerName, newGame.Seed = "Second map", 42

	addr := startMock(t, func(p *mockPeer) {
		if !p.join() {
			return
		}
		send := func(typ packetType, fill func(b *packetBuilder)) {
			b := newPacket(typ)
			if fill != nil {
				fill(b)
			}
			p.write(b)
		}
		send(packetServerDate, func(b *packetBuilder) { b.uint32(712223) })
		send(packetServerClientInfo, func(b *packetBuilder) {
			b.uint32(2)
			b.string("10.0.0.1")
			b.string("Alice")
			b.uint8(0)
			b.uint32(712224)
			b.uint8(CompanySpectator)
		})
		send(packetServerClientJoin, func(b *packetBuilder) { b.uint32(2) })
		send(packetServerClientUpdate, func(b *packetBuilder) { b.uint32(2); b.string("Bob"); b.uint8(0) })
		send(packetServerClientError, func(b *packetBuilder) { b.uint32(2); b.uint8(uint8(NetworkErrorDesync)) })
		send(packetServerClientQuit, func(b *packetBuilder) { b.uint32(2) })
		send(packetServerCompanyNew, func(b *packetBuilder) { b.uint8(1) })
		send(packetServerCompanyInfo, func(b *packetBuilder) {
			b.uint8(1)
			b.string("Acme Transport")
			b.string("W. E. Coyote")
			b.uint8(4)
			b.bool(true)
			b.uint32(1950)
			b.bool(true)
			b.uint8(2)
		})
		send(packetServerCompanyUpdate, func(b *packetBuilder) {
			b.uint8(1)
			b.string("Acme")
			b.string("Coyote")
			b.uint8(5)
			b.bool(true)
			b.uint8(0)
		})
		send(packetServerCompanyRemove, func(b *packetBuilder) { b.uint8(1); b.uint8(uint8(CompanyRemovedBankrupt)) })
		send(packetServerConsole, func(b *packetBuilder) { b.string("console"); b.string("hello") })
		send(packetServerChat, func(b *packetBuilder) {
			b.uint8(uint8(ActionGiveMoney))
			b.uint8(uint8(DestTeam))
			b.uint32(2)
			b.string("money!")
			b.uint64(1 << 40)
		})
		// The names of the commands may take several packets.
		send(packetServerCmdNames, func(b *packetBuilder) {
			b.bool(true)
			b.uint16(0)
			b.string("CmdBuildRailroadTrack")
			b.bool(true)
			b.uint16(4)
			b.string("CmdLandscapeClear")
			b.bool(false)
		})
		send(packetServerCmdNames, func(b *packetBuilder) {
			b.bool(true)
			b.uint16(300)
			b.string("CmdPlantTree")
			b.bool(false)
		})
		command := func(client uint32, id uint16) {
			send(packetServerCmdLogging, func(b *packetBuilder) {
				b.uint32(client)
				b.uint8(3)
				b.uint16(id)
				b.uint16(4) // length of the parameters
				b.uint32(0xffffffff)
				b.uint32(77) // frame
			})
		}
		command(2, 4)
		command(ServerClientID, 4) // the server or an AI, ignored
		command(2, 300)
		command(2, 299)            // never named
		send(packetType(250), nil) // unknown, ignored
		send(packetServerRcon, func(b *packetBuilder) { b.uint16(0); b.string("stray") })
		send(packetServerNewGame, nil)
		p.write(welcomePacket(newGame))
		// Data appended by a future protocol version is ignored.
		send(packetServerDate, func(b *packetBuilder) { b.uint32(712225); b.string("extra") })
		send(packetServerShutdown, nil)
	})

	c := connect(t, testConfig(addr))
	if c.Welcome() != mockWelcome && c.Welcome() != newGame {
		t.Fatalf("welcome = %+v", c.Welcome())
	}
	if c.ProtocolVersion() != 3 {
		t.Fatalf("protocol version %d", c.ProtocolVersion())
	}
	if got := c.SupportedFrequencies()[UpdateClientInfo]; got != FrequencyPoll|FrequencyAutomatic {
		t.Fatalf("frequencies %#x", got)
	}

	events := drain(t, c)
	want := []Event{
		WelcomeEvent{mockWelcome},
		DateEvent{Date: 712223},
		ClientInfoEvent{ClientID: 2, Hostname: "10.0.0.1", Name: "Alice", JoinDate: 712224, CompanyID: CompanySpectator},
		ClientJoinEvent{ClientID: 2},
		ClientUpdateEvent{ClientID: 2, Name: "Bob", CompanyID: 0},
		ClientErrorEvent{ClientID: 2, ErrorCode: NetworkErrorDesync},
		ClientQuitEvent{ClientID: 2},
		CompanyNewEvent{CompanyID: 1},
		CompanyInfoEvent{CompanyID: 1, Name: "Acme Transport", ManagerName: "W. E. Coyote", Colour: 4, Protected: true, InauguratedYear: 1950, IsAI: true, QuartersOfBankruptcy: 2},
		CompanyUpdateEvent{CompanyID: 1, Name: "Acme", ManagerName: "Coyote", Colour: 5, Protected: true},
		CompanyRemoveEvent{CompanyID: 1, Reason: CompanyRemovedBankrupt},
		ConsoleEvent{Origin: "console", Message: "hello"},
		ChatEvent{Action: ActionGiveMoney, DestType: DestTeam, ClientID: 2, Message: "money!", Data: 1 << 40},
		CommandEvent{ClientID: 2, CompanyID: 3, Name: "CmdLandscapeClear"},
		CommandEvent{ClientID: 2, CompanyID: 3, Name: "CmdPlantTree"},
		CommandEvent{ClientID: 2, CompanyID: 3},
		NewGameEvent{},
		WelcomeEvent{newGame},
		DateEvent{Date: 712225},
		ShutdownEvent{},
	}
	if len(events) != len(want)+1 {
		t.Fatalf("got %d events: %#v", len(events), events)
	}
	if !reflect.DeepEqual(events[:len(want)], want) {
		for i := range want {
			if !reflect.DeepEqual(events[i], want[i]) {
				t.Errorf("event %d = %#v, want %#v", i, events[i], want[i])
			}
		}
	}
	last, ok := events[len(events)-1].(DisconnectEvent)
	if !ok || !errors.Is(last.Err, ErrClosed) || !errors.Is(last.Err, io.EOF) {
		t.Fatalf("last event = %#v", events[len(events)-1])
	}
	<-c.Done()
	if c.Welcome() != newGame {
		t.Fatalf("welcome was not updated: %+v", c.Welcome())
	}
	if _, err := c.Rcon(testContext(t), "x"); !errors.Is(err, ErrClosed) {
		t.Fatalf("rcon after disconnect: %v", err)
	}
	if err := c.Ping(testContext(t), 1); !errors.Is(err, ErrClosed) {
		t.Fatalf("ping after disconnect: %v", err)
	}
	if err := c.Poll(testContext(t), UpdateDate, 0); !errors.Is(err, ErrClosed) {
		t.Fatalf("poll after disconnect: %v", err)
	}
}

func TestRequestsOnTheWire(t *testing.T) {
	received := make(chan struct{})
	addr := startMock(t, func(p *mockPeer) {
		if !p.join() {
			return
		}
		r := p.read(packetAdminUpdateFrequency)
		if typ, freq := r.uint16(), r.uint16(); typ != 6 || freq != 0x40 || r.remaining() != 0 {
			t.Errorf("subscribe = %d %#x", typ, freq)
		}
		r = p.read(packetAdminUpdateFrequency)
		if typ, freq := r.uint16(), r.uint16(); typ != 0 || freq != 0 {
			t.Errorf("unsubscribe = %d %#x", typ, freq)
		}
		r = p.read(packetAdminPoll)
		if typ, extra := r.uint8(), r.uint32(); typ != 1 || extra != 0xffffffff || r.remaining() != 0 {
			t.Errorf("poll = %d %#x", typ, extra)
		}
		r = p.read(packetAdminChat)
		action, dest, id, msg := r.uint8(), r.uint8(), r.uint32(), r.string()
		if action != 5 || dest != 2 || id != 7 || msg != "psst" || r.remaining() != 0 {
			t.Errorf("chat = %d %d %d %q", action, dest, id, msg)
		}
		close(received)
		p.read(packetAdminQuit)
	})

	c := connect(t, testConfig(addr))
	ctx := testContext(t)

	invalid := map[string]error{
		"subscribe unsupported frequency": c.Subscribe(ctx, UpdateChat, FrequencyDaily),
		"subscribe with poll bit":         c.Subscribe(ctx, UpdateCompanyInfo, FrequencyPoll|FrequencyAutomatic),
		"subscribe unknown type":          c.Subscribe(ctx, UpdateType(99), FrequencyAutomatic),
		"poll chat":                       c.Poll(ctx, UpdateChat, 0),
		"poll unknown type":               c.Poll(ctx, UpdateType(99), 0),
		"chat bad action":                 c.SendChat(ctx, ActionKicked, DestBroadcast, 0, "x"),
		"chat bad destination":            c.SendChat(ctx, ActionChat, DestType(9), 0, "x"),
		"chat too long":                   c.SendChat(ctx, ActionChat, DestBroadcast, 0, strings.Repeat("x", MaxChatLength+1)),
		"chat with NUL":                   c.SendChat(ctx, ActionChat, DestBroadcast, 0, "a\x00"),
	}
	_, invalid["empty rcon"] = c.Rcon(ctx, "")
	_, invalid["long rcon"] = c.Rcon(ctx, strings.Repeat("x", MaxRconCommandLength+1))
	_, invalid["rcon with NUL"] = c.Rcon(ctx, "a\x00b")
	for name, err := range invalid {
		if !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%s: got %v, want ErrInvalidArgument", name, err)
		}
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := c.Poll(cancelled, UpdateDate, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("poll with cancelled context: %v", err)
	}

	for _, err := range []error{
		c.Subscribe(ctx, UpdateConsole, FrequencyAutomatic),
		c.Subscribe(ctx, UpdateDate, FrequencyNone),
		c.Poll(ctx, UpdateClientInfo, PollAll),
		c.SendChat(ctx, ActionChatClient, DestClient, 7, "psst"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	<-received
}

func TestConcurrentRconAndPing(t *testing.T) {
	addr := startMock(t, func(p *mockPeer) {
		if p.join() {
			p.serve(func(command string) {
				p.answerRcon(command, command+" line 1", command+" line 2", command+" line 3")
			})
		}
	})
	c := connect(t, testConfig(addr))

	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			command := fmt.Sprintf("cmd-%d", i)
			lines, err := c.Rcon(testContext(t), command)
			want := []RconLine{{0, command + " line 1"}, {1, command + " line 2"}, {2, command + " line 3"}}
			if err != nil || !reflect.DeepEqual(lines, want) {
				t.Errorf("%s: %v %v", command, lines, err)
			}
		}()
		go func() {
			defer wg.Done()
			if err := c.Ping(testContext(t), uint32(i%4)); err != nil {
				t.Errorf("ping: %v", err)
			}
		}()
	}
	wg.Wait()
}

func TestAbandonedRconOutputIsDiscarded(t *testing.T) {
	firstReceived := make(chan struct{})
	addr := startMock(t, func(p *mockPeer) {
		if !p.join() {
			return
		}
		first := p.read(packetAdminRcon).string()
		close(firstReceived)
		// Answer the first command only once the second one has arrived.
		second := p.read(packetAdminRcon).string()
		p.answerRcon(first, "late output")
		p.answerRcon(second, "fresh output")
		p.read(packetAdminQuit)
	})
	c := connect(t, testConfig(addr))

	ctx, cancel := context.WithCancel(testContext(t))
	go func() {
		<-firstReceived
		cancel()
	}()
	if _, err := c.Rcon(ctx, "slow"); !errors.Is(err, context.Canceled) {
		t.Fatalf("first rcon: %v", err)
	}
	lines, err := c.Rcon(testContext(t), "fast")
	if err != nil || !reflect.DeepEqual(lines, []RconLine{{0, "fresh output"}}) {
		t.Fatalf("second rcon: %v %v", lines, err)
	}
}

func TestServerErrorEndsSession(t *testing.T) {
	addr := startMock(t, func(p *mockPeer) {
		if !p.join() {
			return
		}
		p.read(packetAdminRcon)
		e := newPacket(packetServerError)
		e.uint8(uint8(NetworkErrorIllegalPacket))
		p.write(e)
	})
	c := connect(t, testConfig(addr))

	_, err := c.Rcon(testContext(t), "boom")
	var serverErr *ServerError
	if !errors.Is(err, ErrClosed) || !errors.Is(err, ErrProtocol) || !errors.As(err, &serverErr) || serverErr.Code != NetworkErrorIllegalPacket {
		t.Fatalf("rcon: %v", err)
	}
	events := drain(t, c)
	if len(events) != 3 || events[1] != (ErrorEvent{Code: NetworkErrorIllegalPacket}) {
		t.Fatalf("events: %#v", events)
	}
	if d := events[2].(DisconnectEvent); !errors.As(d.Err, &serverErr) {
		t.Fatalf("disconnect: %v", d.Err)
	}
}

func TestCorruptDataEndsSession(t *testing.T) {
	for name, data := range map[string][]byte{
		"forged packet":    append([]byte{19, 0}, make([]byte, 17)...),
		"impossible size":  {1, 0},
		"oversized packet": {0xff, 0xff},
	} {
		t.Run(name, func(t *testing.T) {
			addr := startMock(t, func(p *mockPeer) {
				if p.join() {
					p.conn.Write(data)
					io.Copy(io.Discard, p.conn)
				}
			})
			c := connect(t, testConfig(addr))
			events := drain(t, c)
			if d := events[len(events)-1].(DisconnectEvent); !errors.Is(d.Err, ErrProtocol) {
				t.Fatalf("disconnect: %v", d.Err)
			}
		})
	}
}

func TestTruncatedPacketEndsSession(t *testing.T) {
	addr := startMock(t, func(p *mockPeer) {
		if p.join() {
			b := newPacket(packetServerDate)
			b.uint16(1) // a date needs four bytes
			p.write(b)
			io.Copy(io.Discard, p.conn)
		}
	})
	c := connect(t, testConfig(addr))
	events := drain(t, c)
	if d := events[len(events)-1].(DisconnectEvent); !errors.Is(d.Err, ErrProtocol) {
		t.Fatalf("disconnect: %v", d.Err)
	}
}

func economyPacket(e CompanyEconomyEvent) *packetBuilder {
	p := newPacket(packetServerCompanyEconomy)
	p.uint8(e.CompanyID)
	p.int64(e.Money)
	p.int64(e.Loan)
	p.int64(e.Income)
	p.uint16(e.DeliveredCargo)
	for _, q := range e.History {
		p.int64(q.CompanyValue)
		p.uint16(q.Performance)
		p.uint16(q.DeliveredCargo)
	}
	return p
}

func statsPacket(e CompanyStatsEvent) *packetBuilder {
	p := newPacket(packetServerCompanyStats)
	p.uint8(e.CompanyID)
	for _, v := range []VehicleCounts{e.Vehicles, e.Stations} {
		for _, n := range []uint16{v.Trains, v.Trucks, v.Buses, v.Planes, v.Ships} {
			p.uint16(n)
		}
	}
	return p
}

func TestCompanyEconomyAndStats(t *testing.T) {
	economy := CompanyEconomyEvent{
		CompanyID:      3,
		Money:          -1_234_567_890_123,
		Loan:           300_000,
		Income:         math.MinInt64,
		DeliveredCargo: math.MaxUint16,
		History: [2]EconomyQuarter{
			{CompanyValue: 5_000_000_000, Performance: 1000, DeliveredCargo: 321},
			{CompanyValue: -42, Performance: 17, DeliveredCargo: 9},
		},
	}
	stats := CompanyStatsEvent{
		CompanyID: 14,
		Vehicles:  VehicleCounts{Trains: 1, Trucks: 2, Buses: 3, Planes: 4, Ships: 5},
		Stations:  VehicleCounts{Trains: 6, Trucks: 7, Buses: 8, Planes: 9, Ships: 0x0A0B},
	}

	// The economy packet is spelled out byte by byte so that a mistake shared
	// by the builder and the reader cannot hide.
	raw := newPacket(packetServerCompanyEconomy)
	raw.bytes([]byte{
		2,
		0xfe, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, // money -2
		0x10, 0x27, 0, 0, 0, 0, 0, 0, // loan 10000
		0x00, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, // income -256
		0x01, 0x02, // delivered cargo
		0x03, 0, 0, 0, 0, 0, 0, 0, 0x04, 0, 0x05, 0, // last quarter
		0x06, 0, 0, 0, 0, 0, 0, 0, 0x07, 0, 0x08, 0, // the one before
	})
	rawWant := CompanyEconomyEvent{
		CompanyID: 2, Money: -2, Loan: 10000, Income: -256, DeliveredCargo: 0x0201,
		History: [2]EconomyQuarter{{3, 4, 5}, {6, 7, 8}},
	}
	// The same for the order of NetworkVehicleType.
	rawStats := newPacket(packetServerCompanyStats)
	rawStats.bytes([]byte{
		2,
		1, 0, 2, 0, 3, 0, 4, 0, 5, 0, // train, lorry, bus, plane, ship
		6, 0, 7, 0, 8, 0, 9, 0, 10, 0,
	})
	rawStatsWant := CompanyStatsEvent{
		CompanyID: 2,
		Vehicles:  VehicleCounts{Trains: 1, Trucks: 2, Buses: 3, Planes: 4, Ships: 5},
		Stations:  VehicleCounts{Trains: 6, Trucks: 7, Buses: 8, Planes: 9, Ships: 10},
	}

	addr := startMock(t, func(p *mockPeer) {
		if !p.join() {
			return
		}
		p.write(economyPacket(economy))
		p.write(statsPacket(stats))
		p.write(raw)
		p.write(rawStats)
		// Data appended by a future protocol version is ignored.
		extended := statsPacket(stats)
		extended.uint32(0xffffffff)
		p.write(extended)
	})
	events := drain(t, connect(t, testConfig(addr)))
	want := []Event{WelcomeEvent{mockWelcome}, economy, stats, rawWant, rawStatsWant, stats}
	if len(events) != len(want)+1 {
		t.Fatalf("got %d events: %#v", len(events), events)
	}
	for i := range want {
		if !reflect.DeepEqual(events[i], want[i]) {
			t.Errorf("event %d = %#v, want %#v", i, events[i], want[i])
		}
	}
	if d := events[len(want)].(DisconnectEvent); errors.Is(d.Err, ErrProtocol) {
		t.Errorf("disconnect: %v", d.Err)
	}
}

func TestVehicleCountsTotal(t *testing.T) {
	if got := (VehicleCounts{}).Total(); got != 0 {
		t.Errorf("empty total %d", got)
	}
	if got := (VehicleCounts{Trains: 1, Trucks: 2, Buses: 3, Planes: 4, Ships: 5}).Total(); got != 15 {
		t.Errorf("total %d, want 15", got)
	}
	// The sum does not wrap around at the width of the fields.
	full := VehicleCounts{math.MaxUint16, math.MaxUint16, math.MaxUint16, math.MaxUint16, math.MaxUint16}
	if got := full.Total(); got != 5*math.MaxUint16 {
		t.Errorf("total %d, want %d", got, 5*math.MaxUint16)
	}
}

func TestTruncatedCompanyPacketsEndSession(t *testing.T) {
	for name, packet := range map[string]*packetBuilder{
		"economy": economyPacket(CompanyEconomyEvent{CompanyID: 1}),
		"stats":   statsPacket(CompanyStatsEvent{CompanyID: 1}),
	} {
		// Every proper prefix of the payload is rejected.
		for n := range len(packet.body) - typeFieldLen {
			t.Run(fmt.Sprintf("%s/%d bytes", name, n), func(t *testing.T) {
				addr := startMock(t, func(p *mockPeer) {
					if p.join() {
						p.write(&packetBuilder{body: packet.body[:typeFieldLen+n]})
						io.Copy(io.Discard, p.conn)
					}
				})
				c := connect(t, testConfig(addr))
				events := drain(t, c)
				if len(events) != 2 {
					t.Fatalf("a truncated packet produced an event: %#v", events)
				}
				if d := events[1].(DisconnectEvent); !errors.Is(d.Err, ErrProtocol) {
					t.Fatalf("disconnect: %v", d.Err)
				}
				<-c.Done()
				if err := c.Poll(testContext(t), UpdateDate, 0); !errors.Is(err, ErrClosed) {
					t.Fatalf("poll after disconnect: %v", err)
				}
			})
		}
	}
}

func TestSlowConsumerDoesNotBlock(t *testing.T) {
	addr := startMock(t, func(p *mockPeer) {
		if !p.join() {
			return
		}
		for i := range 100 {
			b := newPacket(packetServerDate)
			b.uint32(uint32(i))
			p.write(b)
		}
		p.serve(nil)
	})
	cfg := testConfig(addr)
	cfg.EventBuffer = 4
	c := connect(t, cfg)

	// Nobody reads events, yet replies keep flowing.
	if lines, err := c.Rcon(testContext(t), "still alive"); err != nil || len(lines) != 1 {
		t.Fatalf("rcon: %v %v", lines, err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	events := drain(t, c)
	if len(events) != 5 {
		t.Fatalf("got %d events, want the buffer plus the disconnect", len(events))
	}
	if _, ok := events[4].(DisconnectEvent); !ok {
		t.Fatalf("last event %#v", events[4])
	}
	if c.Dropped() != 97 {
		t.Fatalf("dropped %d, want 97", c.Dropped())
	}
}

func TestClose(t *testing.T) {
	quit := make(chan struct{})
	addr := startMock(t, func(p *mockPeer) {
		if p.join() {
			p.read(packetAdminQuit)
			close(quit)
		}
	})
	c := connect(t, testConfig(addr))
	if c.Err() != nil {
		t.Fatalf("live client has error %v", c.Err())
	}
	if _, ok := nextEvent(t, c).(WelcomeEvent); !ok {
		t.Fatal("first event is not the welcome")
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.Close(); err != nil {
				t.Errorf("close: %v", err)
			}
		}()
	}
	wg.Wait()
	<-quit

	select {
	case <-c.Done():
	default:
		t.Fatal("Done is open after Close")
	}
	events := drain(t, c)
	if len(events) != 1 || !errors.Is(events[0].(DisconnectEvent).Err, ErrClosed) {
		t.Fatalf("events after close: %#v", events)
	}
	if !errors.Is(c.Err(), ErrClosed) {
		t.Fatalf("Err() = %v", c.Err())
	}
	if err := c.SendChat(testContext(t), ActionChat, DestBroadcast, 0, "x"); !errors.Is(err, ErrClosed) {
		t.Fatalf("chat after close: %v", err)
	}
}

func TestCloseReleasesPendingCalls(t *testing.T) {
	received := make(chan struct{})
	addr := startMock(t, func(p *mockPeer) {
		if p.join() {
			p.read(packetAdminRcon)
			close(received)
			p.read(packetAdminQuit)
		}
	})
	c := connect(t, testConfig(addr))
	result := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := c.Rcon(testContext(t), "never answered")
			result <- err
		}()
	}
	<-received
	c.Close()
	for range 2 {
		if err := <-result; !errors.Is(err, ErrClosed) {
			t.Fatalf("pending rcon: %v", err)
		}
	}
}

// ---- failing handshakes -----------------------------------------------------

func TestWrongPassword(t *testing.T) {
	addr := startMock(t, func(p *mockPeer) {
		if p.authenticate("another password") {
			t.Error("mock accepted a wrong password")
		}
	})
	_, err := Connect(testContext(t), testConfig(addr))
	if !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("got %v, want ErrAuthFailed", err)
	}
	if strings.Contains(err.Error(), testPassword) {
		t.Fatal("error leaks the password")
	}
}

func TestHandshakeRefusals(t *testing.T) {
	errorPacket := func(code NetworkErrorCode) *packetBuilder {
		p := newPacket(packetServerError)
		p.uint8(uint8(code))
		return p
	}
	otherMethod := newPacket(packetServerAuthRequest)
	otherMethod.uint8(uint8(authMethodAuthorizedKey))
	otherMethod.bytes(make([]byte, keyLen+nonceLen))
	shortRequest := newPacket(packetServerAuthRequest)
	shortRequest.uint8(uint8(authMethodPAKE))
	shortRequest.bytes(make([]byte, 10))

	for name, tc := range map[string]struct {
		reply *packetBuilder // nil: hang up without a reply
		want  error
	}{
		"full":              {newPacket(packetServerFull), ErrServerFull},
		"banned":            {newPacket(packetServerBanned), ErrServerBanned},
		"wrong password":    {errorPacket(NetworkErrorWrongPassword), ErrAuthFailed},
		"no method":         {errorPacket(NetworkErrorNoAuthenticationMethodAvailable), ErrAuthFailed},
		"not expected":      {errorPacket(NetworkErrorNotExpected), ErrProtocol},
		"unexpected packet": {newPacket(packetServerDate), ErrProtocol},
		"other method":      {otherMethod, ErrProtocol},
		"short request":     {shortRequest, ErrProtocol},
		"hang up":           {nil, ErrClosed},
	} {
		t.Run(name, func(t *testing.T) {
			addr := startMock(t, func(p *mockPeer) {
				p.read(packetAdminJoinSecure)
				if tc.reply != nil {
					p.write(tc.reply)
				}
			})
			_, err := Connect(testContext(t), testConfig(addr))
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestHandshakeTimeoutAndCancel(t *testing.T) {
	silent := func(p *mockPeer) { io.Copy(io.Discard, p.conn) }

	cfg := testConfig(startMock(t, silent))
	cfg.AuthTimeout = 50 * time.Millisecond
	if _, err := Connect(testContext(t), cfg); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}

	ctx, cancel := context.WithCancel(testContext(t))
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := Connect(ctx, testConfig(startMock(t, silent))); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestConnectArguments(t *testing.T) {
	if _, err := Connect(testContext(t), Config{Addr: "127.0.0.1:1"}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("empty password: %v", err)
	}
	tooLong := Config{Addr: "127.0.0.1:1", Password: strings.Repeat("p", MaxPasswordLength+1)}
	if _, err := Connect(testContext(t), tooLong); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("long password: %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	var opErr *net.OpError
	if _, err := Connect(testContext(t), testConfig(addr)); !errors.As(err, &opErr) {
		t.Fatalf("refused connection: %v", err)
	}
}
