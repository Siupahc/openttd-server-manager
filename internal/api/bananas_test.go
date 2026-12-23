package api

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"openttd-server-manager/internal/bananas"
	"openttd-server-manager/internal/newgrf"
	"openttd-server-manager/internal/server"
)

// content is an item of the fake BaNaNaS service.
type content struct {
	typ      bananas.ContentType
	id       uint32
	name     string
	uniqueID uint32
	md5      string // hex
	deps     []uint32
	archive  []byte // .tar.gz
}

func (c content) packet() []byte {
	p := []byte{0, 0, 4, byte(c.typ)}
	p = binary.LittleEndian.AppendUint32(p, c.id)
	p = binary.LittleEndian.AppendUint32(p, uint32(len(c.archive)))
	for _, s := range []string{c.name, "1", "", ""} {
		p = append(append(p, s...), 0)
	}
	p = binary.LittleEndian.AppendUint32(p, c.uniqueID)
	sum := make([]byte, 16)
	_, _ = hex.Decode(sum, []byte(c.md5))
	p = append(append(p, sum...), byte(len(c.deps)))
	for _, d := range c.deps {
		p = binary.LittleEndian.AppendUint32(p, d)
	}
	p = append(p, 0) // no tags
	binary.LittleEndian.PutUint16(p, uint16(len(p)))
	return p
}

// answer serves the content protocol on one connection.
func answer(conn net.Conn, items []content) {
	reader := bufio.NewReader(conn)
	for {
		var size [2]byte
		if _, err := io.ReadFull(reader, size[:]); err != nil {
			return
		}
		body := make([]byte, int(binary.LittleEndian.Uint16(size[:]))-2)
		if _, err := io.ReadFull(reader, body); err != nil {
			return
		}
		var out []byte
		switch body[0] {
		case 0: // list of a type
			for _, c := range items {
				if byte(c.typ) == body[1] {
					out = append(out, c.packet()...)
				}
			}
		case 1: // by ID
			for n := range int(binary.LittleEndian.Uint16(body[1:])) {
				id := binary.LittleEndian.Uint32(body[3+4*n:])
				if at := slices.IndexFunc(items, func(c content) bool { return c.id == id }); at >= 0 {
					out = append(out, items[at].packet()...)
				}
			}
		}
		if _, err := conn.Write(out); err != nil {
			return
		}
	}
}

// fakeBananas returns a client of a content service offering items.
func fakeBananas(t *testing.T, items []content) *bananas.Client {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			wg.Go(func() {
				defer func() { _ = conn.Close() }()
				_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
				answer(conn, items)
			})
		}
	})
	t.Cleanup(func() {
		_ = listener.Close()
		wg.Wait()
	})
	var web *httptest.Server
	web = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			for _, c := range items {
				if strconv.Itoa(int(c.id)) == strings.TrimSpace(string(body)) {
					fmt.Fprintf(w, "%d,%d,%d,%s/%s.tar.gz\n", c.id, c.typ, len(c.archive), web.URL, c.name)
				}
			}
			return
		}
		for _, c := range items {
			if r.URL.Path == "/"+c.name+".tar.gz" {
				_, _ = w.Write(c.archive)
				return
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(web.Close)
	return bananas.NewClient(bananas.Options{TCPAddr: listener.Addr().String(), DownloadIndexURL: web.URL})
}

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), zw.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// grfChecksum returns the checksum the library gives minimalGRF.
func grfChecksum(t *testing.T) string {
	t.Helper()
	library, err := newgrf.NewStore(patientTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := library.Close(); err != nil {
			t.Error(err)
		}
	}()
	items, err := library.Upload("a.grf", strings.NewReader(minimalGRF()), false)
	if err != nil {
		t.Fatal(err)
	}
	return items[0].MD5
}

func TestBananasRoutesRequireAuthAndMethods(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	expectRoutesRequireAuth(t, env, client, []route{
		{http.MethodGet, "/api/v1/bananas"},
		{http.MethodPost, "/api/v1/bananas/install"},
	})
}

func TestBananasUnavailable(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	resp, body := send(t, client, http.MethodGet, env.url+"/api/v1/bananas", "")
	expectError(t, resp, body, http.StatusServiceUnavailable, CodeUnavailable)
	resp, body = send(t, client, http.MethodPost, env.url+"/api/v1/bananas/install", `{"contentId":1}`)
	expectError(t, resp, body, http.StatusServiceUnavailable, CodeUnavailable)
}

func TestBananasWithRealServices(t *testing.T) {
	t.Parallel()
	sum := grfChecksum(t)
	client := fakeBananas(t, []content{
		{typ: bananas.TypeNewGRF, id: 1, name: "set", uniqueID: 0x41420102, md5: sum, deps: []uint32{2},
			archive: tarball(t, map[string]string{"set/set.grf": minimalGRF()})},
		{typ: bananas.TypeNewGRF, id: 2, name: "base", uniqueID: 0x41420102, md5: sum,
			archive: tarball(t, map[string]string{"base/base.grf": minimalGRF()})},
		{typ: bananas.TypeScenario, id: 3, name: "island", uniqueID: 3, md5: sum,
			archive: tarball(t, map[string]string{"island/island.scn": "OTTNscenario", "island/readme.txt": "hi"})},
		{typ: bananas.TypeScenario, id: 4, name: "empty", uniqueID: 4, md5: sum,
			archive: tarball(t, map[string]string{"empty/readme.txt": "hi"})},
	})

	env := newRealEnv(t, client)
	http1 := env.login(t)
	request := func(method, path, payload string, status int) string {
		t.Helper()
		resp, body := send(t, http1, method, env.url+path, payload)
		if resp.StatusCode != status {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, body)
		}
		return body
	}
	search := func() BananasSearchResponse {
		t.Helper()
		return decode[BananasSearchResponse](t, request(http.MethodGet, "/api/v1/bananas?q=set", "", 200))
	}
	if got := search(); got.Total != 1 || got.Items[0].ContentID != 1 || got.Items[0].Installed || got.UpdatedAt.IsZero() {
		t.Fatalf("search = %+v", got)
	}
	request(http.MethodGet, "/api/v1/bananas?type=nonsense", "", 400)
	request(http.MethodGet, "/api/v1/bananas?limit=x", "", 400)

	// Both items are the same NewGRF, so the dependency alone lands in the
	// library without a check against what this request uploaded.
	got := decode[BananasNewGRFInstallResponse](t,
		request(http.MethodPost, "/api/v1/bananas/install", `{"contentId":1,"includeDependencies":false}`, 201))
	if len(got.Installed) != 1 || got.Installed[0].Filename != "set.tar" || got.Skipped != 0 {
		t.Fatalf("install = %+v", got)
	}
	if found := search(); !found.Items[0].Installed {
		t.Errorf("search after install = %+v", found)
	}
	got = decode[BananasNewGRFInstallResponse](t, request(http.MethodPost, "/api/v1/bananas/install", `{"contentId":1}`, 201))
	if len(got.Installed) != 0 || got.Skipped != 2 {
		t.Errorf("second install = %+v", got)
	}
	request(http.MethodPost, "/api/v1/bananas/install", `{"contentId":99}`, 404)
	request(http.MethodPost, "/api/v1/bananas/install", `{}`, 400)
	request(http.MethodPost, "/api/v1/bananas/install", `{"contentId":1,"type":"ai"}`, 400)

	created := decode[server.ServerView](t, request(http.MethodPost, "/api/v1/servers", `{"name":"Trains"}`, 201))
	request(http.MethodPost, "/api/v1/bananas/install", `{"contentId":3,"type":"scenario"}`, 400)
	request(http.MethodPost, "/api/v1/bananas/install", `{"contentId":3,"type":"scenario","serverId":"nope"}`, 404)
	body := request(http.MethodPost, "/api/v1/bananas/install",
		`{"contentId":3,"type":"scenario","serverId":"`+created.ID+`"}`, 201)
	scenario := decode[BananasScenarioInstallResponse](t, body)
	if len(scenario.InstalledSaves) != 1 || scenario.InstalledSaves[0].Path != "scenario/island.scn" {
		t.Errorf("scenario = %s", body)
	}
	request(http.MethodPost, "/api/v1/bananas/install",
		`{"contentId":4,"type":"scenario","serverId":"`+created.ID+`"}`, 502)
}

func TestBananasUnreachable(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	env := newTestEnv(t, testOptions{bananas: bananas.NewClient(bananas.Options{TCPAddr: addr})})
	resp, body := send(t, env.login(t), http.MethodGet, env.url+"/api/v1/bananas", "")
	expectError(t, resp, body, http.StatusBadGateway, CodeUpstream)
}

func TestExtractScenariosIsBounded(t *testing.T) {
	t.Parallel()
	zr, err := gzip.NewReader(bytes.NewReader(tarball(t, map[string]string{"a.scn": "12345"})))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := extractScenarios(archive, 4); !errors.Is(err, bananas.ErrTooLarge) {
		t.Errorf("over the limit: %v", err)
	}
	if files, err := extractScenarios(archive, 5); err != nil || len(files) != 1 {
		t.Errorf("at the limit: %v, %v", files, err)
	}
}
