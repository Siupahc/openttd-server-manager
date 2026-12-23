package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"openttd-server-manager/internal/openttd/settings"
	"openttd-server-manager/internal/server"
)

func TestConfigAndSavesRoutesRequireAuth(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/settings/catalog"},
		{http.MethodPatch, "/api/v1/servers/a"},
		{http.MethodGet, "/api/v1/servers/a/settings"},
		{http.MethodPatch, "/api/v1/servers/a/settings"},
		{http.MethodGet, "/api/v1/servers/a/config/openttd.cfg"},
		{http.MethodPut, "/api/v1/servers/a/config/openttd.cfg"},
		{http.MethodGet, "/api/v1/servers/a/saves"},
		{http.MethodDelete, "/api/v1/servers/a/saves?path=x.sav"},
		{http.MethodPost, "/api/v1/servers/a/saves/save-now"},
		{http.MethodPost, "/api/v1/servers/a/saves/upload"},
		{http.MethodGet, "/api/v1/servers/a/saves/download?path=x.sav"},
		{http.MethodPost, "/api/v1/servers/a/saves/rename"},
		{http.MethodPost, "/api/v1/servers/a/saves/load"},
	} {
		resp, body := do(t, route.method, env.url+route.path)
		expectError(t, resp, body, http.StatusUnauthorized, CodeUnauthorized)
	}
	if got := env.servers.recorded(); len(got) != 0 {
		t.Errorf("unauthenticated calls = %q", got)
	}
}

// routeCaller sends requests to a fake service and checks the calls they cause.
func routeCaller(t *testing.T, env *testEnv, client *http.Client) func(method, path, payload string, status int, calls ...string) string {
	return func(method, path, payload string, status int, calls ...string) string {
		t.Helper()
		env.servers.reset(nil)
		resp, body := send(t, client, method, env.url+path, payload)
		if resp.StatusCode != status {
			t.Errorf("%s %s: status %d, want %d, body %.500s", method, path, resp.StatusCode, status, body)
		}
		if got := env.servers.recorded(); !slices.Equal(got, calls) {
			t.Errorf("%s %s: calls %q, want %q", method, path, got, calls)
		}
		return strings.TrimSpace(body)
	}
}

func errorOf(t *testing.T, body string) ErrorBody {
	t.Helper()
	return decode[ErrorResponse](t, body).Error
}

func TestConfigRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	call := routeCaller(t, env, env.login(t))

	body := call(http.MethodPatch, "/api/v1/servers/a", `{"name":"New","autoStart":false,"startupSave":""}`, 200, "update a")
	if got := decode[server.ServerView](t, body); got.ID != "a" {
		t.Errorf("update = %s", body)
	}
	got := env.servers.updated
	if got.Name == nil || *got.Name != "New" || got.AutoStart == nil || *got.AutoStart ||
		got.StartupSave == nil || *got.StartupSave != "" || got.Description != nil || got.AutoRestart != nil {
		t.Errorf("update request = %+v", got)
	}
	call(http.MethodPatch, "/api/v1/servers/a", `{"name":1}`, 400)
	call(http.MethodPatch, "/api/v1/servers/a", "", 400)

	body = call(http.MethodGet, "/api/v1/settings/catalog", "", 200)
	if got := decode[SettingsCatalogResponse](t, body); len(got.Categories) == 0 || len(got.Catalog) == 0 {
		t.Errorf("settings catalog = %s", body)
	}

	for _, tc := range []struct {
		query string
		build settings.Build
	}{
		{"", settings.Newest(settings.FlavorVanilla)},
		{"?flavor=vanilla", settings.Newest(settings.FlavorVanilla)},
		{"?flavor=jgrpp", settings.Newest(settings.FlavorJGRPP)},
		{"?version=15.3", settings.BuildOf("15.3")},
		{"?version=16.0", settings.BuildOf("16.0")},
		{"?version=jgrpp-0.70.0", settings.BuildOf("jgrpp-0.70.0")},
		{"?version=jgrpp-nightly", settings.Newest(settings.FlavorJGRPP)},
		{"?version=", settings.Newest(settings.FlavorVanilla)},
	} {
		body := call(http.MethodGet, "/api/v1/settings/catalog"+tc.query, "", 200)
		got := decode[SettingsCatalogResponse](t, body)
		sameIDs := slices.EqualFunc(got.Catalog, settings.CatalogFor(tc.build), func(a, b settings.SettingDef) bool { return a.ID == b.ID })
		if got.Flavor != tc.build.Flavor() || got.Version != tc.build.Version() || !sameIDs ||
			len(got.Categories) != len(settings.CategoriesFor(tc.build)) {
			t.Errorf("catalog%s: %s %q, %d categories, %d settings", tc.query, got.Flavor, got.Version, len(got.Categories), len(got.Catalog))
		}
	}
	for _, query := range []string{"?flavor=openttd", "?flavor=JGRPP", "?flavor=jgrpp,vanilla", "?flavor=%20"} {
		body := call(http.MethodGet, "/api/v1/settings/catalog"+query, "", 400)
		if got := errorOf(t, body); got.Code != CodeInvalidInput || got.Message != "flavor must be vanilla or jgrpp" {
			t.Errorf("catalog%s: error = %+v", query, got)
		}
	}

	body = call(http.MethodGet, "/api/v1/servers/a/settings", "", 200, "settings a")
	if got := decode[server.SettingsResponse](t, body); got.Values["network.max_clients"] != float64(25) {
		t.Errorf("settings = %s", body)
	}

	// Numbers arrive exactly, even beyond the precision of a float64.
	call(http.MethodPatch, "/api/v1/servers/a/settings",
		`{"values":{"big":9007199254740993,"flag":true,"text":"x","fraction":1.5}}`, 200, "patch a")
	patch := env.servers.patch
	if patch["big"] != json.Number("9007199254740993") || patch["fraction"] != json.Number("1.5") ||
		patch["flag"] != true || patch["text"] != "x" {
		t.Errorf("patch = %#v", patch)
	}
	call(http.MethodPatch, "/api/v1/servers/a/settings", `{"values":{}}`, 200, "patch a")
	for _, payload := range []string{`{}`, `{"values":null}`, `null`} {
		body := call(http.MethodPatch, "/api/v1/servers/a/settings", payload, 400)
		if got := errorOf(t, body); got.Code != CodeInvalidInput || got.Message != "field values is required" {
			t.Errorf("%s: error = %+v", payload, got)
		}
	}
	call(http.MethodPatch, "/api/v1/servers/a/settings", `{"values":[]}`, 400)
	call(http.MethodPatch, "/api/v1/servers/a/settings", `{"values":{}} {}`, 400)
	call(http.MethodPatch, "/api/v1/servers/a/settings",
		`{"values":{"x":"`+strings.Repeat("a", maxBodyBytes)+`"}}`, 413)

	body = call(http.MethodGet, "/api/v1/servers/a/config/private.cfg", "", 200, "raw a private.cfg")
	if got := decode[server.RawConfigResponse](t, body); got.File != "private.cfg" || got.Content != "[version]\n" {
		t.Errorf("raw = %s", body)
	}

	call(http.MethodPut, "/api/v1/servers/a/config/openttd.cfg", `{"content":""}`, 200, "put a openttd.cfg")
	// Far beyond the limit of other bodies.
	large := strings.Repeat("; comment\n", 20_000)
	encoded, err := json.Marshal(PutRawConfigRequest{Content: &large})
	if err != nil {
		t.Fatal(err)
	}
	call(http.MethodPut, "/api/v1/servers/a/config/openttd.cfg", string(encoded), 200, "put a openttd.cfg")
	if env.servers.content != large {
		t.Errorf("content has %d bytes, want %d", len(env.servers.content), len(large))
	}
	for _, payload := range []string{`{}`, `{"content":null}`} {
		body := call(http.MethodPut, "/api/v1/servers/a/config/openttd.cfg", payload, 400)
		if got := errorOf(t, body); got.Code != CodeInvalidInput || got.Message != "field content is required" {
			t.Errorf("%s: error = %+v", payload, got)
		}
	}
	call(http.MethodPut, "/api/v1/servers/a/config/openttd.cfg", `{"content":1}`, 400)
	body = call(http.MethodPut, "/api/v1/servers/a/config/openttd.cfg",
		`{"content":"`+strings.Repeat("a", maxRawConfigBodyBytes)+`"}`, 413)
	if got := errorOf(t, body); got.Code != CodeTooLarge {
		t.Errorf("error = %+v", got)
	}
}

// The real manager, so that api and server agree on requests and errors.
func TestConfigWithServerManager(t *testing.T) {
	t.Parallel()
	env, cfg := newManagerEnv(t)
	call := caller(t, env.login(t), env.url)

	view := decode[server.ServerView](t, call(http.MethodPost, "/api/v1/servers", `{"name":"One"}`, 201))
	base := "/api/v1/servers/" + view.ID

	got := decode[server.SettingsResponse](t, call(http.MethodGet, base+"/settings", "", 200))
	if len(got.Catalog) == 0 || len(got.Categories) == 0 || got.Values["network.server_name"] != "One" ||
		got.SecretsSet["network.server_password"] || got.PendingRestart == nil {
		t.Errorf("settings = %+v", got)
	}

	body := call(http.MethodPatch, base+"/settings",
		`{"values":{"network.max_clients":42,"network.server_name":"Renamed","network.server_password":"s3cret-join"}}`, 200)
	result := decode[server.PatchSettingsResult](t, body)
	if result.Settings.Values["network.max_clients"] != float64(42) || result.Server.Name != "Renamed" ||
		result.Server.Config.MaxClients != 42 || !result.Settings.SecretsSet["network.server_password"] ||
		result.AppliedLive == nil || result.PendingRestart == nil {
		t.Errorf("patch = %+v", result)
	}
	if strings.Contains(body, "s3cret") {
		t.Error("patch response leaks a password")
	}
	for _, payload := range []string{
		`{"values":{"network.max_clients":42.5}}`,
		`{"values":{"network.max_clients":9007199254740993}}`,
		`{"values":{"network.max_clients":1e400}}`,
		`{"values":{"network.max_clients":"42"}}`,
		`{"values":{"network.server_name":5}}`,
		`{"values":{"network.admin_password":"x"}}`,
	} {
		if got := errorOf(t, call(http.MethodPatch, base+"/settings", payload, 400)); got.Code != CodeInvalidInput {
			t.Errorf("%s: error = %+v", payload, got)
		}
	}

	body = call(http.MethodPatch, base, `{"name":"Meta","description":"About","autoStart":true,"loadLatestAutosave":true}`, 200)
	if v := decode[server.ServerView](t, body); v.Name != "Meta" || v.Description != "About" || !v.AutoStart || !v.LoadLatestAutosave {
		t.Errorf("update = %+v", v)
	}
	// A bad reference in the body is not a missing resource.
	call(http.MethodPatch, base, `{"startupSave":"missing.sav"}`, 400)
	call(http.MethodPatch, base, `{"name":" "}`, 400)

	raw := map[string]string{}
	for _, file := range []string{"openttd.cfg", "private.cfg"} {
		response := decode[server.RawConfigResponse](t, call(http.MethodGet, base+"/config/"+file, "", 200))
		if string(response.File) != file || response.Content == "" || strings.Contains(response.Content, "s3cret") {
			t.Fatalf("%s = %+v", file, response)
		}
		raw[file] = response.Content
	}
	if !strings.Contains(raw["private.cfg"], "Meta") {
		t.Errorf("private.cfg = %s", raw["private.cfg"])
	}

	secrets, err := os.ReadFile(filepath.Join(cfg.DataDir, "servers", view.ID, "secrets.cfg"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"secrets.cfg", "other.cfg", "..%2fsecrets.cfg", "OPENTTD.CFG"} {
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			payload := ""
			if method == http.MethodPut {
				payload = `{"content":""}`
			}
			body := call(method, base+"/config/"+file, payload, 403)
			if got := errorOf(t, body); got.Code != CodeForbidden || strings.Contains(body, "s3cret") {
				t.Errorf("%s %s = %s", method, file, body)
			}
		}
	}
	if after, err := os.ReadFile(filepath.Join(cfg.DataDir, "servers", view.ID, "secrets.cfg")); err != nil || string(after) != string(secrets) {
		t.Errorf("secrets.cfg changed: %v", err)
	}

	put := func(file, content string, status int) string {
		t.Helper()
		encoded, err := json.Marshal(PutRawConfigRequest{Content: &content})
		if err != nil {
			t.Fatal(err)
		}
		return call(http.MethodPut, base+"/config/"+file, string(encoded), status)
	}
	// About 200 KiB of valid INI.
	var large strings.Builder
	large.WriteString(raw["openttd.cfg"] + "\n[padding]\n")
	for i := range 4000 {
		fmt.Fprintf(&large, "key%d = %q\n", i, strings.Repeat("x", 40))
	}
	put("openttd.cfg", large.String(), 200)
	if got := decode[server.RawConfigResponse](t, call(http.MethodGet, base+"/config/openttd.cfg", "", 200)); got.Content != large.String() {
		t.Errorf("openttd.cfg has %d bytes, want %d", len(got.Content), large.Len())
	}
	put("private.cfg", strings.Replace(raw["private.cfg"], "Meta", "By hand", 1), 200)
	if v := decode[server.ServerView](t, call(http.MethodGet, base, "", 200)); v.Name != "By hand" {
		t.Errorf("name = %q", v.Name)
	}
	put("openttd.cfg", "[network]\n", 400)
	put("openttd.cfg", raw["openttd.cfg"]+"\n[x]\nrcon_password = s3cret\n", 403)
	// Fits the body limit but not that of a configuration file.
	put("openttd.cfg", raw["openttd.cfg"]+strings.Repeat("; comment\n", 60_000), 400)
	put("openttd.cfg", strings.Repeat("; comment\n", 120_000), 413)

	for _, path := range []string{"/settings", "/config/openttd.cfg", "/config/secrets.cfg"} {
		if got := errorOf(t, call(http.MethodGet, "/api/v1/servers/nope"+path, "", 404)); got.Message != "server not found" {
			t.Errorf("%s: error = %+v", path, got)
		}
	}
}
