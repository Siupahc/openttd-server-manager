package bananas

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"
)

// item is content offered by the fake content server.
type item struct {
	typ      ContentType
	id       uint32
	size     uint32
	name     string
	version  string
	url      string
	desc     string
	uniqueID uint32
	md5      [md5Len]byte
	deps     []uint32
	tags     []string
}

func newItem(t ContentType, id uint32, name string, deps ...uint32) item {
	return item{typ: t, id: id, size: 100, name: name, version: "1", uniqueID: id, deps: deps}
}

func (it item) payload() []byte {
	p := []byte{byte(it.typ)}
	p = binary.LittleEndian.AppendUint32(p, it.id)
	p = binary.LittleEndian.AppendUint32(p, it.size)
	for _, s := range []string{it.name, it.version, it.url, it.desc} {
		p = append(append(p, s...), 0)
	}
	p = binary.LittleEndian.AppendUint32(p, it.uniqueID)
	p = append(p, it.md5[:]...)
	p = append(p, byte(len(it.deps)))
	for _, d := range it.deps {
		p = binary.LittleEndian.AppendUint32(p, d)
	}
	p = append(p, byte(len(it.tags)))
	for _, t := range it.tags {
		p = append(append(p, t...), 0)
	}
	return p
}

func frame(t packetType, payload []byte) []byte {
	return finishPacket(append(newPacket(t), payload...))
}

// fakeContent is a content server answering requests in order, like the real one.
type fakeContent struct {
	items []item

	// Behaviour, fixed before the first connection.
	ignoreInfoID   bool          // never answer requests by ID
	closeAfterList bool          // hang up after a list
	raw            []byte        // answer a list with these bytes instead
	closeAfterRaw  bool          // and hang up
	gate           chan struct{} // when set, lists wait until it is closed

	addr string

	mu    sync.Mutex
	lists [][]byte   // payloads of list requests
	asked [][]uint32 // IDs of requests by ID
}

func startFake(t *testing.T, f *fakeContent) *fakeContent {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.addr = listener.Addr().String()
	var wg sync.WaitGroup
	var conns []net.Conn
	var connsMu sync.Mutex
	wg.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			connsMu.Lock()
			conns = append(conns, conn)
			connsMu.Unlock()
			wg.Go(func() {
				defer func() { _ = conn.Close() }()
				f.serve(conn)
			})
		}
	})
	t.Cleanup(func() {
		_ = listener.Close()
		connsMu.Lock()
		for _, conn := range conns {
			_ = conn.Close()
		}
		connsMu.Unlock()
		wg.Wait()
	})
	return f
}

func (f *fakeContent) serve(conn net.Conn) {
	for {
		t, payload, err := readPacket(conn)
		if err != nil {
			return
		}
		var out []byte
		hangUp := false
		switch t {
		case packetClientInfoList:
			f.mu.Lock()
			f.lists = append(f.lists, payload)
			f.mu.Unlock()
			if f.gate != nil {
				<-f.gate
			}
			if f.raw != nil {
				out, hangUp = f.raw, f.closeAfterRaw
				break
			}
			for _, it := range f.items {
				if it.typ == ContentType(payload[0]) {
					out = append(out, frame(packetServerInfo, it.payload())...)
				}
			}
			hangUp = f.closeAfterList
		case packetClientInfoID:
			var ids []uint32
			for i := range int(binary.LittleEndian.Uint16(payload)) {
				ids = append(ids, binary.LittleEndian.Uint32(payload[2+4*i:]))
			}
			f.mu.Lock()
			f.asked = append(f.asked, ids)
			f.mu.Unlock()
			if f.ignoreInfoID {
				continue
			}
			for _, id := range ids {
				if i := slices.IndexFunc(f.items, func(it item) bool { return it.id == id }); i >= 0 {
					out = append(out, frame(packetServerInfo, f.items[i].payload())...)
				}
			}
		default:
			return
		}
		if _, err := conn.Write(out); err != nil {
			return
		}
		if hangUp {
			endStream(conn)
			return
		}
	}
}

// endStream ends the answers cleanly: closing outright while the client is still
// sending would reset the connection instead.
func endStream(conn net.Conn) {
	if tcp, ok := conn.(*net.TCPConn); ok && tcp.CloseWrite() == nil {
		// Until the client closes; how it does so does not matter.
		_, _ = io.Copy(io.Discard, conn)
	}
}

func (f *fakeContent) listCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.lists)
}

func (f *fakeContent) requestsByID() [][]uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

// testClient returns a client of the fake server. Its idle timeout is long, so
// that a test passing quickly shows the end of an exchange was recognised.
func testClient(f *fakeContent, opts Options) *Client {
	opts.TCPAddr = f.addr
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	c := NewClient(opts)
	c.timeouts = timeouts{total: 20 * time.Second, first: 10 * time.Second, idle: 10 * time.Second}
	return c
}

func tarGz(t *testing.T, name string, content []byte) (compressed, plain []byte) {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return gzipped(t, buf.Bytes()), buf.Bytes()
}

func gzipped(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func httpServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	return s
}
