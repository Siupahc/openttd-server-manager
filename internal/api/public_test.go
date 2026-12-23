package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"openttd-server-manager/internal/server"
)

// The public route is reachable without a session and shows what the service
// hands out, nothing else.
func TestPublicServerStatusRoute(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	env.servers.public = map[string]server.PublicServerStatus{
		"pub": {
			ID: "pub", Name: "Open", GamePort: 3979, PublicHost: "ottd.example.com", State: server.StateRunning,
			PlayerCount: 1, MaxClients: 8,
			Players:    []server.PublicPlayer{{Name: "amy", CompanyID: 0}},
			Companies:  []server.PublicCompany{{ID: 0, Name: "Amy Transport", VehiclesTotal: 2}},
			ServerTime: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		},
	}

	resp, body := do(t, http.MethodGet, env.url+"/api/v1/public/servers/pub")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, body %s", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	got := decode[server.PublicServerStatus](t, body)
	if got.ID != "pub" || got.PublicHost != "ottd.example.com" || len(got.Players) != 1 || got.Players[0].Name != "amy" || len(got.Companies) != 1 {
		t.Errorf("status = %+v", got)
	}

	// Not public and unknown servers are indistinguishable.
	resp, hidden := do(t, http.MethodGet, env.url+"/api/v1/public/servers/private")
	expectError(t, resp, hidden, http.StatusNotFound, CodeNotFound)
	resp, unknown := do(t, http.MethodGet, env.url+"/api/v1/public/servers/srv_000000000000")
	expectError(t, resp, unknown, http.StatusNotFound, CodeNotFound)
	if hidden != unknown {
		t.Errorf("hidden = %s, unknown = %s", hidden, unknown)
	}

	// Only reading is public.
	resp, body = send(t, http.DefaultClient, http.MethodDelete, env.url+"/api/v1/public/servers/pub", "")
	expectError(t, resp, body, http.StatusMethodNotAllowed, CodeMethodNotAllowed)
	if allow := resp.Header.Get("Allow"); allow != "GET, HEAD" {
		t.Errorf("Allow = %q", allow)
	}
	// The authenticated routes stay closed.
	resp, body = do(t, http.MethodGet, env.url+"/api/v1/servers/pub")
	expectError(t, resp, body, http.StatusUnauthorized, CodeUnauthorized)
}

// End to end with the real manager: the page is off until the owner enables it,
// and what it serves never contains addresses, ports, process details or secrets.
func TestPublicServerStatusEndToEnd(t *testing.T) {
	t.Parallel()
	env := newRealEnv(t, nil)
	client := env.login(t)
	anonymous := env.client(t)

	_, body := send(t, client, http.MethodPost, env.url+"/api/v1/servers", `{"name":"Lobby","description":"Welcome","serverPassword":"s3cret-join","rconPassword":"s3cret-rcon"}`)
	created := decode[server.ServerView](t, body)
	if created.PublicStatus || created.PublicHost != "" {
		t.Fatalf("new server is public: %+v", created)
	}
	publicURL := env.url + "/api/v1/public/servers/" + created.ID

	// Disabled: the same 404 as for an ID that does not exist.
	resp, disabled := send(t, anonymous, http.MethodGet, publicURL, "")
	expectError(t, resp, disabled, http.StatusNotFound, CodeNotFound)
	resp, unknown := send(t, anonymous, http.MethodGet, env.url+"/api/v1/public/servers/srv_000000000000", "")
	expectError(t, resp, unknown, http.StatusNotFound, CodeNotFound)
	if disabled != unknown {
		t.Errorf("disabled = %s, unknown = %s", disabled, unknown)
	}

	// Validation of the host.
	for _, host := range []string{"https://ottd.example.com", "ottd.example.com/x", "has space", "ottd.example.com:3979"} {
		payload, err := json.Marshal(map[string]any{"publicHost": host})
		if err != nil {
			t.Fatal(err)
		}
		resp, body := send(t, client, http.MethodPatch, env.url+"/api/v1/servers/"+created.ID, string(payload))
		expectError(t, resp, body, http.StatusBadRequest, CodeInvalidInput)
	}

	// Enable it and set the host.
	resp, body = send(t, client, http.MethodPatch, env.url+"/api/v1/servers/"+created.ID, `{"publicStatus":true,"publicHost":" ottd.example.com "}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch: status %d, body %s", resp.StatusCode, body)
	}
	if view := decode[server.ServerView](t, body); !view.PublicStatus || view.PublicHost != "ottd.example.com" {
		t.Errorf("patched view = %+v", view)
	}

	resp, body = send(t, anonymous, http.MethodGet, publicURL, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("public status: %d, body %s", resp.StatusCode, body)
	}
	status := decode[server.PublicServerStatus](t, body)
	if status.ID != created.ID || status.Name != "Lobby" || status.Description != "Welcome" || status.PublicHost != "ottd.example.com" ||
		status.GamePort != created.GamePort || !status.HasServerPassword || status.State != server.StateStopped ||
		status.Players == nil || status.Companies == nil {
		t.Errorf("status = %+v", status)
	}

	// The raw body carries nothing but the whitelisted fields.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"adminPort", "pid", "lastError", "exitCode", "pendingRestart", "startupSave", "config", "runtime",
		"adminConnected", "metrics", "createdAt", "updatedAt", "autoStart", "autoRestart"} {
		if _, ok := fields[key]; ok {
			t.Errorf("public status has the field %q", key)
		}
	}
	lower := strings.ToLower(body)
	for _, leak := range []string{"s3cret-join", "s3cret-rcon", "hostname", "adminport", "lastError", "secret", "rcon"} {
		if strings.Contains(lower, strings.ToLower(leak)) {
			t.Errorf("public status leaks %q: %s", leak, body)
		}
	}
	// ...which the authenticated view does carry.
	if _, full := send(t, client, http.MethodGet, env.url+"/api/v1/servers/"+created.ID, ""); !strings.Contains(full, `"runtime"`) {
		t.Errorf("full view lacks runtime: %s", full)
	}

	// Disable again.
	resp, body = send(t, client, http.MethodPatch, env.url+"/api/v1/servers/"+created.ID, `{"publicStatus":false}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch: status %d, body %s", resp.StatusCode, body)
	}
	resp, again := send(t, anonymous, http.MethodGet, publicURL, "")
	expectError(t, resp, again, http.StatusNotFound, CodeNotFound)
}
