package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"openttd-server-manager/internal/backup"
	"openttd-server-manager/internal/newgrf"
	"openttd-server-manager/internal/server"
)

func (f *fakeServers) ListLibraryNewGRFs() ([]server.LibraryNewGRF, error) {
	return nil, f.record("newgrfs")
}

func (f *fakeServers) UploadNewGRF(_ context.Context, filename string, r io.Reader, overwrite bool) ([]newgrf.Item, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	f.upload = data
	return []newgrf.Item{{Filename: filename}}, f.record("upload-newgrf %s %v", filename, overwrite)
}

func (f *fakeServers) DeleteNewGRF(_ context.Context, filename string, force bool) error {
	return f.record("delete-newgrf %s %v", filename, force)
}

func (f *fakeServers) GetServerNewGRFs(id string) ([]server.ServerNewGRFEntry, error) {
	return nil, f.record("server-newgrfs %s", id)
}

func (f *fakeServers) SetServerNewGRFs(_ context.Context, id string, inputs []server.ServerNewGRFInput) ([]server.ServerNewGRFEntry, server.ServerView, error) {
	return nil, server.ServerView{ID: id}, f.record("set-newgrfs %s %v", id, inputs)
}

func TestNewGRFRoutesRequireAuthAndMethods(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	expectRoutesRequireAuth(t, env, client, []route{
		{http.MethodGet, "/api/v1/newgrfs"},
		{http.MethodPost, "/api/v1/newgrfs/upload"},
		{http.MethodDelete, "/api/v1/newgrfs?filename=a.grf"},
		{http.MethodGet, "/api/v1/servers/a/newgrfs"},
		{http.MethodPut, "/api/v1/servers/a/newgrfs"},
	})
}

func TestNewGRFRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	call := routeCaller(t, env, client)
	expect := func(got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("body = %s, want %s", got, want)
		}
	}

	expect(call(http.MethodGet, "/api/v1/newgrfs", "", 200, "newgrfs"), `{"items":[]}`)
	call(http.MethodDelete, "/api/v1/newgrfs?filename=a.grf", "", 204, "delete-newgrf a.grf false")
	call(http.MethodDelete, "/api/v1/newgrfs?filename=a.grf&force=true", "", 204, "delete-newgrf a.grf true")
	call(http.MethodDelete, "/api/v1/newgrfs", "", 400)

	env.servers.reset(nil)
	resp, body := postForm(t, client, env.url+"/api/v1/newgrfs/upload?overwrite=true", fileField("a.grf", "content"))
	if resp.StatusCode != http.StatusCreated || !strings.Contains(body, `"items":[{`) || string(env.servers.upload) != "content" {
		t.Errorf("upload = %d %s", resp.StatusCode, body)
	}
	if got := env.servers.recorded(); !slices.Equal(got, []string{"upload-newgrf a.grf true"}) {
		t.Errorf("calls = %q", got)
	}
	resp, body = postForm(t, client, env.url+"/api/v1/newgrfs/upload", textField("other", "x"))
	expectError(t, resp, body, http.StatusBadRequest, CodeInvalidInput)
	resp, body = postForm(t, client, env.url+"/api/v1/newgrfs/upload",
		formField{name: "file", filename: "big.grf", content: io.LimitReader(zeros{}, maxNewGRFBodyBytes+1)})
	expectError(t, resp, body, http.StatusRequestEntityTooLarge, CodeTooLarge)
	call(http.MethodPost, "/api/v1/newgrfs/upload", `{}`, 400)

	expect(call(http.MethodGet, "/api/v1/servers/a/newgrfs", "", 200, "server-newgrfs a"), `{"entries":[]}`)
	body = call(http.MethodPut, "/api/v1/servers/a/newgrfs", `{"entries":[{"grfid":"g","md5":"m","params":[4294967295]}]}`,
		200, "set-newgrfs a [{g m [4294967295]}]")
	if !strings.HasPrefix(body, `{"entries":[],"server":{"id":"a"`) {
		t.Errorf("set = %s", body)
	}
	for _, bad := range []string{"", `{}`, `{"entries":null}`, `{"entries":[{"params":[-1]}]}`, `{"entries":[{"params":[4294967296]}]}`} {
		call(http.MethodPut, "/api/v1/servers/a/newgrfs", bad, 400)
	}

	for _, tc := range []struct {
		err     error
		status  int
		message string
	}{
		{fmt.Errorf("%w: %w", server.ErrNotFound, backup.ErrNotFound), 404, "backup not found"},
		{fmt.Errorf("%w: %w", server.ErrNotFound, newgrf.ErrNotFound), 404, "newgrf not found"},
		{server.ErrConflict, 409, "conflict"},
		{server.ErrTooLarge, 413, "too large"},
		{errors.New("disk on fire"), 500, "internal server error"},
	} {
		env.servers.reset(tc.err)
		resp, body := send(t, client, http.MethodDelete, env.url+"/api/v1/newgrfs?filename=a.grf", "")
		if got := errorOf(t, body); resp.StatusCode != tc.status || got.Message != tc.message {
			t.Errorf("%v: %d %+v", tc.err, resp.StatusCode, got)
		}
	}
}

// minimalGRF is a NewGRF in container version 1.
func minimalGRF() string {
	var b bytes.Buffer
	for _, sprite := range [][]byte{binary.LittleEndian.AppendUint32(nil, 1), []byte("\x08\x08AB\x01\x02Set\x00\x00")} {
		b.Write(binary.LittleEndian.AppendUint16(nil, uint16(len(sprite))))
		b.WriteByte(0xFF)
		b.Write(sprite)
	}
	b.Write(make([]byte, 6))
	return b.String()
}

func TestNewGRFsWithRealServices(t *testing.T) {
	t.Parallel()
	env := newRealEnv(t, nil)
	client := env.login(t)
	call := caller(t, client, env.url)
	view := decode[server.ServerView](t, call(http.MethodPost, "/api/v1/servers", `{"name":"One"}`, 201))
	base := "/api/v1/servers/" + view.ID

	// Upload, activate, protect and remove.
	resp, body := postForm(t, client, env.url+"/api/v1/newgrfs/upload", fileField("set.grf", minimalGRF()))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload = %d %s", resp.StatusCode, body)
	}
	item := decode[NewGRFUploadResponse](t, body).Items[0]
	resp, body = postForm(t, client, env.url+"/api/v1/newgrfs/upload", fileField("set.grf", minimalGRF()))
	expectError(t, resp, body, http.StatusConflict, CodeConflict)
	resp, body = postForm(t, client, env.url+"/api/v1/newgrfs/upload", fileField("bad.grf", "nonsense"))
	expectError(t, resp, body, http.StatusBadRequest, CodeInvalidInput)

	payload := fmt.Sprintf(`{"entries":[{"grfid":%q,"md5":%q,"params":[7]}]}`, item.GRFID, item.MD5)
	body = call(http.MethodPut, base+"/newgrfs", payload, 200)
	for _, got := range []string{body, call(http.MethodGet, base+"/newgrfs", "", 200)} {
		for _, field := range []string{`"params":[7]`, `"name":"Set"`, `"inLibrary":true`, `"filename":"set.grf"`} {
			if !strings.Contains(got, field) {
				t.Errorf("%s lacks %s", got, field)
			}
		}
	}
	call(http.MethodPut, base+"/newgrfs", `{"entries":[{"grfid":"zz","md5":"zz"}]}`, 400)
	call(http.MethodPut, base+"/newgrfs", strings.Replace(payload, item.GRFID, "00000000", 1), 404)
	if body = call(http.MethodGet, "/api/v1/newgrfs", "", 200); !strings.Contains(body, `"usedBy":[{"id":"`+view.ID+`","name":"One"}]`) {
		t.Errorf("library = %s", body)
	}
	call(http.MethodDelete, "/api/v1/newgrfs?filename=set.grf", "", 409)
	call(http.MethodDelete, "/api/v1/newgrfs?filename=set.grf&force=true", "", 204)
	call(http.MethodDelete, "/api/v1/newgrfs?filename=set.grf", "", 409) // still configured
	call(http.MethodDelete, "/api/v1/newgrfs?filename=set.grf&force=true", "", 404)
}
