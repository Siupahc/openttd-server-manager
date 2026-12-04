package bananas

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const downloadID = 1556995

func TestDownload(t *testing.T) {
	t.Parallel()
	compressed, plain := tarGz(t, "set/set.grf", []byte("content"))
	var posted string
	var web *httptest.Server
	web = httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /bananas":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			posted = string(body)
			_, _ = fmt.Fprintf(w, "7,2,1,%[1]s/other.tar.gz\r\n%d,2,%d,%[1]s/cdn/00000002-CSD_Set-1.tar.gz\n",
				web.URL, downloadID, len(compressed))
		case "GET /cdn/00000002-CSD_Set-1.tar.gz":
			_, _ = w.Write(compressed)
		default:
			http.NotFound(w, r)
		}
	})
	f := startFake(t, &fakeContent{items: []item{newItem(TypeNewGRF, downloadID, "CSD")}})
	c := testClient(f, Options{DownloadIndexURL: web.URL + "/bananas"})

	got, err := c.Download(t.Context(), downloadID)
	if err != nil {
		t.Fatal(err)
	}
	if posted != "1556995\n" {
		t.Errorf("posted %q", posted)
	}
	if got.Filename != "00000002-CSD_Set-1.tar" || !bytes.Equal(got.TarData, plain) {
		t.Errorf("Filename = %q, %d bytes of tar, want %d", got.Filename, len(got.TarData), len(plain))
	}
	if got.Entry.ContentID != downloadID || got.Entry.Name != "CSD" || got.Entry.Dependencies == nil {
		t.Errorf("Entry = %#v", got.Entry)
	}
	for _, id := range []uint32{0, invalidContentID} {
		if _, err := c.Download(t.Context(), id); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("ID %d: %v", id, err)
		}
	}
}

func TestDownloadFailures(t *testing.T) {
	t.Parallel()
	compressed, plain := tarGz(t, "a.grf", []byte("content"))
	bomb, _ := tarGz(t, "zeros", make([]byte, 1<<20))
	const limit = 64 << 10

	type reply struct {
		index       string // resolver answer; {url} and {size} are replaced
		indexStatus int
		archive     []byte
		redirect    string // where the archive request is sent
		chunked     bool   // send the archive without its length
	}
	line := fmt.Sprintf("%d,2,{size},{url}/a.tar.gz\n", downloadID)
	tests := map[string]struct {
		reply reply
		want  error
	}{
		"unknown content":  {reply{index: ""}, ErrNotFound},
		"other content":    {reply{index: "7,2,1,{url}/a.tar.gz\n"}, ErrNotFound},
		"resolver status":  {reply{indexStatus: 500}, ErrUpstream},
		"malformed line":   {reply{index: "nonsense\n"}, ErrUpstream},
		"bad size":         {reply{index: "1556995,2,x,{url}/a.tar.gz\n"}, ErrUpstream},
		"zero size":        {reply{index: "1556995,2,0,{url}/a.tar.gz\n"}, ErrUpstream},
		"declared too big": {reply{index: "1556995,2,65537,{url}/a.tar.gz\n"}, ErrTooLarge},
		"huge resolver":    {reply{index: strings.Repeat("x", maxIndexBytes+1)}, ErrTooLarge},
		"tcp only":         {reply{index: "1556995,2,10,ottd\n"}, ErrUpstream},
		"file URL":         {reply{index: "1556995,2,10,file:///etc/passwd\n"}, ErrUpstream},
		"relative URL":     {reply{index: "1556995,2,10,/a.tar.gz\n"}, ErrUpstream},
		"URL with login":   {reply{index: "1556995,2,10,https://u:p@example.org/a.tar.gz\n"}, ErrUpstream},
		"archive too big":  {reply{index: line, archive: bytes.Repeat([]byte{1}, limit+1)}, ErrTooLarge},
		"endless archive":  {reply{index: line, archive: bytes.Repeat([]byte{1}, limit+1), chunked: true}, ErrTooLarge},
		"size mismatch":    {reply{index: "1556995,2,3,{url}/a.tar.gz\n", archive: compressed}, ErrUpstream},
		"missing archive":  {reply{index: line}, ErrUpstream},
		"not gzip":         {reply{index: line, archive: plain[:100]}, ErrUpstream},
		"truncated gzip":   {reply{index: line, archive: compressed[:len(compressed)-4]}, ErrUpstream},
		"not tar":          {reply{index: line, archive: gzipped(t, []byte("hello"))}, ErrUpstream},
		"decompression":    {reply{index: line, archive: bomb}, ErrTooLarge},
		"redirect away":    {reply{index: line, redirect: "ftp://example.org/a.tar.gz"}, ErrUpstream},
		"redirect loop":    {reply{index: line, redirect: "/a.tar.gz"}, ErrUpstream},
	}
	f := startFake(t, &fakeContent{items: []item{newItem(TypeNewGRF, downloadID, "CSD")}})
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var web *httptest.Server
			web = httpServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost:
					if tt.reply.indexStatus != 0 {
						w.WriteHeader(tt.reply.indexStatus)
						return
					}
					_, _ = io.WriteString(w, strings.NewReplacer(
						"{url}", web.URL, "{size}", fmt.Sprint(min(max(len(tt.reply.archive), 1), limit)),
					).Replace(tt.reply.index))
				case tt.reply.redirect != "":
					http.Redirect(w, r, tt.reply.redirect, http.StatusFound)
				case tt.reply.archive == nil:
					http.NotFound(w, r)
				default:
					if tt.reply.chunked {
						w.(http.Flusher).Flush()
					}
					_, _ = w.Write(tt.reply.archive)
				}
			})
			c := testClient(f, Options{DownloadIndexURL: web.URL})
			c.maxDownload = limit
			got, err := c.Download(t.Context(), downloadID)
			if !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
			if got.TarData != nil || got.Filename != "" {
				t.Errorf("partial result %q", got.Filename)
			}
		})
	}
}

func TestDownloadRequiresHTTPS(t *testing.T) {
	t.Parallel()
	plain := httpServer(t, func(http.ResponseWriter, *http.Request) { t.Error("plain HTTP was used") })
	for name, handler := range map[string]http.HandlerFunc{
		"http URL": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprintf(w, "1556995,2,10,%s/a.tar.gz\n", plain.URL)
		},
		"redirect to http": func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				_, _ = fmt.Fprintf(w, "1556995,2,10,https://%s/a.tar.gz\n", r.Host)
				return
			}
			http.Redirect(w, r, plain.URL, http.StatusFound)
		},
	} {
		t.Run(name, func(t *testing.T) {
			secure := httptest.NewTLSServer(handler)
			t.Cleanup(secure.Close)
			c := NewClient(Options{DownloadIndexURL: secure.URL, HTTPClient: secure.Client()})
			if _, err := c.Download(t.Context(), downloadID); !errors.Is(err, ErrUpstream) {
				t.Errorf("error = %v, want ErrUpstream", err)
			}
		})
	}
}

func TestTarName(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{
		"/newgrf/00000002/x/00000002-CSDSignalSet_v2.01-1.tar.gz": "00000002-CSDSignalSet_v2.01-1.tar",
		"/a/Map.TAR.GZ":         "Map.tar",
		"/a/plain":              "plain.tar",
		"/a/with%20space.tar":   "with_space.tar",
		"/a/..%5C..%5Cevil.gz":  "_.._evil.tar",
		"/a/...hidden..tar.gz":  "hidden.tar",
		"/a/%C3%A9%C3%A9.gz":    "content-9.tar",
		"/a/..":                 "content-9.tar",
		"/":                     "content-9.tar",
		"":                      "content-9.tar",
		"/a/con.tar.gz":         "content-9.tar",
		"/a/NUL.backup.tar.gz":  "content-9.tar",
		"/" + long(200) + ".gz": long(maxStemBytes) + ".tar",
	} {
		u, err := url.Parse("https://example.org" + path)
		if err != nil {
			t.Fatal(err)
		}
		if got := tarName(u, 9); got != want {
			t.Errorf("tarName(%q) = %q, want %q", path, got, want)
		}
	}
}

func long(n int) string { return strings.Repeat("a", n) }
