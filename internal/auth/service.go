package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
)

// RoleAdmin is the role of the account created during setup.
const RoleAdmin = "admin"

// DefaultSessionTTL is the session lifetime used when Options.SessionTTL is zero.
const DefaultSessionTTL = 7 * 24 * time.Hour

// Accepted credential lengths, in bytes.
const (
	MinUsernameLength = 3
	MaxUsernameLength = 64
	MinPasswordLength = 8
	MaxPasswordLength = 128
)

const (
	idBytes    = 16
	tokenBytes = 32
	// maxConcurrentHashes bounds the memory that unauthenticated requests can
	// make Argon2id allocate at once (64 MiB per computation).
	maxConcurrentHashes = 4
)

// Errors returned by Service. Match them with errors.Is.
var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrUnauthorized       = errors.New("unauthorized")
	ErrAlreadyConfigured  = errors.New("an account is already configured")
	ErrInvalidInput       = errors.New("invalid input")
)

// User is an account, without its password hash.
type User struct {
	ID        string    `json:"id"`
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// TwoFactorEnabled tells whether signing in takes a code too.
	TwoFactorEnabled bool `json:"twoFactorEnabled"`
	// Language is the language of the UI the user chose, one of Languages.
	// Empty means none: the UI then follows the browser.
	Language string `json:"language"`
}

// Session is a freshly created login session.
type Session struct {
	// Token is the raw secret to hand to the client. Only its digest is stored,
	// and it is excluded from JSON so that it travels in the cookie only.
	Token     string    `json:"-"`
	ExpiresAt time.Time `json:"expiresAt"`
	User      User      `json:"user"`
}

// SessionInfo describes a valid session. It carries no secret: TokenHash is the
// stored digest of the token, which identifies the session without granting it.
type SessionInfo struct {
	TokenHash string
	ExpiresAt time.Time
	User      User
}

// Options configures a Service. The zero value selects the defaults.
type Options struct {
	SessionTTL time.Duration    // defaults to DefaultSessionTTL
	Logger     *slog.Logger     // defaults to slog.Default()
	Now        func() time.Time // defaults to time.Now
	// HashParams overrides the Argon2id cost parameters (intended for fast
	// integration tests). Nil selects the production defaults.
	HashParams *ArgonParams
}

// Service manages accounts and sessions. It is safe for concurrent use.
//
// Usernames are case-insensitive: they are trimmed and lowercased both when an
// account is created and when it is looked up, so "Admin" and "admin" name the
// same account and User.Username is always lowercase.
type Service struct {
	db         *sql.DB
	ttl        time.Duration
	log        *slog.Logger
	now        func() time.Time
	hashParams ArgonParams
	dummyHash  string
	hashSlots  chan struct{}

	codeMu sync.Mutex
	// codeAttempts holds the recent failed attempts at app codes by user ID.
	codeAttempts map[string][]time.Time
}

// NewService returns a Service backed by a migrated database.
func NewService(db *sql.DB, opts Options) (*Service, error) {
	if db == nil {
		return nil, errors.New("new auth service: nil database")
	}
	if opts.SessionTTL < 0 {
		return nil, fmt.Errorf("new auth service: negative session TTL %s", opts.SessionTTL)
	}
	if opts.SessionTTL == 0 {
		opts.SessionTTL = DefaultSessionTTL
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}

	hashParams := defaultArgonParams()
	if opts.HashParams != nil {
		if err := opts.HashParams.validate(); err != nil {
			return nil, fmt.Errorf("new auth service: %w", err)
		}
		hashParams = *opts.HashParams
	}

	// Logins for unknown users are verified against this hash so that they take
	// as long as logins with a wrong password.
	secret, err := randomBytes(tokenBytes)
	if err != nil {
		return nil, fmt.Errorf("new auth service: %w", err)
	}
	dummy, err := hashPasswordWith(string(secret), hashParams)
	if err != nil {
		return nil, fmt.Errorf("new auth service: compute dummy hash: %w", err)
	}

	return &Service{
		db:         db,
		ttl:        opts.SessionTTL,
		log:        opts.Logger,
		now:        opts.Now,
		hashParams: hashParams,
		dummyHash:  dummy,
		hashSlots:  make(chan struct{}, maxConcurrentHashes),

		codeAttempts: make(map[string][]time.Time),
	}, nil
}

// NormalizeUsername trims and validates username and returns its canonical,
// lowercase form. Errors wrap ErrInvalidInput.
func NormalizeUsername(username string) (string, error) {
	name := strings.TrimSpace(username)
	if len(name) < MinUsernameLength || len(name) > MaxUsernameLength {
		return "", fmt.Errorf("%w: username must be %d to %d characters", ErrInvalidInput, MinUsernameLength, MaxUsernameLength)
	}
	// Validate before lowercasing: some non-ASCII runes lowercase to ASCII.
	for _, r := range name {
		if !isUsernameRune(r) {
			return "", fmt.Errorf("%w: username may only contain letters, digits, '.', '_' and '-'", ErrInvalidInput)
		}
	}
	return strings.ToLower(name), nil
}

func isUsernameRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
		r == '.' || r == '_' || r == '-'
}

// ValidatePassword checks the length of password, which is never trimmed.
// Errors wrap ErrInvalidInput.
func ValidatePassword(password string) error {
	if len(password) < MinPasswordLength || len(password) > MaxPasswordLength {
		return fmt.Errorf("%w: password must be %d to %d bytes", ErrInvalidInput, MinPasswordLength, MaxPasswordLength)
	}
	return nil
}

// NeedsSetup reports whether no account exists yet.
func (s *Service) NeedsSetup(ctx context.Context) (bool, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return false, fmt.Errorf("count users: %w", err)
	}
	return count == 0, nil
}

// SetupAdmin creates the first account. It returns ErrAlreadyConfigured if any
// account exists and an error wrapping ErrInvalidInput for bad credentials.
func (s *Service) SetupAdmin(ctx context.Context, username, password string) (user User, err error) {
	name, err := NormalizeUsername(username)
	if err != nil {
		return User{}, err
	}
	if err := ValidatePassword(password); err != nil {
		return User{}, err
	}

	// Cheap early exit that avoids hashing; the check inside the transaction
	// below is the authoritative one.
	needed, err := s.NeedsSetup(ctx)
	if err != nil {
		return User{}, fmt.Errorf("setup admin: %w", err)
	}
	if !needed {
		return User{}, ErrAlreadyConfigured
	}

	// Hash outside the transaction, which holds the only database connection.
	hash, err := s.hashPassword(ctx, password)
	if err != nil {
		return User{}, fmt.Errorf("setup admin: %w", err)
	}
	id, err := newID()
	if err != nil {
		return User{}, fmt.Errorf("setup admin: %w", err)
	}
	now := s.timestamp()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("setup admin: begin transaction: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("setup admin: rollback: %w", rbErr))
		}
	}()

	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return User{}, fmt.Errorf("setup admin: count users: %w", err)
	}
	if count > 0 {
		return User{}, ErrAlreadyConfigured
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO users (id, username, password_hash, role, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, name, hash, RoleAdmin, formatTime(now), formatTime(now),
	); err != nil {
		return User{}, fmt.Errorf("setup admin: insert user: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("setup admin: commit: %w", err)
	}

	s.log.InfoContext(ctx, "admin account created", "username", name)
	return User{ID: id, Username: name, Role: RoleAdmin, CreatedAt: now, UpdatedAt: now}, nil
}

// Bootstrap creates the admin account from startup configuration. It does
// nothing when both values are empty or when an account already exists, and
// fails when only one of them is set.
func (s *Service) Bootstrap(ctx context.Context, username, password string) error {
	switch {
	case username == "" && password == "":
		return nil
	case username == "":
		return fmt.Errorf("bootstrap admin: %w: a password was provided without a username", ErrInvalidInput)
	case password == "":
		return fmt.Errorf("bootstrap admin: %w: a username was provided without a password", ErrInvalidInput)
	}

	needed, err := s.NeedsSetup(ctx)
	if err != nil {
		return fmt.Errorf("bootstrap admin: %w", err)
	}
	if needed {
		_, err = s.SetupAdmin(ctx, username, password)
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrAlreadyConfigured) {
			return fmt.Errorf("bootstrap admin: %w", err)
		}
	}
	s.log.InfoContext(ctx, "admin bootstrap skipped: an account already exists")
	return nil
}

// Login checks the credentials and opens a new session. Unknown users and wrong
// passwords both yield ErrInvalidCredentials. Once the password is right, an
// account with two-factor authentication answers ErrCodeRequired for an empty
// code, ErrInvalidCode for a wrong one and ErrTooManyCodes after too many.
func (s *Service) Login(ctx context.Context, username, password, code string) (Session, error) {
	// Rejected regardless of the username, so this reveals nothing about it.
	if password == "" || len(password) > MaxPasswordLength {
		return Session{}, ErrInvalidCredentials
	}

	user, hash, found, err := s.findUser(ctx, username)
	if err != nil {
		return Session{}, fmt.Errorf("login: %w", err)
	}
	if !found {
		hash = s.dummyHash
	}
	match, err := s.verifyPassword(ctx, password, hash)
	if err != nil {
		return Session{}, fmt.Errorf("login: %w", err)
	}
	if !found || !match {
		return Session{}, ErrInvalidCredentials
	}
	user.TwoFactorEnabled, err = s.checkSecondFactor(ctx, user.ID, code)
	if err != nil {
		return Session{}, fmt.Errorf("login: %w", err)
	}

	secret, err := randomBytes(tokenBytes)
	if err != nil {
		return Session{}, fmt.Errorf("login: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(secret)
	id, err := newID()
	if err != nil {
		return Session{}, fmt.Errorf("login: %w", err)
	}
	now := s.timestamp()
	expiresAt := now.Add(s.ttl).Truncate(time.Second)
	// If two-factor authentication was turned on since the check, which ends all
	// other sessions, one opened with the password alone must not slip through.
	opened, err := affected(s.db.ExecContext(ctx,
		`INSERT INTO sessions (id, user_id, token_hash, expires_at, created_at)
		 SELECT ?, id, ?, ?, ? FROM users WHERE id = ? AND (totp_secret = '' OR ?)`,
		id, HashToken(token), formatTime(expiresAt), formatTime(now), user.ID, user.TwoFactorEnabled))
	if err != nil {
		return Session{}, fmt.Errorf("login: insert session: %w", err)
	}
	if !opened {
		return Session{}, fmt.Errorf("login: %w", ErrCodeRequired)
	}
	return Session{Token: token, ExpiresAt: expiresAt, User: user}, nil
}

// findUser looks an account up by username. A name that could never have been
// registered is reported as not found.
func (s *Service) findUser(ctx context.Context, username string) (user User, passwordHash string, found bool, err error) {
	name, err := NormalizeUsername(username)
	if err != nil {
		return User{}, "", false, nil
	}
	var createdAt, updatedAt string
	err = s.db.QueryRowContext(ctx,
		`SELECT id, username, role, created_at, updated_at, totp_secret <> '', language, password_hash FROM users WHERE username = ?`, name,
	).Scan(&user.ID, &user.Username, &user.Role, &createdAt, &updatedAt, &user.TwoFactorEnabled, &user.Language, &passwordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, "", false, nil
	}
	if err != nil {
		return User{}, "", false, fmt.Errorf("query user: %w", err)
	}
	if err := user.parseTimes(createdAt, updatedAt); err != nil {
		return User{}, "", false, err
	}
	return user, passwordHash, true, nil
}

// Authenticate returns the owner of the session identified by rawToken. It
// fails like AuthenticateSession.
func (s *Service) Authenticate(ctx context.Context, rawToken string) (User, error) {
	info, err := s.AuthenticateSession(ctx, rawToken)
	if err != nil {
		return User{}, err
	}
	return info.User, nil
}

// AuthenticateSession returns the session identified by rawToken. Unknown and
// expired tokens yield ErrUnauthorized; expired sessions are deleted.
func (s *Service) AuthenticateSession(ctx context.Context, rawToken string) (SessionInfo, error) {
	if rawToken == "" {
		return SessionInfo{}, ErrUnauthorized
	}
	tokenHash := HashToken(rawToken)

	var user User
	var sessionID, expires, createdAt, updatedAt string
	err := s.db.QueryRowContext(ctx,
		`SELECT s.id, s.expires_at, u.id, u.username, u.role, u.created_at, u.updated_at, u.totp_secret <> '', u.language
		   FROM sessions s
		   JOIN users u ON u.id = s.user_id
		  WHERE s.token_hash = ?`, tokenHash,
	).Scan(&sessionID, &expires, &user.ID, &user.Username, &user.Role, &createdAt, &updatedAt, &user.TwoFactorEnabled, &user.Language)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionInfo{}, ErrUnauthorized
	}
	if err != nil {
		return SessionInfo{}, fmt.Errorf("authenticate: query session: %w", err)
	}

	expiresAt, err := time.Parse(time.RFC3339, expires)
	if err != nil {
		return SessionInfo{}, fmt.Errorf("authenticate: parse session expiry: %w", err)
	}
	if !expiresAt.After(s.now()) {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, sessionID); err != nil {
			// The session is unusable either way; pruning will retry the delete.
			s.log.WarnContext(ctx, "delete expired session", "error", err)
		}
		return SessionInfo{}, ErrUnauthorized
	}
	if err := user.parseTimes(createdAt, updatedAt); err != nil {
		return SessionInfo{}, fmt.Errorf("authenticate: %w", err)
	}
	return SessionInfo{TokenHash: tokenHash, ExpiresAt: expiresAt, User: user}, nil
}

// Languages are the languages of the UI a user can choose, English first.
var Languages = []string{"en", "cs"}

// SetLanguage records the language of the UI a user chose: one of Languages, or
// the empty string to follow the browser again. Another value yields an error
// wrapping ErrInvalidInput, and an unknown user ErrUnauthorized.
func (s *Service) SetLanguage(ctx context.Context, userID, language string) error {
	if language != "" && !slices.Contains(Languages, language) {
		return fmt.Errorf("%w: language must be one of %s", ErrInvalidInput, strings.Join(Languages, ", "))
	}
	changed, err := affected(s.db.ExecContext(ctx,
		`UPDATE users SET language = ?, updated_at = ? WHERE id = ?`, language, formatTime(s.timestamp()), userID))
	if err != nil {
		return fmt.Errorf("set language: %w", err)
	}
	if !changed {
		return ErrUnauthorized
	}
	return nil
}

// Logout ends the session identified by rawToken. Unknown tokens are ignored.
func (s *Service) Logout(ctx context.Context, rawToken string) error {
	if rawToken == "" {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, HashToken(rawToken)); err != nil {
		return fmt.Errorf("logout: delete session: %w", err)
	}
	return nil
}

// PruneExpiredSessions deletes all expired sessions and returns their number.
func (s *Service) PruneExpiredSessions(ctx context.Context) (int64, error) {
	// RFC 3339 UTC strings of equal precision sort chronologically.
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, formatTime(s.timestamp()))
	if err != nil {
		return 0, fmt.Errorf("prune expired sessions: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune expired sessions: count rows: %w", err)
	}
	return n, nil
}

func (s *Service) hashPassword(ctx context.Context, password string) (string, error) {
	release, err := s.acquireHashSlot(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	return hashPasswordWith(password, s.hashParams)
}

func (s *Service) verifyPassword(ctx context.Context, password, encoded string) (bool, error) {
	release, err := s.acquireHashSlot(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	return VerifyPassword(password, encoded)
}

func (s *Service) acquireHashSlot(ctx context.Context) (release func(), err error) {
	select {
	case s.hashSlots <- struct{}{}:
		return func() { <-s.hashSlots }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for password hashing: %w", ctx.Err())
	}
}

// timestamp returns the current time at the precision stored in the database.
func (s *Service) timestamp() time.Time {
	return s.now().UTC().Truncate(time.Second)
}

func (u *User) parseTimes(createdAt, updatedAt string) error {
	var err error
	if u.CreatedAt, err = time.Parse(time.RFC3339, createdAt); err != nil {
		return fmt.Errorf("parse user creation time: %w", err)
	}
	if u.UpdatedAt, err = time.Parse(time.RFC3339, updatedAt); err != nil {
		return fmt.Errorf("parse user update time: %w", err)
	}
	return nil
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// HashToken returns the digest under which the session of the raw token is
// stored. It matches SessionInfo.TokenHash.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("read random bytes: %w", err)
	}
	return b, nil
}

func newID() (string, error) {
	b, err := randomBytes(idBytes)
	if err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	return hex.EncodeToString(b), nil
}
