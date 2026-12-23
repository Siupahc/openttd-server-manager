package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"openttd-server-manager/internal/auth"
)

// appCode returns the code an authenticator app shows for secret, offset time
// steps from now.
func appCode(t *testing.T, secret string, offset int64) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha1.New, key)
	if err := binary.Write(mac, binary.BigEndian, time.Now().Unix()/30+offset); err != nil {
		t.Fatal(err)
	}
	sum := mac.Sum(nil)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[sum[len(sum)-1]&0x0f:])&0x7fffffff%1_000_000)
}

func TestTwoFactorFlow(t *testing.T) {
	t.Parallel()
	var logs syncBuffer
	env := newTestEnv(t, testOptions{logger: newTextLogger(&logs), limit: LoginRateLimit{Burst: 100}})
	client := env.login(t)
	call := func(c *http.Client, path, payload string, status int, code string) string {
		t.Helper()
		method := http.MethodPost
		if payload == "" {
			method = http.MethodGet
		}
		resp, body := send(t, c, method, env.url+"/api/v1/auth/"+path, payload)
		if code != "" {
			expectError(t, resp, body, status, code)
		} else if resp.StatusCode != status {
			t.Fatalf("%s: status %d, want %d, body %s", path, resp.StatusCode, status, body)
		}
		return body
	}
	both := func(password, code string) string { return fmt.Sprintf(`{"password":%q,"code":%q}`, password, code) }
	signIn := func(code string) string {
		return fmt.Sprintf(`{"username":%q,"password":%q,"code":%q}`, testUser, testPassword, code)
	}

	// A second session, whose WebSocket has to be closed.
	other := env.client(t)
	call(other, "login", signIn(""), http.StatusOK, "")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, _, err := dialWS(ctx, env, other)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()

	if body := call(client, "me", "", http.StatusOK, ""); !strings.Contains(body, `"twoFactorEnabled":false`) {
		t.Errorf("me = %s", body)
	}
	// Wrong passwords and codes must not look like an expired session.
	call(client, "2fa/enable", `{"code":"123456"}`, http.StatusConflict, CodeConflict)
	call(client, "2fa/disable", both(testPassword, "123456"), http.StatusConflict, CodeConflict)
	call(client, "2fa/prepare", `{"password":"wrong-password"}`, http.StatusForbidden, CodeInvalidCredentials)
	setup := decode[auth.TwoFactorSetup](t, call(client, "2fa/prepare", `{"password":"`+testPassword+`"}`, http.StatusOK, ""))
	body := call(client, "2fa/enable", `{"code":"nope"}`, http.StatusForbidden, CodeInvalidCode)
	if !strings.Contains(body, "UTC") {
		t.Errorf("the clock of the manager is missing: %s", body)
	}

	// The current time step, which leaves the next one for the login below.
	recovery := decode[RecoveryCodesResponse](t,
		call(client, "2fa/enable", `{"code":"`+appCode(t, setup.Secret, 0)+`"}`, http.StatusOK, "")).RecoveryCodes
	call(client, "2fa/prepare", `{"password":"`+testPassword+`"}`, http.StatusConflict, CodeConflict)
	if body := call(client, "me", "", http.StatusOK, ""); !strings.Contains(body, `"twoFactorEnabled":true`) {
		t.Errorf("me = %s", body)
	}
	call(other, "me", "", http.StatusUnauthorized, CodeUnauthorized)
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			break // closed; the messages before it do not matter
		}
	}
	if ctx.Err() != nil {
		t.Error("the WebSocket of the revoked session stayed open")
	}

	resp, body := send(t, other, http.MethodPost, env.url+"/api/v1/auth/login", signIn(""))
	expectError(t, resp, body, http.StatusUnauthorized, CodeTwoFactorRequired)
	if len(resp.Cookies()) != 0 {
		t.Errorf("a session was opened without the code: %v", resp.Cookies())
	}
	call(other, "login", signIn("nope"), http.StatusUnauthorized, CodeInvalidCode)
	call(other, "login", signIn(appCode(t, setup.Secret, 1)), http.StatusOK, "")
	call(other, "login", signIn(recovery[0]), http.StatusOK, "")
	call(other, "login", signIn(recovery[0]), http.StatusUnauthorized, CodeInvalidCode)

	if status := decode[auth.TwoFactorStatus](t, call(client, "2fa", "", http.StatusOK, "")); status != (auth.TwoFactorStatus{Enabled: true, RecoveryCodesLeft: 9}) {
		t.Errorf("status = %+v", status)
	}
	call(client, "2fa/recovery-codes", both(testPassword, ""), http.StatusForbidden, CodeTwoFactorRequired)
	renewed := decode[RecoveryCodesResponse](t,
		call(client, "2fa/recovery-codes", both(testPassword, recovery[1]), http.StatusOK, "")).RecoveryCodes
	call(client, "2fa/disable", both(testPassword, recovery[2]), http.StatusForbidden, CodeInvalidCode)
	call(client, "2fa/disable", both("wrong-password", renewed[0]), http.StatusForbidden, CodeInvalidCredentials)
	call(client, "2fa/disable", both(testPassword, renewed[0]), http.StatusNoContent, "")
	call(other, "login", signIn(""), http.StatusOK, "")

	out := logs.String()
	for _, secret := range []string{testPassword, setup.Secret, recovery[0], renewed[0]} {
		if strings.Contains(out, secret) {
			t.Errorf("logs contain a secret: %q", secret)
		}
	}
}

func TestTwoFactorLimits(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{limit: LoginRateLimit{Burst: 20}})
	client := env.login(t)
	prepare := func(password string) (*http.Response, string) {
		return send(t, client, http.MethodPost, env.url+"/api/v1/auth/2fa/prepare", `{"password":"`+password+`"}`)
	}
	_, body := prepare(testPassword)
	setup := decode[auth.TwoFactorSetup](t, body)
	used := appCode(t, setup.Secret, 0)
	resp, body := send(t, client, http.MethodPost, env.url+"/api/v1/auth/2fa/enable", `{"code":"`+used+`"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("enable: %s", body)
	}

	// The code just used is as good as a wrong one.
	login := `{"username":"` + testUser + `","password":"` + testPassword + `","code":"` + used + `"}`
	for range 5 {
		resp, body = send(t, client, http.MethodPost, env.url+"/api/v1/auth/login", login)
		expectError(t, resp, body, http.StatusUnauthorized, CodeInvalidCode)
	}
	resp, body = send(t, client, http.MethodPost, env.url+"/api/v1/auth/login", login)
	expectError(t, resp, body, http.StatusTooManyRequests, CodeRateLimited)
	if resp.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After header")
	}

	// A session cannot be used to guess the password without limit either.
	for range 20 {
		resp, body = prepare("wrong-password")
	}
	expectError(t, resp, body, http.StatusTooManyRequests, CodeRateLimited)
}
