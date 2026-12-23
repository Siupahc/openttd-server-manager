package api

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"openttd-server-manager/internal/auth"
	"openttd-server-manager/internal/ws"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// syncBuffer is a log sink that handlers may write to concurrently.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newTextLogger(w *syncBuffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

var protectedRoutes = []struct{ method, path string }{
	{http.MethodGet, "/api/v1/auth/me"},
	{http.MethodGet, "/api/v1/auth/2fa"},
	{http.MethodPost, "/api/v1/auth/2fa/prepare"},
	{http.MethodPost, "/api/v1/auth/2fa/enable"},
	{http.MethodPost, "/api/v1/auth/2fa/disable"},
	{http.MethodPost, "/api/v1/auth/2fa/recovery-codes"},
	{http.MethodGet, "/api/v1/system/info"},
	{http.MethodGet, "/api/ws"},
	{http.MethodGet, "/api/v1/servers"},
	{http.MethodPost, "/api/v1/servers"},
	{http.MethodGet, "/api/v1/servers/a"},
	{http.MethodDelete, "/api/v1/servers/a?force=true"},
	{http.MethodPost, "/api/v1/servers/a/start"},
	{http.MethodPost, "/api/v1/servers/a/stop"},
	{http.MethodPost, "/api/v1/servers/a/restart"},
	{http.MethodPost, "/api/v1/servers/a/pause"},
	{http.MethodPost, "/api/v1/servers/a/unpause"},
	{http.MethodGet, "/api/v1/servers/a/logs"},
	{http.MethodPost, "/api/v1/servers/a/command"},
}

func TestProtectedRoutesRequireASession(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	env.login(t) // an account exists, but the requests below carry no session
	for _, route := range protectedRoutes {
		resp, body := do(t, route.method, env.url+route.path)
		expectError(t, resp, body, http.StatusUnauthorized, CodeUnauthorized)

		req, err := http.NewRequestWithContext(t.Context(), route.method, env.url+route.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "forged"})
		resp, err = http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s with a forged cookie: status %d", route.method, route.path, resp.StatusCode)
		}
	}
	if calls := env.servers.recorded(); len(calls) != 0 {
		t.Errorf("unauthenticated requests reached the server service: %v", calls)
	}
}

func TestPublicRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	for _, p := range []string{"/api/health", "/api/v1/auth/status", "/", "/login"} {
		if resp, body := do(t, http.MethodGet, env.url+p); resp.StatusCode != http.StatusOK {
			t.Errorf("%s: status %d, body %s", p, resp.StatusCode, body)
		}
	}
	resp, _ := do(t, http.MethodPost, env.url+"/api/v1/auth/logout")
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("logout without a session: status %d", resp.StatusCode)
	}
}

func sessionCookie(t *testing.T, resp *http.Response) *http.Cookie {
	t.Helper()
	for _, c := range resp.Cookies() {
		if c.Name == auth.CookieName {
			return c
		}
	}
	t.Fatalf("no session cookie in %v", resp.Header)
	return nil
}

func TestAuthFlow(t *testing.T) {
	t.Parallel()
	var logs syncBuffer
	clock := &fakeClock{now: time.Unix(1_000_000, 0)}
	env := newTestEnv(t, testOptions{logger: newTextLogger(&logs), limit: LoginRateLimit{Burst: 2, Now: clock.Now}})
	client := env.client(t)
	call := func(method, path, payload string, status int) (*http.Response, string) {
		t.Helper()
		resp, body := send(t, client, method, env.url+path, payload)
		if resp.StatusCode != status {
			t.Fatalf("%s %s: status %d, want %d, body %s", method, path, resp.StatusCode, status, body)
		}
		return resp, body
	}
	status := func(want string) {
		t.Helper()
		_, body := call(http.MethodGet, "/api/v1/auth/status", "", http.StatusOK)
		if !strings.Contains(body, want) {
			t.Errorf("status = %s, want it to contain %s", body, want)
		}
	}

	status(`{"needsSetup":true,"authenticated":false,"user":null}`)

	resp, body := call(http.MethodPost, "/api/v1/auth/setup", credentials("a", testPassword), http.StatusBadRequest)
	expectError(t, resp, body, http.StatusBadRequest, CodeInvalidInput)

	resp, body = call(http.MethodPost, "/api/v1/auth/setup", credentials("Admin", testPassword), http.StatusCreated)
	cookie := sessionCookie(t, resp)
	if !cookie.HttpOnly || cookie.Value == "" || strings.Contains(body, cookie.Value) {
		t.Errorf("cookie = %+v, body = %s", cookie, body)
	}
	if got := decode[SessionResponse](t, body); got.User.Username != testUser || got.ExpiresAt.IsZero() {
		t.Errorf("setup response = %+v", got)
	}
	status(`"needsSetup":false,"authenticated":true,"user":{`)

	_, body = call(http.MethodGet, "/api/v1/auth/me", "", http.StatusOK)
	if got := decode[UserResponse](t, body); got.User.Username != testUser {
		t.Errorf("me = %s", body)
	}

	resp, body = call(http.MethodPost, "/api/v1/auth/setup", credentials("other", testPassword), http.StatusConflict)
	expectError(t, resp, body, http.StatusConflict, CodeAlreadyConfigured)

	resp, _ = call(http.MethodPost, "/api/v1/auth/logout", "", http.StatusNoContent)
	if c := sessionCookie(t, resp); c.MaxAge >= 0 {
		t.Errorf("logout cookie = %+v", c)
	}
	call(http.MethodGet, "/api/v1/auth/me", "", http.StatusUnauthorized)
	// The session is revoked on the server, not merely forgotten by the client.
	if _, err := env.auth.Authenticate(t.Context(), cookie.Value); err == nil {
		t.Error("session survived the logout")
	}
	status(`{"needsSetup":false,"authenticated":false,"user":null}`)

	resp, body = call(http.MethodPost, "/api/v1/auth/login", credentials(testUser, "wrong-password"), http.StatusUnauthorized)
	expectError(t, resp, body, http.StatusUnauthorized, CodeInvalidCredentials)
	call(http.MethodPost, "/api/v1/auth/login", credentials("nobody", testPassword), http.StatusUnauthorized)

	// The burst of two is used up, even for the right password.
	resp, body = call(http.MethodPost, "/api/v1/auth/login", credentials(testUser, testPassword), http.StatusTooManyRequests)
	expectError(t, resp, body, http.StatusTooManyRequests, CodeRateLimited)
	retry, err := strconv.Atoi(resp.Header.Get("Retry-After"))
	if err != nil || retry != 6 || len(resp.Cookies()) != 0 {
		t.Errorf("Retry-After = %q (%v), cookies = %v", resp.Header.Get("Retry-After"), err, resp.Cookies())
	}

	clock.Advance(time.Duration(retry) * time.Second)
	resp, _ = call(http.MethodPost, "/api/v1/auth/login", credentials(testUser, testPassword), http.StatusOK)
	token := sessionCookie(t, resp).Value
	call(http.MethodGet, "/api/v1/auth/me", "", http.StatusOK)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, _, err := dialWS(ctx, env, client)
	if err != nil {
		t.Fatalf("websocket with a session: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()
	expectWS(ctx, t, conn, "system.hello")
	expectWS(ctx, t, conn, "snapshot")

	anonymous, resp, err := dialWS(ctx, env, env.client(t))
	if err == nil {
		_ = anonymous.CloseNow()
		t.Fatal("websocket without a session was accepted")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("anonymous websocket response = %+v", resp)
	}

	out := logs.String()
	for _, secret := range []string{testPassword, "wrong-password", token, cookie.Value} {
		if strings.Contains(out, secret) {
			t.Errorf("logs contain a secret: %q", secret)
		}
	}
}

func TestAuthDatabaseFailure(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	if _, err := env.db.ExecContext(t.Context(), `DROP TABLE sessions`); err != nil {
		t.Fatal(err)
	}
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/auth/status"},
		{http.MethodGet, "/api/v1/auth/me"},
		// Last: it makes the client drop its cookie.
		{http.MethodPost, "/api/v1/auth/logout"},
	} {
		// A broken database must not look like being logged out.
		resp, body := send(t, client, route.method, env.url+route.path, "")
		expectError(t, resp, body, http.StatusInternalServerError, CodeInternal)
		if strings.Contains(body, "sessions") {
			t.Errorf("%s leaks internals: %s", route.path, body)
		}
		if route.method == http.MethodPost {
			if c := sessionCookie(t, resp); c.MaxAge >= 0 {
				t.Errorf("logout cookie = %+v", c)
			}
		}
	}
}

func TestRequestBodies(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{limit: LoginRateLimit{Burst: 100}})
	client := env.login(t)
	huge := `{"username":"` + strings.Repeat("x", maxBodyBytes) + `"}`
	trailing := `{}` + strings.Repeat(" ", maxBodyBytes)
	for _, path := range []string{"/api/v1/auth/setup", "/api/v1/auth/login", "/api/v1/servers", "/api/v1/servers/a/command"} {
		for _, payload := range []string{"", "nope", "{", `[]`, `"x"`, `{} {}`, `{} x`, `{"username":1,"command":1,"name":1}`} {
			resp, body := send(t, client, http.MethodPost, env.url+path, payload)
			expectError(t, resp, body, http.StatusBadRequest, CodeInvalidInput)
		}
		for _, payload := range []string{huge, trailing} {
			resp, body := send(t, client, http.MethodPost, env.url+path, payload)
			expectError(t, resp, body, http.StatusRequestEntityTooLarge, CodeTooLarge)
		}
	}
	if calls := env.servers.recorded(); len(calls) != 0 {
		t.Errorf("rejected bodies reached the server service: %v", calls)
	}
}

func TestRateLimiter(t *testing.T) {
	t.Parallel()
	clock := &fakeClock{now: time.Unix(0, 0)}
	l := newRateLimiter(LoginRateLimit{Now: clock.Now})
	take := func(key string, want bool) {
		t.Helper()
		if ok, retry := l.allow(key); ok != want || ok != (retry == 0) {
			t.Errorf("allow(%s) = %v, %v; want %v", key, ok, retry, want)
		}
	}
	for range DefaultLoginBurst {
		take("a", true)
	}
	take("a", false)
	take("b", true) // buckets are independent
	clock.Advance(3 * time.Second)
	if _, retry := l.allow("a"); retry != 3*time.Second {
		t.Errorf("retry after half an interval = %v", retry)
	}
	clock.Advance(3 * time.Second) // 10 per minute: one token every 6s
	take("a", true)
	take("a", false)

	// Idle buckets are swept, and the burst never exceeds its size.
	clock.Advance(time.Hour)
	take("c", true)
	if len(l.buckets) != 1 {
		t.Errorf("buckets after a sweep = %d, want 1", len(l.buckets))
	}
	for range DefaultLoginBurst {
		take("a", true)
	}
	take("a", false)

	for i := range maxBuckets + 100 {
		l.allow(strconv.Itoa(i))
	}
	if len(l.buckets) > maxBuckets {
		t.Errorf("buckets = %d, want at most %d", len(l.buckets), maxBuckets)
	}
}

type countingCommands struct{ calls atomic.Int32 }

func (c *countingCommands) ExecuteConsoleCommand(context.Context, string, string) ([]ws.RconLine, error) {
	c.calls.Add(1)
	return nil, nil
}

func TestLogoutClosesWebSocketsOfTheSession(t *testing.T) {
	t.Parallel()
	commands := &countingCommands{}
	env := newTestEnv(t, testOptions{commands: commands, limit: LoginRateLimit{Burst: 100}})
	leaving := env.login(t)
	staying := env.client(t)
	resp, body := send(t, staying, http.MethodPost, env.url+"/api/v1/auth/login", credentials(testUser, testPassword))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("second login: status %d, body %s", resp.StatusCode, body)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	open := func(client *http.Client) *websocket.Conn {
		t.Helper()
		conn, _, err := dialWS(ctx, env, client)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		t.Cleanup(func() { _ = conn.CloseNow() })
		expectWS(ctx, t, conn, "system.hello")
		expectWS(ctx, t, conn, "snapshot")
		return conn
	}
	const command = `{"type":"console.command","serverId":"a","data":{"command":"status"}}`
	run := func(conn *websocket.Conn) {
		t.Helper()
		if err := conn.Write(ctx, websocket.MessageText, []byte(command)); err != nil {
			t.Fatalf("write: %v", err)
		}
		expectWS(ctx, t, conn, "server.rcon_result")
	}
	first, second, other := open(leaving), open(leaving), open(staying)
	run(first)

	resp, body = send(t, leaving, http.MethodPost, env.url+"/api/v1/auth/logout", "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout: status %d, body %s", resp.StatusCode, body)
	}
	// Sent after the logout: it may or may not reach the socket, but must not run.
	_ = first.Write(ctx, websocket.MessageText, []byte(command))
	for _, conn := range []*websocket.Conn{first, second} {
		_, data, err := conn.Read(ctx)
		if got := websocket.CloseStatus(err); got != ws.StatusSessionEnded {
			t.Errorf("close status = %v (data %q, err %v)", got, data, err)
		}
	}
	run(other)
	if n := commands.calls.Load(); n != 2 {
		t.Errorf("commands run = %d, want 2", n)
	}
}

type disconnectRecorder struct {
	http.Handler
	mu  sync.Mutex
	ids []string
}

func (d *disconnectRecorder) DisconnectSession(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ids = append(d.ids, id)
}

func (d *disconnectRecorder) recorded() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.ids)
}

func TestSessionDisconnectorSelection(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	logout := func(opts Options, want int) {
		t.Helper()
		opts.WebFS, opts.Auth, opts.Servers, opts.Webhooks = builtFS(), env.auth, env.servers, env.webhooks
		opts.Logger = slog.New(slog.DiscardHandler)
		api, err := New(opts)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
		r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "token"})
		w := httptest.NewRecorder()
		api.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("status = %d, want %d", w.Code, want)
		}
	}
	recorder := func() *disconnectRecorder { return &disconnectRecorder{Handler: http.NotFoundHandler()} }
	want := []string{auth.HashToken("token")}

	detected := recorder()
	logout(Options{WebSocket: detected}, http.StatusNoContent)
	if got := detected.recorded(); !slices.Equal(got, want) {
		t.Errorf("detected disconnector got %v", got)
	}

	ignored, explicit := recorder(), recorder()
	logout(Options{WebSocket: ignored, SessionDisconnector: explicit}, http.StatusNoContent)
	if got := explicit.recorded(); !slices.Equal(got, want) || len(ignored.recorded()) != 0 {
		t.Errorf("explicit disconnector got %v, websocket handler %v", got, ignored.recorded())
	}

	// A failed logout leaves the session, and so its connections, alone.
	if _, err := env.db.ExecContext(t.Context(), `DROP TABLE sessions`); err != nil {
		t.Fatal(err)
	}
	failed := recorder()
	logout(Options{WebSocket: failed}, http.StatusInternalServerError)
	if got := failed.recorded(); len(got) != 0 {
		t.Errorf("failed logout disconnected %v", got)
	}
}

func TestClientIPBehindTrustedProxies(t *testing.T) {
	t.Parallel()
	trusted := []netip.Prefix{
		netip.MustParsePrefix("127.0.0.1/32"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("10.0.0.0/8"),
	}
	for name, tc := range map[string]struct {
		trusted []netip.Prefix
		remote  string
		headers []string // X-Forwarded-For lines
		want    string
	}{
		"nothing trusted":        {nil, "127.0.0.1:1", []string{"203.0.113.9"}, "127.0.0.1"},
		"untrusted peer":         {trusted, "192.0.2.1:1", []string{"203.0.113.9"}, "192.0.2.1"},
		"untrusted peer, chain":  {trusted, "192.0.2.1:1", []string{"203.0.113.9, 10.0.0.1"}, "192.0.2.1"},
		"single proxy":           {trusted, "127.0.0.1:1", []string{"198.51.100.7"}, "198.51.100.7"},
		"IPv6 proxy and client":  {trusted, "[::1]:1", []string{"2001:db8::7"}, "2001:db8::7"},
		"mapped addresses":       {trusted, "[::ffff:10.0.0.2]:1", []string{"::ffff:198.51.100.7"}, "198.51.100.7"},
		"mapped trusted hop":     {trusted, "127.0.0.1:1", []string{"198.51.100.7, ::ffff:10.0.0.3"}, "198.51.100.7"},
		"prepended forgery":      {trusted, "127.0.0.1:1", []string{"1.2.3.4, 198.51.100.7"}, "198.51.100.7"},
		"forgery in own line":    {trusted, "127.0.0.1:1", []string{"1.2.3.4", "198.51.100.7"}, "198.51.100.7"},
		"forged trusted address": {trusted, "127.0.0.1:1", []string{"127.0.0.1, 198.51.100.7"}, "198.51.100.7"},
		"chained proxies":        {trusted, "10.0.0.1:1", []string{"1.2.3.4, 198.51.100.7, 10.0.0.2"}, "198.51.100.7"},
		"chain over lines":       {trusted, "10.0.0.1:1", []string{"198.51.100.7", " 10.0.0.2 ,10.0.0.3"}, "198.51.100.7"},
		"no header":              {trusted, "127.0.0.1:1", nil, "127.0.0.1"},
		"empty header":           {trusted, "127.0.0.1:1", []string{""}, "127.0.0.1"},
		"all trusted":            {trusted, "127.0.0.1:1", []string{"10.0.0.3, 10.0.0.2"}, "10.0.0.3"},
		"garbage":                {trusted, "127.0.0.1:1", []string{"<script>"}, "127.0.0.1"},
		"garbage last":           {trusted, "127.0.0.1:1", []string{"198.51.100.7, unknown"}, "127.0.0.1"},
		"garbage behind proxy":   {trusted, "127.0.0.1:1", []string{"1.2.3.4, bogus, 10.0.0.2"}, "10.0.0.2"},
		"trailing comma":         {trusted, "127.0.0.1:1", []string{"198.51.100.7,"}, "127.0.0.1"},
		"address with port":      {trusted, "127.0.0.1:1", []string{"198.51.100.7:80"}, "127.0.0.1"},
		"garbage before client":  {trusted, "127.0.0.1:1", []string{"bogus, 198.51.100.7"}, "198.51.100.7"},
		"zone dropped":           {trusted, "127.0.0.1:1", []string{"fe80::1%forged"}, "fe80::1"},
		"unparsable peer":        {trusted, "pipe", []string{"198.51.100.7"}, "pipe"},
	} {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.RemoteAddr = tc.remote
		for _, line := range tc.headers {
			r.Header.Add("X-Forwarded-For", line)
		}
		if got := clientIP(r, tc.trusted); got != tc.want {
			t.Errorf("%s: clientIP = %q, want %q", name, got, tc.want)
		}
	}
}

func TestLoginRateLimitUsesTrustedProxies(t *testing.T) {
	t.Parallel()
	loopback := []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	for name, tc := range map[string]struct {
		trusted []netip.Prefix
		// status of a first attempt by a second client behind the same peer
		otherClient int
	}{
		"default": {nil, http.StatusTooManyRequests},
		"trusted": {loopback, http.StatusUnauthorized},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := testConfig()
			cfg.TrustedProxies = tc.trusted
			env := newTestEnv(t, testOptions{cfg: &cfg, limit: LoginRateLimit{Burst: 1}})
			attempt := func(forwarded string, want int) {
				t.Helper()
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, env.url+"/api/v1/auth/login",
					strings.NewReader(credentials(testUser, testPassword)))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("X-Forwarded-For", forwarded)
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
				if resp.StatusCode != want {
					t.Errorf("login forwarded for %q: status %d, want %d", forwarded, resp.StatusCode, want)
				}
			}
			// No account exists, so an admitted attempt is answered with 401.
			attempt("198.51.100.7", http.StatusUnauthorized)
			// Prepending an address never buys a fresh bucket.
			attempt("1.2.3.4, 198.51.100.7", http.StatusTooManyRequests)
			attempt("198.51.100.8", tc.otherClient)
		})
	}
}

func TestClientIP(t *testing.T) {
	t.Parallel()
	for remote, want := range map[string]string{
		"192.0.2.1:5000":          "192.0.2.1",
		"[::ffff:192.0.2.1]:5000": "192.0.2.1",
		"[2001:db8::1]:5000":      "2001:db8::1",
		"[fe80::1%eth0]:5000":     "fe80::1",
		"pipe":                    "pipe",
	} {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.RemoteAddr = remote
		r.Header.Set("X-Forwarded-For", "203.0.113.9")
		if got := clientIP(r, nil); got != want {
			t.Errorf("clientIP(%q) = %q, want %q", remote, got, want)
		}
	}
}

func TestSetupToken(t *testing.T) {
	t.Parallel()
	const token = "one-time-setup-token-1234567890"
	clock := &fakeClock{now: time.Unix(2_000_000, 0)}
	env := newTestEnv(t, testOptions{
		setupToken: token,
		limit:      LoginRateLimit{Burst: 2, Now: clock.Now},
	})
	client := env.client(t)

	// Status advertises that a setup token is required.
	resp, body := send(t, client, http.MethodGet, env.url+"/api/v1/auth/status", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, body)
	}
	if got := decode[AuthStatus](t, body); !got.NeedsSetup || !got.SetupTokenRequired {
		t.Fatalf("auth status before setup = %+v, want needsSetup && setupTokenRequired", got)
	}

	// Missing or wrong token is rejected with 403 and creates no account.
	resp, body = send(t, client, http.MethodPost, env.url+"/api/v1/auth/setup", credentials(testUser, testPassword))
	expectError(t, resp, body, http.StatusForbidden, CodeForbidden)

	badPayload := `{"username":"` + testUser + `","password":"` + testPassword + `","setupToken":"wrong-token"}`
	resp, body = send(t, client, http.MethodPost, env.url+"/api/v1/auth/setup", badPayload)
	expectError(t, resp, body, http.StatusForbidden, CodeForbidden)

	// Third attempt hits the setup rate limit.
	goodPayload := `{"username":"` + testUser + `","password":"` + testPassword + `","setupToken":"  ` + token + `  "}`
	resp, body = send(t, client, http.MethodPost, env.url+"/api/v1/auth/setup", goodPayload)
	expectError(t, resp, body, http.StatusTooManyRequests, CodeRateLimited)

	// After the rate-limit window, the valid token succeeds and creates the admin account.
	clock.Advance(30 * time.Second)
	resp, body = send(t, client, http.MethodPost, env.url+"/api/v1/auth/setup", goodPayload)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup with valid token: status %d, body %s", resp.StatusCode, body)
	}
	if got := decode[SessionResponse](t, body); got.User.Username != testUser {
		t.Errorf("setup user = %+v", got.User)
	}

	// Status no longer requires setup or a setup token.
	resp, body = send(t, client, http.MethodGet, env.url+"/api/v1/auth/status", "")
	if got := decode[AuthStatus](t, body); got.NeedsSetup || got.SetupTokenRequired || !got.Authenticated {
		t.Fatalf("auth status after setup = %+v", got)
	}

	// Replaying the same token is rejected as already configured (one-time use).
	resp, body = send(t, client, http.MethodPost, env.url+"/api/v1/auth/setup", goodPayload)
	expectError(t, resp, body, http.StatusConflict, CodeAlreadyConfigured)
}
