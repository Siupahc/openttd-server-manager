package auth

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// codeAt returns the code an authenticator app shows for secret at t.
func codeAt(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	key, err := totpBase32.DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	return totpCode(key, at.Unix()/totpPeriod)
}

// wrongCode returns a well-formed code that is not valid around t.
func wrongCode(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	var valid []string
	for skew := -totpSkew; skew <= totpSkew; skew++ {
		valid = append(valid, codeAt(t, secret, at.Add(time.Duration(skew)*totpPeriod*time.Second)))
	}
	for _, code := range []string{"000000", "000001", "000002", "000003"} {
		if !slices.Contains(valid, code) {
			return code
		}
	}
	t.Fatal("no wrong code left")
	return ""
}

type twoFactorEnv struct {
	*Service
	clock    *clock
	user     User
	session  Session
	secret   string
	recovery []string
}

// newTwoFactorEnv returns an account with two-factor authentication, one
// session and a fresh time step.
func newTwoFactorEnv(t *testing.T) *twoFactorEnv {
	t.Helper()
	c := &clock{now: time.Unix(1_700_000_010, 0)}
	svc, _ := newTestService(t, Options{Now: c.Now})
	env := &twoFactorEnv{Service: svc, clock: c, user: setupAdmin(t, svc)}
	env.session = login(t, svc)
	setup, err := svc.PrepareTwoFactor(t.Context(), env.user.ID, testPassword)
	if err != nil {
		t.Fatalf("PrepareTwoFactor: %v", err)
	}
	env.secret = setup.Secret
	env.recovery, _, err = svc.EnableTwoFactor(t.Context(), env.user.ID, env.code(t), HashToken(env.session.Token))
	if err != nil {
		t.Fatalf("EnableTwoFactor: %v", err)
	}
	c.Advance(totpPeriod * time.Second)
	return env
}

func (e *twoFactorEnv) code(t *testing.T) string {
	t.Helper()
	return codeAt(t, e.secret, e.clock.Now())
}

func (e *twoFactorEnv) expectLogin(t *testing.T, code string, want error) {
	t.Helper()
	session, err := e.Login(t.Context(), "admin", testPassword, code)
	if !errors.Is(err, want) || (err == nil) != (session.Token != "") {
		t.Errorf("Login(code %q) = %+v, %v; want %v", code, session, err, want)
	}
}

func TestTOTPMatchesRFC6238(t *testing.T) {
	t.Parallel()
	key := []byte("12345678901234567890")
	for unix, want := range map[int64]string{
		59:          "287082",
		1111111109:  "081804",
		1111111111:  "050471",
		1234567890:  "005924",
		2000000000:  "279037",
		20000000000: "353130",
	} {
		if got := totpCode(key, unix/totpPeriod); got != want {
			t.Errorf("code at %d = %s, want %s", unix, got, want)
		}
	}
}

func TestMatchTOTPToleratesOneStep(t *testing.T) {
	t.Parallel()
	secret, err := newTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_010, 0)
	code := codeAt(t, secret, now)
	for skew, want := range map[int]bool{-2: false, -1: true, 0: true, 1: true, 2: false} {
		step, ok, err := matchTOTP(secret, code, now.Add(time.Duration(skew)*totpPeriod*time.Second))
		if err != nil || ok != want {
			t.Errorf("skew %d: ok = %v, %v; want %v", skew, ok, err, want)
		}
		if ok && step != now.Unix()/totpPeriod {
			t.Errorf("skew %d: step = %d", skew, step)
		}
	}
	if _, _, err := matchTOTP("not base32!", code, now); err == nil {
		t.Error("corrupted secret: expected an error")
	}
}

func TestTOTPURI(t *testing.T) {
	t.Parallel()
	uri := totpURI("admin", "ABC234")
	if strings.Contains(uri, "+") {
		t.Errorf("%s contains a +", uri)
	}
	parsed, err := url.Parse(uri)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "otpauth" || parsed.Host != "totp" || parsed.Path != "/OpenTTD Server Manager:admin" ||
		parsed.Query().Get("secret") != "ABC234" || parsed.Query().Get("issuer") != totpIssuer {
		t.Errorf("uri = %s", uri)
	}
}

func TestEnableTwoFactor(t *testing.T) {
	t.Parallel()
	c := &clock{now: time.Unix(1_700_000_010, 0)}
	svc, conn := newTestService(t, Options{Now: c.Now})
	user := setupAdmin(t, svc)
	kept, other := login(t, svc), login(t, svc)
	ctx := t.Context()

	if _, _, err := svc.EnableTwoFactor(ctx, user.ID, "123456", ""); !errors.Is(err, ErrTwoFactorNotPrepared) {
		t.Errorf("enable without preparation: %v", err)
	}
	if _, err := svc.PrepareTwoFactor(ctx, user.ID, "wrong password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("prepare with a wrong password: %v", err)
	}
	stale, err := svc.PrepareTwoFactor(ctx, user.ID, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	setup, err := svc.PrepareTwoFactor(ctx, user.ID, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if setup.Secret == stale.Secret || len(setup.Secret) != 32 || !strings.Contains(setup.URI, setup.Secret) {
		t.Errorf("setup = %+v", setup)
	}

	// Nothing changes until a code confirms the secret.
	if _, _, err := svc.EnableTwoFactor(ctx, user.ID, wrongCode(t, setup.Secret, c.Now()), ""); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("enable with a wrong code: %v", err)
	}
	if status, err := svc.TwoFactorStatus(ctx, user.ID); err != nil || status != (TwoFactorStatus{}) {
		t.Errorf("status before = %+v, %v", status, err)
	}
	login(t, svc)

	code := codeAt(t, setup.Secret, c.Now())
	recovery, revoked, err := svc.EnableTwoFactor(ctx, user.ID, code[:3]+" "+code[3:], HashToken(kept.Token))
	if err != nil {
		t.Fatalf("EnableTwoFactor: %v", err)
	}
	if len(recovery) != recoveryCodeCount || !regexp.MustCompile(`^([A-Z2-7]{4}-){3}[A-Z2-7]{4}$`).MatchString(recovery[0]) {
		t.Errorf("recovery codes = %v", recovery)
	}
	if len(revoked) != 2 || !slices.Contains(revoked, HashToken(other.Token)) {
		t.Errorf("revoked = %v", revoked)
	}
	if _, err := svc.Authenticate(ctx, other.Token); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("other session: %v", err)
	}
	if got, err := svc.Authenticate(ctx, kept.Token); err != nil || !got.TwoFactorEnabled {
		t.Errorf("kept session = %+v, %v", got, err)
	}
	if status, err := svc.TwoFactorStatus(ctx, user.ID); err != nil || status != (TwoFactorStatus{true, recoveryCodeCount}) {
		t.Errorf("status after = %+v, %v", status, err)
	}

	var stored string
	if err := conn.QueryRowContext(ctx, `SELECT group_concat(code_hash) FROM recovery_codes`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, recovery[0]) || strings.Contains(stored, normalizeCode(recovery[0])) {
		t.Error("recovery codes are stored in plain text")
	}

	if _, err := svc.PrepareTwoFactor(ctx, user.ID, testPassword); !errors.Is(err, ErrTwoFactorEnabled) {
		t.Errorf("prepare again: %v", err)
	}
	if _, _, err := svc.EnableTwoFactor(ctx, user.ID, code, ""); !errors.Is(err, ErrTwoFactorEnabled) {
		t.Errorf("enable again: %v", err)
	}
	// The code that confirmed the setup is used up.
	if _, err := svc.Login(ctx, "admin", testPassword, code); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("login with the code of the setup: %v", err)
	}
}

// A setup left unfinished must not let a stolen session guess the code.
func TestEnableTwoFactorLimitsGuesses(t *testing.T) {
	t.Parallel()
	c := &clock{now: time.Unix(1_700_000_010, 0)}
	svc, _ := newTestService(t, Options{Now: c.Now})
	user := setupAdmin(t, svc)
	prepare := func() string {
		t.Helper()
		setup, err := svc.PrepareTwoFactor(t.Context(), user.ID, testPassword)
		if err != nil {
			t.Fatal(err)
		}
		return setup.Secret
	}
	enable := func(code string, want error) {
		t.Helper()
		if _, _, err := svc.EnableTwoFactor(t.Context(), user.ID, code, ""); !errors.Is(err, want) {
			t.Errorf("enable: %v, want %v", err, want)
		}
	}

	secret := prepare()
	for range maxCodeFailures {
		enable(wrongCode(t, secret, c.Now()), ErrInvalidCode)
	}
	enable(codeAt(t, secret, c.Now()), ErrTooManyCodes)
	c.Advance(codeFailureWindow)
	enable(codeAt(t, secret, c.Now()), ErrTwoFactorNotPrepared)

	// The owner starts over with the password.
	enable(codeAt(t, prepare(), c.Now()), nil)
}

func TestLoginWithTwoFactor(t *testing.T) {
	t.Parallel()
	env := newTwoFactorEnv(t)

	// Nothing about the second factor is told without the right password.
	for _, code := range []string{"", env.code(t), env.recovery[0]} {
		if _, err := env.Login(t.Context(), "admin", "wrong password", code); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("wrong password with code %q: %v", code, err)
		}
	}

	env.expectLogin(t, "", ErrCodeRequired)
	env.expectLogin(t, " - ", ErrCodeRequired)
	env.expectLogin(t, wrongCode(t, env.secret, env.clock.Now()), ErrInvalidCode)
	code := env.code(t)
	env.expectLogin(t, code, nil)
	env.expectLogin(t, code, ErrInvalidCode) // each code works once
	env.clock.Advance(totpPeriod * time.Second)
	env.expectLogin(t, code, ErrInvalidCode) // still within the tolerance
	env.expectLogin(t, env.code(t), nil)
}

func TestTwoFactorCodeWorksOnceConcurrently(t *testing.T) {
	t.Parallel()
	env := newTwoFactorEnv(t)
	code := env.code(t)
	var mu sync.Mutex
	var successes int
	var wg sync.WaitGroup
	for range maxCodeFailures {
		wg.Go(func() {
			if _, err := env.Login(t.Context(), "admin", testPassword, code); err == nil {
				mu.Lock()
				successes++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if successes != 1 {
		t.Errorf("%d logins with one code, want 1", successes)
	}
}

func TestTwoFactorCodeLimit(t *testing.T) {
	t.Parallel()
	env := newTwoFactorEnv(t)
	wrong := func() string { return wrongCode(t, env.secret, env.clock.Now()) }

	// A valid code clears the failures before it.
	for range maxCodeFailures - 1 {
		env.expectLogin(t, wrong(), ErrInvalidCode)
	}
	env.expectLogin(t, env.code(t), nil)
	env.clock.Advance(totpPeriod * time.Second)

	for range maxCodeFailures {
		env.expectLogin(t, wrong(), ErrInvalidCode)
	}
	_, err := env.Login(t.Context(), "admin", testPassword, env.code(t))
	var limit *CodeLimitError
	if !errors.As(err, &limit) || !errors.Is(err, ErrTooManyCodes) || limit.RetryAfter != codeFailureWindow {
		t.Errorf("login over the limit: %v (%+v)", err, limit)
	}
	// Asking for the code is not an attempt, and recovery codes still work: the
	// owner cannot be kept out.
	env.expectLogin(t, "", ErrCodeRequired)
	env.expectLogin(t, env.recovery[0], nil)
	// That also makes the app usable again.
	env.expectLogin(t, env.code(t), nil)

	env.clock.Advance(totpPeriod * time.Second)
	for range maxCodeFailures {
		env.expectLogin(t, wrong(), ErrInvalidCode)
	}
	env.expectLogin(t, env.code(t), ErrTooManyCodes)
	env.clock.Advance(codeFailureWindow)
	env.expectLogin(t, env.code(t), nil)
}

func TestRecoveryCodes(t *testing.T) {
	t.Parallel()
	env := newTwoFactorEnv(t)
	left := func(want int) {
		t.Helper()
		status, err := env.TwoFactorStatus(t.Context(), env.user.ID)
		if err != nil || !status.Enabled || status.RecoveryCodesLeft != want {
			t.Errorf("status = %+v, %v; want %d codes", status, err, want)
		}
	}

	env.expectLogin(t, strings.ToLower(strings.ReplaceAll(env.recovery[0], "-", " ")), nil)
	env.expectLogin(t, env.recovery[0], ErrInvalidCode)
	env.expectLogin(t, "AAAA-AAAA-AAAA-AAAA", ErrInvalidCode)
	left(recoveryCodeCount - 1)

	if _, err := env.RegenerateRecoveryCodes(t.Context(), env.user.ID, "wrong password", env.code(t)); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("regenerate with a wrong password: %v", err)
	}
	if _, err := env.RegenerateRecoveryCodes(t.Context(), env.user.ID, testPassword, ""); !errors.Is(err, ErrCodeRequired) {
		t.Errorf("regenerate without a code: %v", err)
	}
	left(recoveryCodeCount - 1)
	codes, err := env.RegenerateRecoveryCodes(t.Context(), env.user.ID, testPassword, env.code(t))
	if err != nil {
		t.Fatalf("RegenerateRecoveryCodes: %v", err)
	}
	left(recoveryCodeCount)
	env.expectLogin(t, env.recovery[1], ErrInvalidCode)
	env.expectLogin(t, codes[1], nil)
}

func TestDisableTwoFactor(t *testing.T) {
	t.Parallel()
	env := newTwoFactorEnv(t)
	ctx := t.Context()
	if err := env.DisableTwoFactor(ctx, env.user.ID, "wrong password", env.code(t)); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("disable with a wrong password: %v", err)
	}
	if err := env.DisableTwoFactor(ctx, env.user.ID, testPassword, wrongCode(t, env.secret, env.clock.Now())); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("disable with a wrong code: %v", err)
	}
	env.expectLogin(t, "", ErrCodeRequired)
	if err := env.DisableTwoFactor(ctx, env.user.ID, testPassword, env.recovery[0]); err != nil {
		t.Fatalf("DisableTwoFactor: %v", err)
	}
	env.expectLogin(t, "", nil)
	if status, err := env.TwoFactorStatus(ctx, env.user.ID); err != nil || status != (TwoFactorStatus{}) {
		t.Errorf("status = %+v, %v", status, err)
	}
	if err := env.DisableTwoFactor(ctx, env.user.ID, testPassword, "123456"); !errors.Is(err, ErrTwoFactorNotEnabled) {
		t.Errorf("disable again: %v", err)
	}
}

func TestResetTwoFactor(t *testing.T) {
	t.Parallel()
	env := newTwoFactorEnv(t)
	if err := env.ResetTwoFactor(t.Context(), "nobody"); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("unknown user: %v", err)
	}
	if err := env.ResetTwoFactor(t.Context(), "Admin"); err != nil {
		t.Fatalf("ResetTwoFactor: %v", err)
	}
	env.expectLogin(t, "", nil)
	if err := env.ResetTwoFactor(t.Context(), "admin"); !errors.Is(err, ErrTwoFactorNotEnabled) {
		t.Errorf("nothing to reset: %v", err)
	}
}
