package api

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/config"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/server"
	"openttd-server-manager/internal/stats"
)

var communityRoutes = []struct{ method, path string }{
	{http.MethodPost, "/api/v1/servers/a/players/2/kick"},
	{http.MethodPost, "/api/v1/servers/a/players/2/ban"},
	{http.MethodPost, "/api/v1/servers/a/players/2/move"},
	{http.MethodGet, "/api/v1/servers/a/bans"},
	{http.MethodPost, "/api/v1/servers/a/bans"},
	{http.MethodDelete, "/api/v1/servers/a/bans?ip=192.0.2.1"},
	{http.MethodGet, "/api/v1/servers/a/economy"},
	{http.MethodGet, "/api/v1/servers/a/build-activity"},
	{http.MethodPost, "/api/v1/servers/a/companies/0/reset"},
	{http.MethodPost, "/api/v1/servers/a/companies/0/evict"},
	{http.MethodGet, "/api/v1/servers/a/chat"},
	{http.MethodPost, "/api/v1/servers/a/chat"},
	{http.MethodGet, "/api/v1/activity"},
	{http.MethodGet, "/api/v1/servers/a/activity"},
}

func TestCommunityRoutesRequireAuth(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	env.login(t) // an account exists, but these requests carry no session
	for _, route := range communityRoutes {
		resp, body := do(t, route.method, env.url+route.path)
		expectError(t, resp, body, http.StatusUnauthorized, CodeUnauthorized)
	}
	if got := env.servers.recorded(); len(got) != 0 {
		t.Errorf("unauthenticated calls = %q", got)
	}
}

func TestCommunityMethodNotAllowed(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	for path, allow := range map[string]string{
		"/api/v1/servers/a/players/2/kick":    "POST",
		"/api/v1/servers/a/players/2/ban":     "POST",
		"/api/v1/servers/a/players/2/move":    "POST",
		"/api/v1/servers/a/bans":              "GET, HEAD, POST, DELETE",
		"/api/v1/servers/a/economy":           "GET, HEAD",
		"/api/v1/servers/a/build-activity":    "GET, HEAD",
		"/api/v1/servers/a/companies/0/reset": "POST",
		"/api/v1/servers/a/companies/0/evict": "POST",
		"/api/v1/servers/a/chat":              "GET, HEAD, POST",
		"/api/v1/activity":                    "GET, HEAD",
		"/api/v1/servers/a/activity":          "GET, HEAD",
	} {
		resp, body := do(t, http.MethodPut, env.url+path)
		expectError(t, resp, body, http.StatusMethodNotAllowed, CodeMethodNotAllowed)
		if got := resp.Header.Get("Allow"); got != allow {
			t.Errorf("%s: Allow = %q, want %q", path, got, allow)
		}
	}
}

func TestPlayerRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	call := routeCaller(t, env, env.login(t))
	const base = "/api/v1/servers/a/players/"

	// The reason, and with it the whole body, is optional.
	for _, payload := range []string{"", " \r\n\t", "{}", `{"reason":""}`} {
		if got := call(http.MethodPost, base+"7/kick", payload, 204, `kick a 7 ""`); got != "" {
			t.Errorf("kick = %q", got)
		}
		if got := call(http.MethodPost, base+"7/ban", payload, 200, `ban a 7 ""`); got != `{"bannedIp":""}` {
			t.Errorf("ban = %s", got)
		}
	}
	env.servers.bannedIP = "192.0.2.55"
	call(http.MethodPost, base+"4294967295/kick", `{"reason":"too rude"}`, 204, `kick a 4294967295 "too rude"`)
	if got := call(http.MethodPost, base+"7/ban", ` {"reason":"grief"} `, 200, `ban a 7 "grief"`); got != `{"bannedIp":"192.0.2.55"}` {
		t.Errorf("ban = %s", got)
	}
	for _, action := range []string{"kick", "ban"} {
		for _, payload := range []string{"x", "null", "[]", `"reason"`, "5", "{", `{"reason":5}`, `{} {}`, `{}x`} {
			body := call(http.MethodPost, base+"7/"+action, payload, 400)
			if got := errorOf(t, body).Code; got != CodeInvalidInput {
				t.Errorf("%s %q: code = %s", action, payload, got)
			}
		}
		call(http.MethodPost, base+"7/"+action, `{"reason":"`+strings.Repeat("x", maxBodyBytes)+`"}`, 413)
	}

	call(http.MethodPost, base+"7/move", `{"companyId":0}`, 204, "move a 7 0")
	call(http.MethodPost, base+"7/move", `{"companyId":255}`, 204, "move a 7 255")
	for _, payload := range []string{"", "{}", "null", `{"companyId":null}`, `{"companyId":-1}`, `{"companyId":256}`,
		`{"companyId":1.5}`, `{"companyId":"1"}`} {
		body := call(http.MethodPost, base+"7/move", payload, 400)
		if got := errorOf(t, body).Code; got != CodeInvalidInput {
			t.Errorf("move %q: code = %s", payload, got)
		}
	}

	for _, id := range []string{"x", "-1", "1.5", "4294967296", "%20"} {
		for action, payload := range map[string]string{"kick": "", "ban": "", "move": `{"companyId":0}`} {
			body := call(http.MethodPost, base+id+"/"+action, payload, 400)
			if got := errorOf(t, body); got.Code != CodeInvalidInput || !strings.Contains(got.Message, "clientId") {
				t.Errorf("%s %s: error = %+v", id, action, got)
			}
		}
	}
}

func TestBanRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	call := routeCaller(t, env, env.login(t))
	const base = "/api/v1/servers/a/bans"
	const add = `{"ip":"192.0.2.0/24","reason":"spam"}`

	// Empty lists are arrays, never null.
	for _, got := range []string{
		call(http.MethodGet, base, "", 200, "bans a"),
		call(http.MethodPost, base, add, 201, `ban-ip a 192.0.2.0/24 "spam"`),
		call(http.MethodDelete, base+"?ip=192.0.2.1", "", 200, "unban a 192.0.2.1"),
	} {
		if got != `{"bans":[]}` {
			t.Errorf("bans = %s", got)
		}
	}
	env.servers.bans = []string{"192.0.2.9"}
	for _, got := range []string{
		call(http.MethodGet, base, "", 200, "bans a"),
		call(http.MethodPost, base, `{"ip":"192.0.2.9"}`, 201, `ban-ip a 192.0.2.9 ""`),
		call(http.MethodDelete, base+"?ip=192.0.2.0%2F24", "", 200, "unban a 192.0.2.0/24"),
	} {
		if got != `{"bans":["192.0.2.9"]}` {
			t.Errorf("bans = %s", got)
		}
	}
	call(http.MethodPost, base, "", 400)
	call(http.MethodPost, base, "x", 400)
	call(http.MethodPost, base, `{"ip":1}`, 400)
	for _, query := range []string{"", "?ip=", "?address=192.0.2.1"} {
		body := call(http.MethodDelete, base+query, "", 400)
		if got := errorOf(t, body); got.Code != CodeInvalidInput || got.Message != "query parameter ip is required" {
			t.Errorf("%q: error = %+v", query, got)
		}
	}
}

func TestCompanyAndChatRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	call := routeCaller(t, env, env.login(t))
	const base = "/api/v1/servers/a"

	if got := call(http.MethodGet, base+"/economy", "", 200, "economy a 0"); got != `{"companies":[],"gameId":0,"currentGameId":0,"games":[],"history":[]}` {
		t.Errorf("economy = %s", got)
	}
	env.servers.economy = server.EconomyResponse{
		Companies: []server.Company{{ID: 1, Name: "Acme"}},
		History:   []stats.Snapshot{{GameDate: "1950-01-01", Companies: []stats.EconomyPoint{}}},
	}
	got := decode[server.EconomyResponse](t, call(http.MethodGet, base+"/economy", "", 200, "economy a 0"))
	if len(got.Companies) != 1 || got.Companies[0].Name != "Acme" || len(got.History) != 1 {
		t.Errorf("economy = %+v", got)
	}

	call(http.MethodGet, base+"/economy?game=12", "", 200, "economy a 12")
	for _, game := range []string{"x", "0", "-1", "1.5"} {
		call(http.MethodGet, base+"/economy?game="+game, "", 400)
	}
	if got := call(http.MethodGet, base+"/build-activity", "", 200, `build-activity a ""`); !strings.Contains(got, `"players":[],"buckets":[]`) {
		t.Errorf("build activity = %s", got)
	}
	call(http.MethodGet, base+"/build-activity?range=7d", "", 200, `build-activity a "7d"`)

	call(http.MethodPost, base+"/companies/0/reset", "", 204, "reset a 0")
	call(http.MethodPost, base+"/companies/255/reset", "", 204, "reset a 255")
	// The body is optional, and force defaults to false.
	for _, payload := range []string{" \r\n\t", "{}", `{"force":false}`} {
		call(http.MethodPost, base+"/companies/3/reset", payload, 204, "reset a 3")
	}
	call(http.MethodPost, base+"/companies/3/reset", `{"force":true}`, 204, "reset a 3 force")
	call(http.MethodPost, base+"/companies/3/reset", ` {"force":true} `, 204, "reset a 3 force")
	for _, payload := range []string{"x", "null", "[]", "true", "{", `{"force":"yes"}`, `{"force":1}`, `{} {}`} {
		body := call(http.MethodPost, base+"/companies/3/reset", payload, 400)
		if got := errorOf(t, body).Code; got != CodeInvalidInput {
			t.Errorf("reset %q: code = %s", payload, got)
		}
	}
	for _, id := range []string{"x", "-1", "256"} {
		body := call(http.MethodPost, base+"/companies/"+id+"/reset", "", 400)
		if got := errorOf(t, body); got.Code != CodeInvalidInput || !strings.Contains(got.Message, "companyId") {
			t.Errorf("%s: error = %+v", id, got)
		}
		body = call(http.MethodPost, base+"/companies/"+id+"/evict", "", 400)
		if got := errorOf(t, body); got.Code != CodeInvalidInput || !strings.Contains(got.Message, "companyId") {
			t.Errorf("evict %s: error = %+v", id, got)
		}
	}

	// Evicting answers with the number of players moved, even none.
	if got := call(http.MethodPost, base+"/companies/2/evict", "", 200, "evict a 2"); got != `{"moved":0}` {
		t.Errorf("evict = %s", got)
	}
	env.servers.evicted = 3
	if got := call(http.MethodPost, base+"/companies/14/evict", "", 200, "evict a 14"); got != `{"moved":3}` {
		t.Errorf("evict = %s", got)
	}
	env.servers.evicted = 0

	if got := call(http.MethodGet, base+"/chat", "", 200, "chat-history a"); got != `{"messages":[]}` {
		t.Errorf("chat = %s", got)
	}
	env.servers.chat = []server.ChatMessage{{ID: 4, Message: "hello"}}
	history := decode[ChatHistoryResponse](t, call(http.MethodGet, base+"/chat", "", 200, "chat-history a"))
	if len(history.Messages) != 1 || history.Messages[0].Message != "hello" {
		t.Errorf("chat = %+v", history)
	}
	body := call(http.MethodPost, base+"/chat", `{"scope":"company","targetId":3,"message":"hi"}`, 201, "chat a hi")
	if got := decode[server.ChatMessage](t, body); got.Message != "hi" || got.SenderName != testUser {
		t.Errorf("sent = %s", body)
	}
	if want := (server.SendChatRequest{Scope: "company", TargetID: 3, Message: "hi"}); env.servers.sent != want {
		t.Errorf("request = %+v", env.servers.sent)
	}
	call(http.MethodPost, base+"/chat", "", 400)
	call(http.MethodPost, base+"/chat", `{"targetId":-1,"message":"hi"}`, 400)
}

func TestActivityRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	call := routeCaller(t, env, env.login(t))
	for path, server := range map[string]string{"/api/v1/activity": "", "/api/v1/servers/a/activity": "a"} {
		env.servers.activity = nil
		want := fmt.Sprintf(`activity %q "" 0 0`, server)
		if got := call(http.MethodGet, path, "", 200, want); got != `{"entries":[]}` {
			t.Errorf("%s = %s", path, got)
		}
		env.servers.activity = []activity.Entry{{ID: 3, Actor: "admin"}}
		want = fmt.Sprintf(`activity %q "player." 9223372036854775807 25`, server)
		body := call(http.MethodGet, path+"?action=player.&beforeId=9223372036854775807&limit=25", "", 200, want)
		if got := decode[ActivityResponse](t, body); len(got.Entries) != 1 || got.Entries[0].ID != 3 {
			t.Errorf("%s = %s", path, body)
		}
		// The query cannot pick another server.
		call(http.MethodGet, path+"?serverId=b", "", 200, fmt.Sprintf(`activity %q "" 0 0`, server))

		for _, name := range []string{"beforeId", "limit"} {
			for _, value := range []string{"", "0", "-1", "x", "1.5", "99999999999999999999"} {
				body := call(http.MethodGet, path+"?"+name+"="+url.QueryEscape(value), "", 400)
				if got := errorOf(t, body); got.Code != CodeInvalidInput ||
					got.Message != "query parameter "+name+" must be a positive integer" {
					t.Errorf("%s %s=%q: error = %+v", path, name, value, got)
				}
			}
		}
	}
}

// Every protected request runs with the user of its session as the actor, also
// where the operation outlives the request.
func TestRequestsAreAttributedToTheUser(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	actors := make(chan string, 1)
	env.servers.onContext = func(ctx context.Context) { actors <- server.ActorFromContext(ctx) }
	for _, route := range []struct{ method, path, payload string }{
		{http.MethodPost, "/api/v1/servers/a/start", ""},
		{http.MethodPost, "/api/v1/servers/a/stop", ""},
		{http.MethodPost, "/api/v1/servers/a/restart", ""},
		{http.MethodPost, "/api/v1/servers/a/pause", ""},
		{http.MethodPost, "/api/v1/servers/a/unpause", ""},
		{http.MethodDelete, "/api/v1/servers/a", ""},
		{http.MethodPost, "/api/v1/servers/a/players/2/kick", ""},
		{http.MethodPost, "/api/v1/servers/a/chat", `{"message":"hi"}`},
	} {
		send(t, client, route.method, env.url+route.path, route.payload)
		select {
		case actor := <-actors:
			if actor != testUser {
				t.Errorf("%s %s: actor = %q", route.method, route.path, actor)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s %s: not called", route.method, route.path)
		}
	}
}

// runFakeDedicated stands in for an OpenTTD dedicated server: it runs until told
// to quit on its console.
func runFakeDedicated() {
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		if scanner.Text() == "quit" {
			os.Exit(0)
		}
	}
	time.Sleep(time.Minute)
	os.Exit(1)
}

// stubAdmin stands in for the admin port of a game with one company and one
// player.
type stubAdmin struct {
	mu     sync.Mutex
	events chan admin.Event
	closed bool
}

func newStubAdmin() *stubAdmin {
	welcome := admin.WelcomeInfo{ServerName: "fake", Version: "15.3", Dedicated: true}
	a := &stubAdmin{events: make(chan admin.Event, 16)}
	a.events <- admin.WelcomeEvent{WelcomeInfo: welcome}
	a.events <- admin.ClientInfoEvent{ClientID: 5, Name: "Bob", Hostname: "192.0.2.55", CompanyID: 0}
	a.events <- admin.CompanyInfoEvent{CompanyID: 0, Name: "Acme"}
	return a
}

func (a *stubAdmin) Welcome() admin.WelcomeInfo { return admin.WelcomeInfo{Version: "15.3"} }
func (a *stubAdmin) Events() <-chan admin.Event { return a.events }
func (a *stubAdmin) Subscribe(context.Context, admin.UpdateType, admin.UpdateFrequency) error {
	return nil
}
func (a *stubAdmin) Poll(context.Context, admin.UpdateType, uint32) error { return nil }
func (a *stubAdmin) Ping(context.Context, uint32) error                   { return nil }
func (a *stubAdmin) SendChat(context.Context, admin.NetworkAction, admin.DestType, uint32, string) error {
	return nil
}

// Rcon answers as the OpenTTD 15.3 console does.
func (a *stubAdmin) Rcon(_ context.Context, command string) ([]admin.RconLine, error) {
	var answer string
	switch {
	case command == "banlist":
		answer = "Banlist:"
	case strings.HasPrefix(command, "kick 99"):
		answer = "Invalid client-id."
	case strings.HasPrefix(command, "reset_company 9"):
		answer = "Company does not exist."
	case strings.HasPrefix(command, "move 5 10"):
		answer = "Company does not exist. Company-id must be between 1 and 15."
	default:
		return nil, nil
	}
	return []admin.RconLine{{Output: answer}}, nil
}

func (a *stubAdmin) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.closed {
		a.closed = true
		a.events <- admin.DisconnectEvent{Err: admin.ErrClosed}
		close(a.events)
	}
	return nil
}

// newCommunityEnv serves the API on top of the real manager and activity log.
// Started servers run the test binary and get a stubAdmin.
func newCommunityEnv(t *testing.T) *testEnv {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeOpenTTDEnv, "dedicated") // inherited by the fake
	cfg := testConfig()
	cfg.DataDir = t.TempDir()
	cfg.OpenTTDBin = self
	return newTestEnv(t, testOptions{cfg: &cfg, servers: func(cfg config.Config, conn *sql.DB, bus *events.Bus) ServerService {
		logger := newTextLogger(&syncBuffer{})
		store, err := activity.NewStore(conn, activity.Options{Logger: logger})
		if err != nil {
			t.Fatal(err)
		}
		mgr, err := server.NewManager(server.Options{
			Config: cfg, DB: conn, Bus: bus, Logger: logger, Activity: store,
			Timing: server.Timing{QuitTimeout: 200 * time.Millisecond},
			AdminDialer: func(context.Context, admin.Config) (server.AdminClient, error) {
				return newStubAdmin(), nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := mgr.Shutdown(ctx); err != nil {
				t.Errorf("manager shutdown: %v", err)
			}
		})
		return mgr
	}})
}

func TestCommunityWithServerManager(t *testing.T) {
	env := newCommunityEnv(t)
	client := env.login(t)
	call := caller(t, client, env.url)
	notFound := func(method, path, payload, message string) {
		t.Helper()
		got := errorOf(t, call(method, path, payload, 404))
		if got.Code != CodeNotFound || !strings.Contains(got.Message, message) {
			t.Errorf("%s %s: error = %+v, want %q", method, path, got, message)
		}
	}

	view := decode[server.ServerView](t, call(http.MethodPost, "/api/v1/servers", `{"name":"One"}`, 201))
	base := "/api/v1/servers/" + view.ID

	// A missing server is just that, whatever was asked of it.
	for _, route := range communityRoutes {
		if route.path == "/api/v1/activity" {
			continue
		}
		path := strings.Replace(route.path, "/servers/a/", "/servers/nope/", 1)
		payload := ""
		if route.method == http.MethodPost {
			payload = `{"companyId":0,"ip":"192.0.2.1","message":"hi"}`
			if strings.HasSuffix(path, "/kick") || strings.HasSuffix(path, "/ban") {
				payload = ""
			}
		}
		if got := errorOf(t, call(route.method, path, payload, 404)); got.Message != "server not found" {
			t.Errorf("%s %s: message = %q", route.method, path, got.Message)
		}
	}

	// While stopped, only the ban list can change.
	call(http.MethodPost, base+"/players/5/kick", "", 409)
	call(http.MethodPost, base+"/companies/0/evict", "", 409)
	call(http.MethodPost, base+"/companies/0/reset", `{"force":true}`, 409)
	call(http.MethodPost, base+"/chat", `{"message":"hi"}`, 409)
	if body := call(http.MethodGet, base+"/economy", "", 200); strings.TrimSpace(body) != `{"companies":[],"gameId":0,"currentGameId":0,"games":[],"history":[]}` {
		t.Errorf("economy = %s", body)
	}
	notFound(http.MethodGet, base+"/economy?game=7", "", "game not found")
	call(http.MethodGet, base+"/build-activity?range=1h", "", 200)
	call(http.MethodGet, base+"/build-activity?range=2y", "", 400)
	body := call(http.MethodPost, base+"/bans", `{"ip":"192.0.2.0/24","reason":"spam"}`, 201)
	if got := decode[BanListResponse](t, body); !slices.Equal(got.Bans, []string{"192.0.2.0/24"}) {
		t.Errorf("bans = %s", body)
	}
	call(http.MethodPost, base+"/bans", `{"ip":"nonsense"}`, 400)
	notFound(http.MethodDelete, base+"/bans?ip=192.0.2.77", "", `"192.0.2.77" is not banned`)
	call(http.MethodDelete, base+"/bans?ip=192.0.2.0%2F24", "", 200)
	notFound(http.MethodPost, base+"/saves/load", `{"path":"nope.sav"}`, "savegame not found")

	call(http.MethodPost, base+"/start", "", 200)
	deadline := time.Now().Add(10 * time.Second)
	for {
		economy := decode[server.EconomyResponse](t, call(http.MethodGet, base+"/economy", "", 200))
		if len(economy.Companies) == 1 && economy.Companies[0].PlayerCount == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not come up: %s", call(http.MethodGet, base, "", 200))
		}
		time.Sleep(20 * time.Millisecond)
	}

	notFound(http.MethodPost, base+"/players/99/kick", "", "Invalid client-id.")
	notFound(http.MethodPost, base+"/players/5/move", `{"companyId":9}`, "Company does not exist.")
	notFound(http.MethodPost, base+"/companies/8/reset", "", "Company does not exist.")
	call(http.MethodPost, base+"/players/0/kick", "", 400)
	call(http.MethodPost, base+"/companies/200/reset", "", 400)
	call(http.MethodPost, base+"/players/5/kick", `{"reason":"rude"}`, 204)
	call(http.MethodPost, base+"/players/5/move", `{"companyId":255}`, 204)
	call(http.MethodPost, base+"/companies/0/reset", "", 204)
	call(http.MethodPost, base+"/companies/0/reset", `{"force":true}`, 204)
	notFound(http.MethodPost, base+"/companies/8/evict", "", "company 8 does not exist")
	call(http.MethodPost, base+"/companies/200/evict", "", 400)
	if got := call(http.MethodPost, base+"/companies/0/evict", "", 200); strings.TrimSpace(got) != `{"moved":1}` {
		t.Errorf("evict = %s", got)
	}
	body = call(http.MethodPost, base+"/chat", `{"message":"welcome"}`, 201)
	if got := decode[server.ChatMessage](t, body); got.SenderName != testUser || got.Message != "welcome" {
		t.Errorf("sent = %s", body)
	}
	body = call(http.MethodGet, base+"/chat", "", 200)
	if got := decode[ChatHistoryResponse](t, body); len(got.Messages) != 1 || got.Messages[0].SenderName != testUser {
		t.Errorf("chat = %s", body)
	}
	call(http.MethodPost, base+"/stop", "", 200)

	// Everything the user did is in the log under their name.
	body = call(http.MethodGet, base+"/activity?limit=500", "", 200)
	byAction := map[string]string{}
	for _, e := range decode[ActivityResponse](t, body).Entries {
		if e.ServerID != view.ID {
			t.Errorf("entry of another server: %+v", e)
		}
		if e.Actor != activity.ActorSystem {
			byAction[e.Action] = e.Actor
		}
	}
	for _, action := range []string{
		activity.ActionServerCreated, activity.ActionServerStarted, activity.ActionServerStopped,
		activity.ActionPlayerBanned, activity.ActionPlayerUnbanned, activity.ActionPlayerKicked,
		activity.ActionPlayerMoved, activity.ActionCompanyReset,
	} {
		if byAction[action] != testUser {
			t.Errorf("%s: actor = %q; log %s", action, byAction[action], body)
		}
	}

	page := decode[ActivityResponse](t, call(http.MethodGet, "/api/v1/activity?action=player.&limit=2", "", 200)).Entries
	if len(page) != 2 || page[0].ID <= page[1].ID || !strings.HasPrefix(page[0].Action, "player.") {
		t.Fatalf("page = %+v", page)
	}
	older := decode[ActivityResponse](t,
		call(http.MethodGet, fmt.Sprintf("/api/v1/activity?action=player.&beforeId=%d", page[1].ID), "", 200)).Entries
	for _, e := range older {
		if e.ID >= page[1].ID {
			t.Errorf("entry %d is not older than %d", e.ID, page[1].ID)
		}
	}

	// The history of the global log outlives the server.
	call(http.MethodDelete, base, "", 204)
	body = call(http.MethodGet, "/api/v1/activity?action="+activity.ActionServerDeleted, "", 200)
	if got := decode[ActivityResponse](t, body).Entries; len(got) != 1 || got[0].Actor != testUser {
		t.Errorf("deletion = %s", body)
	}
	notFound(http.MethodGet, base+"/activity", "", "server not found")
}
