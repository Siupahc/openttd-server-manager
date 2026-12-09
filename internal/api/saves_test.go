package api

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"openttd-server-manager/internal/saves"
	"openttd-server-manager/internal/server"
)

// formField is a part of a multipart body: a file if filename is set.
type formField struct {
	name, filename string
	content        io.Reader
}

func fileField(filename, content string) formField {
	return formField{name: "file", filename: filename, content: strings.NewReader(content)}
}

func textField(name, value string) formField {
	return formField{name: name, content: strings.NewReader(value)}
}

// testMaxUpload is the savegame size limit of the test environments: far below
// the default, so that the tests of the limits do not stream hundreds of MiB.
const testMaxUpload = 1 << 20

// zeros yields zero bytes forever.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// postForm streams a multipart form to url.
func postForm(t *testing.T, client *http.Client, url string, fields ...formField) (*http.Response, string) {
	t.Helper()
	reader, writer := io.Pipe()
	form := multipart.NewWriter(writer)
	written := make(chan struct{})
	go func() {
		defer close(written)
		writer.CloseWithError(writeForm(form, fields))
	}()
	// Unblocks the writer if the server did not read everything.
	defer func() {
		_ = reader.Close()
		<-written
	}()
	return post(t, client, url, form.FormDataContentType(), reader)
}

func writeForm(form *multipart.Writer, fields []formField) error {
	for _, f := range fields {
		var part io.Writer
		var err error
		if f.filename != "" {
			part, err = form.CreateFormFile(f.name, f.filename)
		} else {
			part, err = form.CreateFormField(f.name)
		}
		if err != nil {
			return err
		}
		if _, err := io.Copy(part, f.content); err != nil {
			return err
		}
	}
	return form.Close()
}

func post(t *testing.T, client *http.Client, url, contentType string, body io.Reader) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(data)
}

func TestSaveRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	call := routeCaller(t, env, env.login(t))
	const base = "/api/v1/servers/a/saves"

	if got := call(http.MethodGet, base, "", 200, "saves a"); got != `{"saves":[]}` {
		t.Errorf("list = %s", got)
	}
	env.servers.files = []saves.SaveFile{{Path: "autosave/auto1.sav", Kind: saves.KindAutosave}}
	body := call(http.MethodGet, base, "", 200, "saves a")
	if got := decode[SaveListResponse](t, body); len(got.Saves) != 1 || got.Saves[0].Path != "autosave/auto1.sav" {
		t.Errorf("list = %s", body)
	}

	body = call(http.MethodPost, base+"/save-now", `{"name":"now"}`, 201, "save-now a now")
	if got := decode[saves.SaveFile](t, body); got.Path != "now.sav" {
		t.Errorf("save-now = %s", body)
	}
	call(http.MethodPost, base+"/save-now", "", 400)

	body = call(http.MethodPost, base+"/rename", `{"path":"x.sav","newName":"y"}`, 200, "rename a x.sav y")
	if got := decode[saves.SaveFile](t, body); got.Path != "y" {
		t.Errorf("rename = %s", body)
	}
	call(http.MethodPost, base+"/rename", `{"path":1}`, 400)

	body = call(http.MethodPost, base+"/load", `{"path":"scenario/e.scn"}`, 200, "load a scenario/e.scn", "get a")
	if got := decode[server.ServerView](t, body); got.ID != "a" {
		t.Errorf("load = %s", body)
	}
	call(http.MethodPost, base+"/load", "x", 400)

	if got := call(http.MethodDelete, base+"?path=autosave%2Fauto1.sav", "", 204, "delete-save a autosave/auto1.sav"); got != "" {
		t.Errorf("delete = %s", got)
	}
	for _, route := range []struct{ method, path string }{
		{http.MethodDelete, base},
		{http.MethodDelete, base + "?path="},
		{http.MethodGet, base + "/download"},
		{http.MethodGet, base + "/download?path="},
	} {
		body := call(route.method, route.path, "", 400)
		if got := errorOf(t, body); got.Code != CodeInvalidInput || got.Message != "query parameter path is required" {
			t.Errorf("%s: error = %+v", route.path, got)
		}
	}
}

func TestUploadRoute(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	const route = "/api/v1/servers/a/saves/upload"
	check := func(name string, resp *http.Response, body string, status int, calls ...string) {
		t.Helper()
		if resp.StatusCode != status {
			t.Errorf("%s: status %d, want %d, body %s", name, resp.StatusCode, status, body)
		}
		if got := env.servers.recorded(); !slices.Equal(got, calls) {
			t.Errorf("%s: calls %q, want %q", name, got, calls)
		}
		env.servers.reset(nil)
	}
	env.servers.reset(nil)

	content := "OTTX\x00\x01binary\r\n--not-a-boundary\r\n\xff"
	resp, body := postForm(t, client, env.url+route, textField("other", "x"), fileField("my world.sav", content))
	check("plain", resp, body, 201, "upload a my world.sav false")
	if got := decode[saves.SaveFile](t, body); got.Name != "my world.sav" || got.SizeBytes != int64(len(content)) {
		t.Errorf("upload = %s", body)
	}
	if string(env.servers.upload) != content {
		t.Errorf("content = %q", env.servers.upload)
	}

	for name, c := range map[string]struct {
		query  string
		fields []formField
		want   bool
	}{
		"query":              {"?overwrite=true", []formField{fileField("a.sav", "x")}, true},
		"field":              {"", []formField{textField("overwrite", "true"), fileField("a.sav", "x")}, true},
		"query beats field":  {"?overwrite=true", []formField{textField("overwrite", "false"), fileField("a.sav", "x")}, true},
		"other query value":  {"?overwrite=1", []formField{fileField("a.sav", "x")}, false},
		"other field value":  {"", []formField{textField("overwrite", "truexxxxxxxx"), fileField("a.sav", "x")}, false},
		"field after a file": {"", []formField{fileField("a.sav", "x"), textField("overwrite", "true")}, false},
	} {
		resp, body := postForm(t, client, env.url+route+c.query, c.fields...)
		check(name, resp, body, 201, "upload a a.sav "+strconv.FormatBool(c.want))
	}

	invalid := func(name, message string, resp *http.Response, body string) {
		t.Helper()
		check(name, resp, body, 400)
		if got := errorOf(t, body); got.Code != CodeInvalidInput || got.Message != message {
			t.Errorf("%s: error = %+v", name, got)
		}
	}
	const notForm, noFile = "request body must be multipart/form-data", "form field file is required"
	const broken = "request body is not a valid multipart form"
	for _, contentType := range []string{"", "application/json", "multipart/mixed; boundary=b", "multipart/form-data"} {
		resp, body := post(t, client, env.url+route, contentType, strings.NewReader("{}"))
		invalid(contentType, notForm, resp, body)
	}
	resp, body = postForm(t, client, env.url+route)
	invalid("empty form", noFile, resp, body)
	resp, body = postForm(t, client, env.url+route, textField("other", "x"))
	invalid("no file", noFile, resp, body)
	resp, body = postForm(t, client, env.url+route, textField("file", "x"))
	invalid("no filename", "form field file needs a filename", resp, body)

	const form = "multipart/form-data; boundary=b"
	resp, body = post(t, client, env.url+route, form, strings.NewReader("garbage"))
	invalid("no boundary", broken, resp, body)
	resp, body = post(t, client, env.url+route, form,
		strings.NewReader("--b\r\nContent-Disposition: form-data; name=\"other\"\r\n\r\ncut off"))
	invalid("truncated before the file", broken, resp, body)
	resp, body = post(t, client, env.url+route, form,
		strings.NewReader("--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.sav\"\r\n\r\ncut off"))
	check("truncated file", resp, body, 400, "upload a a.sav false")
	if got := errorOf(t, body); got.Code != CodeInvalidInput || got.Message != broken {
		t.Errorf("truncated file: error = %+v", got)
	}

	// The body limit is hit while skipping to the file.
	resp, body = postForm(t, client, env.url+route,
		formField{name: "other", content: io.LimitReader(zeros{}, uploadBodyLimit(testMaxUpload))}, fileField("a.sav", "x"))
	check("oversized before the file", resp, body, 413)
	if got := errorOf(t, body); got.Code != CodeTooLarge {
		t.Errorf("error = %+v", got)
	}
	// And while the file is being stored.
	resp, body = postForm(t, client, env.url+route,
		formField{name: "file", filename: "a.sav", content: io.LimitReader(zeros{}, uploadBodyLimit(testMaxUpload))})
	check("oversized file", resp, body, 413, "upload a a.sav false")
	if got := errorOf(t, body); got.Code != CodeTooLarge {
		t.Errorf("error = %+v", got)
	}

	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{fmt.Errorf("%w: a.sav exists", server.ErrConflict), 409, CodeConflict},
		{fmt.Errorf("%w: limit", server.ErrTooLarge), 413, CodeTooLarge},
		{fmt.Errorf("%w: header", server.ErrInvalidInput), 400, CodeInvalidInput},
		{errors.New("disk full"), 500, CodeInternal},
	} {
		env.servers.reset(c.err)
		resp, body := postForm(t, client, env.url+route, fileField("a.sav", "x"))
		expectError(t, resp, body, c.status, c.code)
	}
}

func TestDownloadRoute(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	const content = "OTTX\x00\x01<html>\xff"
	env.servers.download = filepath.Join(t.TempDir(), "save")
	if err := os.WriteFile(env.servers.download, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	const route = "/api/v1/servers/a/saves/download?path=autosave%2Fx.sav"

	for _, name := range []string{"x.sav", "my world, v=2.sav", "Zürich 'nord'.sav"} {
		env.servers.meta = saves.SaveFile{Name: name, SizeBytes: int64(len(content))}
		env.servers.reset(nil)
		resp, body := send(t, client, http.MethodGet, env.url+route, "")
		if resp.StatusCode != 200 || body != content {
			t.Fatalf("%s: status %d, body %q", name, resp.StatusCode, body)
		}
		if got := env.servers.recorded(); !slices.Equal(got, []string{"open a autosave/x.sav"}) {
			t.Errorf("calls = %q", got)
		}
		for header, want := range map[string]string{
			"Content-Type":           "application/octet-stream",
			"Content-Length":         strconv.Itoa(len(content)),
			"Cache-Control":          "no-store",
			"X-Content-Type-Options": "nosniff",
		} {
			if got := resp.Header.Get(header); got != want {
				t.Errorf("%s = %q, want %q", header, got, want)
			}
		}
		disposition, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
		if err != nil || disposition != "attachment" || params["filename"] != name {
			t.Errorf("Content-Disposition = %q (%v)", resp.Header.Get("Content-Disposition"), err)
		}
	}
	env.servers.meta.Name = "my world.sav"
	resp, body := send(t, client, http.MethodHead, env.url+route, "")
	if resp.StatusCode != 200 || body != "" || resp.ContentLength != int64(len(content)) {
		t.Errorf("HEAD: status %d, length %d, body %q", resp.StatusCode, resp.ContentLength, body)
	}
	if got := resp.Header.Get("Content-Disposition"); got != `attachment; filename="my world.sav"` {
		t.Errorf("Content-Disposition = %q", got)
	}

	// A file that grew meanwhile is cut at the announced size.
	env.servers.meta.SizeBytes = 4
	if _, body := send(t, client, http.MethodGet, env.url+route, ""); body != content[:4] {
		t.Errorf("grown file: body %q", body)
	}
	// One that shrunk must not look complete.
	env.servers.meta.SizeBytes = int64(len(content)) + 10
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, env.url+route, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := client.Do(req); err == nil {
		defer resp.Body.Close()
		if _, err := io.ReadAll(resp.Body); err == nil {
			t.Error("shrunk file: expected a truncated response")
		}
	}
}

// The real manager, so that api and server agree on requests and errors.
func TestSavesWithServerManager(t *testing.T) {
	t.Parallel()
	env, cfg := newManagerEnv(t)
	client := env.login(t)
	call := caller(t, client, env.url)

	view := decode[server.ServerView](t, call(http.MethodPost, "/api/v1/servers", `{"name":"One"}`, 201))
	base := "/api/v1/servers/" + view.ID
	dir := filepath.Join(cfg.DataDir, "servers", view.ID)
	upload := func(query string, status int, fields ...formField) string {
		t.Helper()
		resp, body := postForm(t, client, env.url+base+"/saves/upload"+query, fields...)
		if resp.StatusCode != status {
			t.Fatalf("upload%s: status %d, want %d, body %s", query, resp.StatusCode, status, body)
		}
		return body
	}
	list := func(want ...string) {
		t.Helper()
		got := []string{}
		for _, f := range decode[SaveListResponse](t, call(http.MethodGet, base+"/saves", "", 200)).Saves {
			got = append(got, f.Path)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("saves = %q, want %q", got, want)
		}
	}
	notFound := func(method, path, payload, message string) {
		t.Helper()
		got := errorOf(t, call(method, path, payload, 404))
		if got.Code != CodeNotFound || got.Message != message {
			t.Errorf("%s %s: error = %+v, want %q", method, path, got, message)
		}
	}

	list()
	const content = "OTTX\x00\x00\x00\x00first-YZ"
	body := upload("", 201, fileField("World.SAV", content))
	if got := decode[saves.SaveFile](t, body); got.Path != "World.sav" || got.Kind != saves.KindManual || got.SizeBytes != int64(len(content)) {
		t.Errorf("upload = %s", body)
	}
	upload("", 201, fileField("Europe.scn", content))
	if got := errorOf(t, upload("", 409, fileField("World.sav", content))); got.Code != CodeConflict {
		t.Errorf("error = %+v", got)
	}
	const replaced = "OTTX\x00\x00\x00\x00second YZ"
	upload("?overwrite=true", 201, fileField("World.sav", replaced))
	upload("", 201, textField("overwrite", "true"), fileField("World.sav", replaced))
	upload("", 400, fileField("bad.sav", "not a savegame"))
	upload("", 400, fileField("bad.cfg", content))
	upload("", 400, fileField(".hidden.sav", content))
	// Larger than a savegame may be, though within the body limit.
	tooLarge := io.MultiReader(strings.NewReader("OTTN\x00\x00\x00\x00"), io.LimitReader(zeros{}, testMaxUpload-7))
	if got := errorOf(t, upload("", 413, formField{name: "file", filename: "huge.sav", content: tooLarge})); got.Code != CodeTooLarge {
		t.Errorf("error = %+v", got)
	}
	resp, body := post(t, client, env.url+base+"/saves/upload", "multipart/form-data; boundary=b",
		strings.NewReader("--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"cut.sav\"\r\n\r\n"+content))
	expectError(t, resp, body, http.StatusBadRequest, CodeInvalidInput)
	list("World.sav", "scenario/Europe.scn")
	if entries, err := os.ReadDir(filepath.Join(dir, "save")); err != nil {
		t.Fatal(err)
	} else {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tmp") {
				t.Errorf("left behind: %s", e.Name())
			}
		}
	}

	resp, body = send(t, client, http.MethodGet, env.url+base+"/saves/download?path=World.sav", "")
	if resp.StatusCode != 200 || body != replaced || resp.Header.Get("Content-Disposition") != "attachment; filename=World.sav" {
		t.Errorf("download: status %d, disposition %q, body %q", resp.StatusCode, resp.Header.Get("Content-Disposition"), body)
	}
	if _, body = send(t, client, http.MethodGet, env.url+base+"/saves/download?path=scenario%2FEurope.scn", ""); body != content {
		t.Errorf("scenario = %q", body)
	}

	// The startup save follows renames and deletions.
	startup := func(want string) {
		t.Helper()
		if v := decode[server.ServerView](t, call(http.MethodGet, base, "", 200)); v.StartupSave != want {
			t.Errorf("startupSave = %q, want %q", v.StartupSave, want)
		}
	}
	call(http.MethodPatch, base, `{"startupSave":"World.sav"}`, 200)
	startup("World.sav")
	body = call(http.MethodPost, base+"/saves/rename", `{"path":"World.sav","newName":"New World"}`, 200)
	if got := decode[saves.SaveFile](t, body); got.Path != "New World.sav" {
		t.Errorf("rename = %s", body)
	}
	startup("New World.sav")
	upload("", 201, fileField("Other.sav", content))
	call(http.MethodPost, base+"/saves/rename", `{"path":"Other.sav","newName":"New World"}`, 409)
	call(http.MethodPost, base+"/saves/rename", `{"path":"Other.sav","newName":"../x"}`, 400)
	call(http.MethodPost, base+"/saves/rename", `{}`, 400)

	// Nothing is running.
	for _, c := range []struct{ path, payload string }{
		{"/saves/save-now", `{"name":"now"}`},
		{"/saves/load", `{"path":"Other.sav"}`},
	} {
		if got := errorOf(t, call(http.MethodPost, base+c.path, c.payload, 409)); got.Code != CodeServerNotRunning {
			t.Errorf("%s: error = %+v", c.path, got)
		}
	}
	call(http.MethodPost, base+"/saves/save-now", `{"name":""}`, 400)

	query := "?path=" + url.QueryEscape("New World.sav")
	call(http.MethodDelete, base+"/saves"+query, "", 204)
	startup("")
	list("Other.sav", "scenario/Europe.scn")

	const missing = "savegame not found"
	notFound(http.MethodDelete, base+"/saves"+query, "", missing)
	notFound(http.MethodGet, base+"/saves/download"+query, "", missing)
	notFound(http.MethodPost, base+"/saves/rename", `{"path":"gone.sav","newName":"x"}`, missing)
	notFound(http.MethodPost, base+"/saves/load", `{"path":"gone.sav"}`, missing)
	for _, path := range []string{"../secrets.cfg", "secrets.cfg", "save/Other.sav", "/etc/passwd"} {
		q := "?path=" + url.QueryEscape(path)
		call(http.MethodGet, base+"/saves/download"+q, "", 400)
		call(http.MethodDelete, base+"/saves"+q, "", 400)
	}

	const other = "/api/v1/servers/nope"
	notFound(http.MethodGet, other+"/saves", "", "server not found")
	notFound(http.MethodGet, other+"/saves/download?path=Other.sav", "", "server not found")
	notFound(http.MethodDelete, other+"/saves?path=Other.sav", "", "server not found")
	resp, body = postForm(t, client, env.url+other+"/saves/upload", fileField("a.sav", content))
	expectError(t, resp, body, http.StatusNotFound, CodeNotFound)
}
