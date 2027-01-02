package auth

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"openttd-server-manager/internal/db"
)

const testPassword = "correct horse battery"

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newTestService(t *testing.T, opts Options) (*Service, *sql.DB) {
	t.Helper()
	conn, err := db.Open(t.Context(), db.Memory)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if err := db.Migrate(t.Context(), conn); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.HashParams == nil {
		opts.HashParams = &ArgonParams{Memory: 64, Time: 1, Threads: 1}
	}
	svc, err := NewService(conn, opts)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc, conn
}

func setupAdmin(t *testing.T, svc *Service) User {
	t.Helper()
	user, err := svc.SetupAdmin(t.Context(), "admin", testPassword)
	if err != nil {
		t.Fatalf("SetupAdmin: %v", err)
	}
	return user
}

func login(t *testing.T, svc *Service) Session {
	t.Helper()
	session, err := svc.Login(t.Context(), "admin", testPassword, "")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	return session
}

func count(t *testing.T, conn *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := conn.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestPasswordHashing(t *testing.T) {
	t.Parallel()
	hash, err := HashPassword(testPassword)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=3,p=1$") {
		t.Errorf("unexpected PHC prefix: %s", hash)
	}
	other, err := HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if other == hash {
		t.Error("two hashes of one password are identical: salt is not random")
	}

	for password, want := range map[string]bool{
		testPassword:       true,
		"wrong password":   false,
		testPassword + " ": false,
		"":                 false,
	} {
		got, err := VerifyPassword(password, hash)
		if err != nil || got != want {
			t.Errorf("VerifyPassword(%q) = %v, %v; want %v, nil", password, got, err, want)
		}
	}
}

func TestVerifyPasswordRejectsCorruptedHashes(t *testing.T) {
	t.Parallel()
	const salt, key = "c29tZXNhbHRzb21lc2FsdA", "a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2U"
	build := func(alg, version, params, salt, key string) string {
		return strings.Join([]string{"", alg, version, params, salt, key}, "$")
	}
	const params = "m=65536,t=3,p=1"
	for name, encoded := range map[string]string{
		"empty":           "",
		"plain text":      testPassword,
		"truncated":       "$argon2id$v=19$" + params,
		"leading garbage": "x" + build("argon2id", "v=19", params, salt, key),
		"algorithm":       build("argon2i", "v=19", params, salt, key),
		"version":         build("argon2id", "v=16", params, salt, key),
		"missing param":   build("argon2id", "v=19", "m=65536,t=3", salt, key),
		"param order":     build("argon2id", "v=19", "t=3,m=65536,p=1", salt, key),
		"param junk":      build("argon2id", "v=19", "m=65536x,t=3,p=1", salt, key),
		"zero time":       build("argon2id", "v=19", "m=65536,t=0,p=1", salt, key),
		"zero threads":    build("argon2id", "v=19", "m=65536,t=3,p=0", salt, key),
		"huge memory":     build("argon2id", "v=19", "m=4294967295,t=3,p=1", salt, key),
		"tiny memory":     build("argon2id", "v=19", "m=4,t=3,p=1", salt, key),
		"bad salt":        build("argon2id", "v=19", params, "!!!!", key),
		"empty salt":      build("argon2id", "v=19", params, "", key),
		"bad digest":      build("argon2id", "v=19", params, salt, "!!!!"),
		"empty digest":    build("argon2id", "v=19", params, salt, ""),
	} {
		ok, err := VerifyPassword(testPassword, encoded)
		if ok || !errors.Is(err, ErrInvalidHash) {
			t.Errorf("%s: VerifyPassword = %v, %v; want false, ErrInvalidHash", name, ok, err)
		}
	}
}

func TestNewServiceValidatesArguments(t *testing.T) {
	t.Parallel()
	if _, err := NewService(nil, Options{}); err == nil {
		t.Error("nil database: expected an error")
	}
	if _, err := NewService(new(sql.DB), Options{SessionTTL: -time.Second}); err == nil {
		t.Error("negative TTL: expected an error")
	}
}

func TestSetupAdmin(t *testing.T) {
	t.Parallel()
	svc, conn := newTestService(t, Options{})

	if needed, err := svc.NeedsSetup(t.Context()); err != nil || !needed {
		t.Fatalf("NeedsSetup on empty database = %v, %v", needed, err)
	}

	for name, creds := range map[string][2]string{
		"empty username":   {"", testPassword},
		"short username":   {"ab", testPassword},
		"padded short":     {"  ab  ", testPassword},
		"long username":    {strings.Repeat("a", 65), testPassword},
		"space inside":     {"ad min", testPassword},
		"symbol":           {"admin!", testPassword},
		"non ASCII":        {"admîn", testPassword},
		"folds into ASCII": {"Kate", testPassword}, // Kelvin sign
		"short password":   {"admin", "1234567"},
		"long password":    {"admin", strings.Repeat("p", 129)},
	} {
		if _, err := svc.SetupAdmin(t.Context(), creds[0], creds[1]); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", name, err)
		}
	}
	if n := count(t, conn, "users"); n != 0 {
		t.Fatalf("invalid input created %d users", n)
	}

	user, err := svc.SetupAdmin(t.Context(), "  Ad.Min_1-x ", testPassword)
	if err != nil {
		t.Fatalf("SetupAdmin: %v", err)
	}
	if user.Username != "ad.min_1-x" || user.Role != RoleAdmin || len(user.ID) != 32 || user.CreatedAt.IsZero() {
		t.Errorf("unexpected user: %+v", user)
	}
	encoded, err := json.Marshal(user)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"id", "username", "role", "createdAt", "updatedAt", "twoFactorEnabled", "language"} {
		if _, ok := fields[key]; !ok {
			t.Errorf("JSON key %q missing in %s", key, encoded)
		}
	}
	if len(fields) != 7 {
		t.Errorf("unexpected JSON fields: %s", encoded)
	}

	var stored string
	if err := conn.QueryRowContext(t.Context(), `SELECT password_hash FROM users`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, "$argon2id$") || strings.Contains(stored, testPassword) {
		t.Errorf("stored hash = %q", stored)
	}

	if needed, err := svc.NeedsSetup(t.Context()); err != nil || needed {
		t.Errorf("NeedsSetup after setup = %v, %v", needed, err)
	}
	if _, err := svc.SetupAdmin(t.Context(), "second", testPassword); !errors.Is(err, ErrAlreadyConfigured) {
		t.Errorf("second setup: err = %v, want ErrAlreadyConfigured", err)
	}
}

func TestSetupAdminConcurrently(t *testing.T) {
	t.Parallel()
	svc, conn := newTestService(t, Options{})
	names := []string{"alice", "bobby", "carol", "david", "erin", "frank"}
	errs := make([]error, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() {
			_, errs[i] = svc.SetupAdmin(t.Context(), name, testPassword)
		})
	}
	wg.Wait()

	created := 0
	for _, err := range errs {
		switch {
		case err == nil:
			created++
		case !errors.Is(err, ErrAlreadyConfigured):
			t.Errorf("unexpected error: %v", err)
		}
	}
	if created != 1 || count(t, conn, "users") != 1 {
		t.Errorf("created = %d, rows = %d; want exactly one", created, count(t, conn, "users"))
	}
}

func TestBootstrap(t *testing.T) {
	t.Parallel()
	svc, conn := newTestService(t, Options{})

	if err := svc.Bootstrap(t.Context(), "", ""); err != nil {
		t.Fatalf("empty configuration: %v", err)
	}
	for _, creds := range [][2]string{{"admin", ""}, {"", testPassword}, {"admin", "short"}} {
		if err := svc.Bootstrap(t.Context(), creds[0], creds[1]); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("Bootstrap(%q, %q) = %v, want ErrInvalidInput", creds[0], creds[1], err)
		}
	}
	if n := count(t, conn, "users"); n != 0 {
		t.Fatalf("users = %d, want 0", n)
	}

	if err := svc.Bootstrap(t.Context(), "Admin", testPassword); err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	login(t, svc)

	// Restarting with other, or even invalid, values changes nothing.
	for _, creds := range [][2]string{{"admin", "another password"}, {"other", testPassword}, {"x", "y"}} {
		if err := svc.Bootstrap(t.Context(), creds[0], creds[1]); err != nil {
			t.Errorf("Bootstrap on configured database: %v", err)
		}
	}
	if n := count(t, conn, "users"); n != 1 {
		t.Errorf("users = %d, want 1", n)
	}
	login(t, svc)
}

func TestLoginAndAuthenticate(t *testing.T) {
	t.Parallel()
	now := &clock{now: time.Date(2026, 12, 3, 12, 0, 0, 500, time.UTC)}
	svc, conn := newTestService(t, Options{Now: now.Now})
	admin := setupAdmin(t, svc)

	for name, creds := range map[string][2]string{
		"wrong password": {"admin", "wrong password"},
		"unknown user":   {"nobody", testPassword},
		"invalid name":   {"no body!", testPassword},
		"empty password": {"admin", ""},
		"huge password":  {"admin", strings.Repeat("p", 4096)},
		"padded":         {"admin", " " + testPassword},
	} {
		if _, err := svc.Login(t.Context(), creds[0], creds[1], ""); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("%s: err = %v, want ErrInvalidCredentials", name, err)
		}
	}
	if n := count(t, conn, "sessions"); n != 0 {
		t.Fatalf("failed logins created %d sessions", n)
	}

	session, err := svc.Login(t.Context(), " ADMIN ", testPassword, "")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if session.User != admin {
		t.Errorf("session user = %+v, want %+v", session.User, admin)
	}
	if want := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC); !session.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %s, want %s", session.ExpiresAt, want)
	}
	if len(session.Token) != 43 {
		t.Errorf("token length = %d, want 43", len(session.Token))
	}
	var tokenHash, expires string
	if err := conn.QueryRowContext(t.Context(), `SELECT token_hash, expires_at FROM sessions`).Scan(&tokenHash, &expires); err != nil {
		t.Fatal(err)
	}
	if tokenHash != HashToken(session.Token) || len(tokenHash) != 64 || expires != "2026-12-10T12:00:00Z" {
		t.Errorf("stored session = %q, %q", tokenHash, expires)
	}
	encoded, err := json.Marshal(session)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), session.Token) {
		t.Errorf("token leaked into JSON: %s", encoded)
	}

	user, err := svc.Authenticate(t.Context(), session.Token)
	if err != nil || user != admin {
		t.Errorf("Authenticate = %+v, %v; want %+v", user, err, admin)
	}
	info, err := svc.AuthenticateSession(t.Context(), session.Token)
	if err != nil || info.User != admin || info.TokenHash != tokenHash || !info.ExpiresAt.Equal(session.ExpiresAt) {
		t.Errorf("AuthenticateSession = %+v, %v", info, err)
	}
	for _, token := range []string{"", "bogus", tokenHash} {
		if _, err := svc.Authenticate(t.Context(), token); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("Authenticate(%q) = %v, want ErrUnauthorized", token, err)
		}
		if info, err := svc.AuthenticateSession(t.Context(), token); !errors.Is(err, ErrUnauthorized) || info != (SessionInfo{}) {
			t.Errorf("AuthenticateSession(%q) = %+v, %v; want ErrUnauthorized", token, info, err)
		}
	}

	second := login(t, svc)
	if second.Token == session.Token {
		t.Fatal("two sessions share a token")
	}
	for range 2 { // idempotent
		if err := svc.Logout(t.Context(), session.Token); err != nil {
			t.Fatalf("Logout: %v", err)
		}
	}
	if err := svc.Logout(t.Context(), ""); err != nil {
		t.Errorf("Logout without token: %v", err)
	}
	if _, err := svc.Authenticate(t.Context(), session.Token); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("after logout: err = %v", err)
	}
	if _, err := svc.Authenticate(t.Context(), second.Token); err != nil {
		t.Errorf("logout ended another session: %v", err)
	}
}

func TestLoginReportsCorruptedStoredHash(t *testing.T) {
	t.Parallel()
	svc, conn := newTestService(t, Options{})
	setupAdmin(t, svc)
	if _, err := conn.ExecContext(t.Context(), `UPDATE users SET password_hash = 'garbage'`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Login(t.Context(), "admin", testPassword, ""); !errors.Is(err, ErrInvalidHash) {
		t.Errorf("err = %v, want ErrInvalidHash", err)
	}
}

func TestLoginHonoursCancellationWhileWaitingToHash(t *testing.T) {
	t.Parallel()
	svc, _ := newTestService(t, Options{})
	setupAdmin(t, svc)
	for range cap(svc.hashSlots) {
		svc.hashSlots <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := svc.Login(ctx, "admin", testPassword, ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want DeadlineExceeded", err)
	}
}

func TestSessionExpiry(t *testing.T) {
	t.Parallel()
	now := &clock{now: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}
	svc, conn := newTestService(t, Options{Now: now.Now, SessionTTL: time.Hour})
	setupAdmin(t, svc)
	session := login(t, svc)

	now.Advance(time.Hour - time.Second)
	if _, err := svc.Authenticate(t.Context(), session.Token); err != nil {
		t.Fatalf("just before expiry: %v", err)
	}
	now.Advance(time.Second)
	if _, err := svc.Authenticate(t.Context(), session.Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("at expiry: err = %v, want ErrUnauthorized", err)
	}
	if n := count(t, conn, "sessions"); n != 0 {
		t.Errorf("expired session not deleted: %d rows", n)
	}
}

func TestPruneExpiredSessions(t *testing.T) {
	t.Parallel()
	now := &clock{now: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}
	svc, conn := newTestService(t, Options{Now: now.Now, SessionTTL: time.Hour})
	setupAdmin(t, svc)

	login(t, svc)
	login(t, svc)
	now.Advance(30 * time.Minute)
	fresh := login(t, svc)

	if n, err := svc.PruneExpiredSessions(t.Context()); err != nil || n != 0 {
		t.Fatalf("early prune = %d, %v", n, err)
	}
	now.Advance(30 * time.Minute) // exactly the expiry of the first two
	if n, err := svc.PruneExpiredSessions(t.Context()); err != nil || n != 2 {
		t.Fatalf("prune = %d, %v; want 2", n, err)
	}
	if n := count(t, conn, "sessions"); n != 1 {
		t.Errorf("sessions = %d, want 1", n)
	}
	if _, err := svc.Authenticate(t.Context(), fresh.Token); err != nil {
		t.Errorf("fresh session was pruned: %v", err)
	}
}

func TestRequireAuth(t *testing.T) {
	t.Parallel()
	svc, conn := newTestService(t, Options{})
	admin := setupAdmin(t, svc)
	session := login(t, svc)

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok || user != admin {
			t.Errorf("context user = %+v, %v", user, ok)
		}
		info, ok := SessionFromContext(r.Context())
		if !ok || info.User != admin || info.TokenHash != HashToken(session.Token) || !info.ExpiresAt.Equal(session.ExpiresAt) {
			t.Errorf("context session = %+v, %v", info, ok)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	custom := svc.RequireAuth(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})(next)
	serve := func(h http.Handler, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/servers", nil)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: CookieName, Value: token})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	if got := serve(custom, session.Token).Code; got != http.StatusNoContent {
		t.Errorf("valid session: status = %d", got)
	}
	for _, token := range []string{"", "bogus"} {
		if got := serve(custom, token).Code; got != http.StatusTeapot {
			t.Errorf("token %q: status = %d, want onUnauthorized", token, got)
		}
	}
	if w := serve(svc.RequireAuth(nil)(next), ""); w.Code != http.StatusUnauthorized || !json.Valid(w.Body.Bytes()) {
		t.Errorf("default handler: %d %q", w.Code, w.Body)
	}

	if err := svc.Logout(t.Context(), session.Token); err != nil {
		t.Fatal(err)
	}
	if got := serve(custom, session.Token).Code; got != http.StatusTeapot {
		t.Errorf("after logout: status = %d", got)
	}

	// A broken database is a server error, not a logout.
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if w := serve(custom, session.Token); w.Code != http.StatusInternalServerError || !json.Valid(w.Body.Bytes()) {
		t.Errorf("database failure: %d %q", w.Code, w.Body)
	}
}

func TestUserFromEmptyContext(t *testing.T) {
	t.Parallel()
	if _, ok := UserFromContext(t.Context()); ok {
		t.Error("found a user in an empty context")
	}
	if _, ok := SessionFromContext(t.Context()); ok {
		t.Error("found a session in an empty context")
	}
}

func responseCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies, want 1", len(cookies))
	}
	return cookies[0]
}

func TestSessionCookies(t *testing.T) {
	t.Parallel()
	plain := func() *http.Request { return httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil) }
	withTLS := plain()
	withTLS.TLS = &tls.ConnectionState{}
	forwarded := func(proto string) *http.Request {
		r := plain()
		r.Header.Set("X-Forwarded-Proto", proto)
		return r
	}

	for name, tc := range map[string]struct {
		request *http.Request
		secure  bool
	}{
		"plain HTTP":      {plain(), false},
		"TLS":             {withTLS, true},
		"forwarded https": {forwarded("https"), true},
		"forwarded HTTPS": {forwarded("HTTPS"), true},
		"proxy chain":     {forwarded("https, http"), true},
		"forwarded http":  {forwarded("http"), false},
	} {
		expiresAt := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
		set := httptest.NewRecorder()
		SetSessionCookie(set, tc.request, "tok", expiresAt)
		cleared := httptest.NewRecorder()
		ClearSessionCookie(cleared, tc.request)

		got, gone := responseCookie(t, set), responseCookie(t, cleared)
		for _, c := range []*http.Cookie{got, gone} {
			if c.Name != CookieName || c.Path != "/" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure != tc.secure {
				t.Errorf("%s: cookie attributes = %s", name, c)
			}
		}
		if got.Value != "tok" || !got.Expires.Equal(expiresAt) || got.MaxAge < 3590 || got.MaxAge > 3600 {
			t.Errorf("%s: session cookie = %s", name, got)
		}
		if gone.Value != "" || gone.MaxAge != -1 || !gone.Expires.Before(time.Now()) {
			t.Errorf("%s: cleared cookie = %s", name, gone)
		}
	}

	w := httptest.NewRecorder()
	SetSessionCookie(w, plain(), "tok", time.Now().Add(-time.Minute))
	if c := responseCookie(t, w); c.MaxAge != -1 {
		t.Errorf("expired session: MaxAge = %d, want -1", c.MaxAge)
	}
}

func TestTokenFromRequest(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if _, ok := TokenFromRequest(r); ok {
		t.Error("token found without cookie")
	}
	r.AddCookie(&http.Cookie{Name: CookieName, Value: "abc"})
	if token, ok := TokenFromRequest(r); !ok || token != "abc" {
		t.Errorf("TokenFromRequest = %q, %v", token, ok)
	}
}

func TestSetLanguage(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	svc, _ := newTestService(t, Options{})
	user := setupAdmin(t, svc)
	if user.Language != "" {
		t.Errorf("a new account has the language %q", user.Language)
	}
	session := login(t, svc)
	for _, language := range []string{"cs", "en", ""} {
		if err := svc.SetLanguage(ctx, user.ID, language); err != nil {
			t.Fatalf("SetLanguage(%q): %v", language, err)
		}
		got, err := svc.Authenticate(ctx, session.Token)
		if err != nil || got.Language != language {
			t.Errorf("after SetLanguage(%q): language %q, err %v", language, got.Language, err)
		}
	}
	// What the next login tells the UI.
	if err := svc.SetLanguage(ctx, user.ID, "cs"); err != nil {
		t.Fatal(err)
	}
	if again := login(t, svc); again.User.Language != "cs" {
		t.Errorf("login: language %q", again.User.Language)
	}

	for _, language := range []string{"de", "CS", "cs-CZ", " cs", "../cs"} {
		if err := svc.SetLanguage(ctx, user.ID, language); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("SetLanguage(%q): err = %v, want ErrInvalidInput", language, err)
		}
	}
	if err := svc.SetLanguage(ctx, "nobody", "cs"); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("unknown user: err = %v, want ErrUnauthorized", err)
	}
}
