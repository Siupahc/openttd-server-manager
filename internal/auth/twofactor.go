package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	recoveryCodeCount = 10
	// recoveryCodeBytes gives codes that cannot be guessed, so that a plain
	// digest protects them in the database and they need no attempt limit.
	recoveryCodeBytes = 10
	recoveryCodeGroup = 4

	// Wrong app codes accepted per account within codeFailureWindow. That leaves
	// someone who knows the password a chance of about 1 in 700 per day. A
	// prepared secret is dropped after as many.
	maxCodeFailures   = 5
	codeFailureWindow = 15 * time.Minute
)

// Errors of two-factor authentication. Match them with errors.Is.
var (
	ErrCodeRequired         = errors.New("two-factor code required")
	ErrInvalidCode          = errors.New("invalid two-factor code")
	ErrTooManyCodes         = errors.New("too many wrong two-factor codes")
	ErrTwoFactorEnabled     = errors.New("two-factor authentication is already enabled")
	ErrTwoFactorNotEnabled  = errors.New("two-factor authentication is not enabled")
	ErrTwoFactorNotPrepared = errors.New("two-factor setup has not been started")
	ErrUserNotFound         = errors.New("no such user")
)

// CodeLimitError reports that an account has to wait before it can try another
// app code. It matches ErrTooManyCodes.
type CodeLimitError struct{ RetryAfter time.Duration }

func (e *CodeLimitError) Error() string { return ErrTooManyCodes.Error() }

// Is implements the interface of errors.Is.
func (e *CodeLimitError) Is(target error) bool { return target == ErrTooManyCodes }

// TwoFactorStatus describes the two-factor authentication of an account.
type TwoFactorStatus struct {
	Enabled           bool `json:"enabled"`
	RecoveryCodesLeft int  `json:"recoveryCodesLeft"`
}

// TwoFactorSetup is what an authenticator app needs to generate codes.
type TwoFactorSetup struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
}

// TwoFactorStatus returns the state of the account userID.
func (s *Service) TwoFactorStatus(ctx context.Context, userID string) (TwoFactorStatus, error) {
	var status TwoFactorStatus
	err := s.db.QueryRowContext(ctx,
		`SELECT totp_secret <> '', (SELECT COUNT(*) FROM recovery_codes WHERE user_id = users.id)
		   FROM users WHERE id = ?`, userID,
	).Scan(&status.Enabled, &status.RecoveryCodesLeft)
	if err != nil {
		return TwoFactorStatus{}, fmt.Errorf("two-factor status: %w", err)
	}
	return status, nil
}

// PrepareTwoFactor generates a new secret for the account, which takes effect
// once EnableTwoFactor confirms it. The password is asked for again so that a
// stolen session cannot lock the owner out.
func (s *Service) PrepareTwoFactor(ctx context.Context, userID, password string) (TwoFactorSetup, error) {
	username, err := s.confirmPassword(ctx, userID, password)
	if err != nil {
		return TwoFactorSetup{}, fmt.Errorf("prepare two-factor: %w", err)
	}
	secret, err := newTOTPSecret()
	if err != nil {
		return TwoFactorSetup{}, fmt.Errorf("prepare two-factor: %w", err)
	}
	changed, err := affected(s.db.ExecContext(ctx,
		`UPDATE users SET totp_pending_secret = ? WHERE id = ? AND totp_secret = ''`, secret, userID))
	if err != nil {
		return TwoFactorSetup{}, fmt.Errorf("prepare two-factor: store secret: %w", err)
	}
	if !changed {
		return TwoFactorSetup{}, ErrTwoFactorEnabled
	}
	// Failures with an earlier secret say nothing about this one.
	s.forgetCodeAttempts(userID)
	return TwoFactorSetup{Secret: secret, URI: totpURI(username, secret)}, nil
}

// EnableTwoFactor turns two-factor authentication on, given a code generated
// from the prepared secret. It returns the recovery codes, which cannot be read
// again. All sessions of the account but the one with the digest keepSession
// end, as they were opened with the password alone; their digests are returned
// in revoked. After too many wrong codes, it returns ErrTooManyCodes and the
// secret has to be prepared again, which takes the password: a stolen session
// must not be able to guess its way through a setup the owner left unfinished.
func (s *Service) EnableTwoFactor(ctx context.Context, userID, code, keepSession string) (recovery, revoked []string, err error) {
	var active bool
	var secret string
	if err := s.db.QueryRowContext(ctx,
		`SELECT totp_secret <> '', totp_pending_secret FROM users WHERE id = ?`, userID,
	).Scan(&active, &secret); err != nil {
		return nil, nil, fmt.Errorf("enable two-factor: query user: %w", err)
	}
	if active {
		return nil, nil, ErrTwoFactorEnabled
	}
	if secret == "" {
		return nil, nil, ErrTwoFactorNotPrepared
	}
	if retryAfter := s.countCodeAttempt(userID); retryAfter > 0 {
		if _, err := s.db.ExecContext(ctx,
			`UPDATE users SET totp_pending_secret = '' WHERE id = ? AND totp_pending_secret = ?`, userID, secret); err != nil {
			return nil, nil, fmt.Errorf("enable two-factor: drop prepared secret: %w", err)
		}
		return nil, nil, &CodeLimitError{RetryAfter: retryAfter}
	}
	step, ok, err := matchTOTP(secret, normalizeCode(code), s.now())
	if err != nil {
		return nil, nil, fmt.Errorf("enable two-factor: %w", err)
	}
	if !ok {
		return nil, nil, ErrInvalidCode
	}

	recovery, err = newRecoveryCodes()
	if err != nil {
		return nil, nil, fmt.Errorf("enable two-factor: %w", err)
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		// Only the secret the code was checked against, and only once.
		changed, err := affected(tx.ExecContext(ctx,
			`UPDATE users SET totp_secret = totp_pending_secret, totp_pending_secret = '', totp_last_step = ?, updated_at = ?
			  WHERE id = ? AND totp_secret = '' AND totp_pending_secret = ?`,
			step, formatTime(s.timestamp()), userID, secret))
		if err != nil {
			return fmt.Errorf("activate secret: %w", err)
		}
		if !changed {
			return ErrInvalidCode
		}
		if err := replaceRecoveryCodes(ctx, tx, userID, recovery); err != nil {
			return err
		}
		revoked, err = deleteOtherSessions(ctx, tx, userID, keepSession)
		return err
	})
	if err != nil {
		return nil, nil, fmt.Errorf("enable two-factor: %w", err)
	}
	s.forgetCodeAttempts(userID)
	s.log.InfoContext(ctx, "two-factor authentication enabled", "userId", userID, "revokedSessions", len(revoked))
	return recovery, revoked, nil
}

// DisableTwoFactor turns two-factor authentication off. It takes both factors.
func (s *Service) DisableTwoFactor(ctx context.Context, userID, password, code string) error {
	if err := s.confirmBothFactors(ctx, userID, password, code); err != nil {
		return fmt.Errorf("disable two-factor: %w", err)
	}
	if err := s.clearTwoFactor(ctx, userID); err != nil {
		return fmt.Errorf("disable two-factor: %w", err)
	}
	s.log.InfoContext(ctx, "two-factor authentication disabled", "userId", userID)
	return nil
}

// RegenerateRecoveryCodes replaces all recovery codes. It takes both factors.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, userID, password, code string) ([]string, error) {
	if err := s.confirmBothFactors(ctx, userID, password, code); err != nil {
		return nil, fmt.Errorf("regenerate recovery codes: %w", err)
	}
	codes, err := newRecoveryCodes()
	if err != nil {
		return nil, fmt.Errorf("regenerate recovery codes: %w", err)
	}
	if err := s.inTx(ctx, func(tx *sql.Tx) error {
		// It may have been turned off since the check.
		var enabled bool
		if err := tx.QueryRowContext(ctx, `SELECT totp_secret <> '' FROM users WHERE id = ?`, userID).Scan(&enabled); err != nil {
			return fmt.Errorf("query user: %w", err)
		}
		if !enabled {
			return ErrTwoFactorNotEnabled
		}
		return replaceRecoveryCodes(ctx, tx, userID, codes)
	}); err != nil {
		return nil, fmt.Errorf("regenerate recovery codes: %w", err)
	}
	s.log.InfoContext(ctx, "recovery codes regenerated", "userId", userID)
	return codes, nil
}

// ResetTwoFactor turns two-factor authentication off without any check, for an
// operator with access to the host. It returns ErrUserNotFound for an unknown
// username and ErrTwoFactorNotEnabled if there is nothing to reset.
func (s *Service) ResetTwoFactor(ctx context.Context, username string) error {
	user, _, found, err := s.findUser(ctx, username)
	if err != nil {
		return fmt.Errorf("reset two-factor: %w", err)
	}
	if !found {
		return ErrUserNotFound
	}
	if !user.TwoFactorEnabled {
		return ErrTwoFactorNotEnabled
	}
	if err := s.clearTwoFactor(ctx, user.ID); err != nil {
		return fmt.Errorf("reset two-factor: %w", err)
	}
	s.log.WarnContext(ctx, "two-factor authentication reset", "username", user.Username)
	return nil
}

func (s *Service) clearTwoFactor(ctx context.Context, userID string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`UPDATE users SET totp_secret = '', totp_pending_secret = '', totp_last_step = 0, updated_at = ? WHERE id = ?`,
			formatTime(s.timestamp()), userID); err != nil {
			return fmt.Errorf("clear secret: %w", err)
		}
		return replaceRecoveryCodes(ctx, tx, userID, nil)
	})
}

// confirmPassword checks the password of a signed in user and returns their
// username. A wrong one yields ErrInvalidCredentials.
func (s *Service) confirmPassword(ctx context.Context, userID, password string) (username string, err error) {
	if password == "" || len(password) > MaxPasswordLength {
		return "", ErrInvalidCredentials
	}
	var hash string
	if err := s.db.QueryRowContext(ctx,
		`SELECT username, password_hash FROM users WHERE id = ?`, userID,
	).Scan(&username, &hash); err != nil {
		return "", fmt.Errorf("query user: %w", err)
	}
	match, err := s.verifyPassword(ctx, password, hash)
	if err != nil {
		return "", err
	}
	if !match {
		return "", ErrInvalidCredentials
	}
	return username, nil
}

func (s *Service) confirmBothFactors(ctx context.Context, userID, password, code string) error {
	if _, err := s.confirmPassword(ctx, userID, password); err != nil {
		return err
	}
	enabled, err := s.checkSecondFactor(ctx, userID, code)
	if err != nil {
		return err
	}
	if !enabled {
		return ErrTwoFactorNotEnabled
	}
	return nil
}

// checkSecondFactor verifies and uses up a code of the authenticator app or a
// recovery code. It reports whether the account has two-factor authentication
// at all; without it, the code is ignored. The password must have been verified
// before.
func (s *Service) checkSecondFactor(ctx context.Context, userID, code string) (enabled bool, err error) {
	var secret string
	if err := s.db.QueryRowContext(ctx, `SELECT totp_secret FROM users WHERE id = ?`, userID).Scan(&secret); err != nil {
		return false, fmt.Errorf("query two-factor secret: %w", err)
	}
	if secret == "" {
		return false, nil
	}
	code = normalizeCode(code)
	if code == "" {
		return true, ErrCodeRequired
	}
	if !isTOTPCode(code) {
		return true, s.useRecoveryCode(ctx, userID, code)
	}

	// Counted before the check, so that parallel requests cannot exceed the limit.
	if retryAfter := s.countCodeAttempt(userID); retryAfter > 0 {
		return true, &CodeLimitError{RetryAfter: retryAfter}
	}
	step, ok, err := matchTOTP(secret, code, s.now())
	if err != nil {
		return true, err
	}
	if !ok {
		return true, ErrInvalidCode
	}
	// The condition makes a code that someone else has seen useless.
	fresh, err := affected(s.db.ExecContext(ctx,
		`UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_secret = ? AND totp_last_step < ?`,
		step, userID, secret, step))
	if err != nil {
		return true, fmt.Errorf("record two-factor code: %w", err)
	}
	if !fresh {
		return true, ErrInvalidCode
	}
	s.forgetCodeAttempts(userID)
	return true, nil
}

func (s *Service) useRecoveryCode(ctx context.Context, userID, code string) error {
	used, err := affected(s.db.ExecContext(ctx,
		`DELETE FROM recovery_codes WHERE user_id = ? AND code_hash = ?`, userID, HashToken(code)))
	if err != nil {
		return fmt.Errorf("use recovery code: %w", err)
	}
	if !used {
		return ErrInvalidCode
	}
	// The owner is back: failures of someone else no longer block the app.
	s.forgetCodeAttempts(userID)
	s.log.WarnContext(ctx, "recovery code used", "userId", userID)
	return nil
}

// countCodeAttempt records an attempt at an app code. If the account has none
// left, it returns how long to wait instead.
func (s *Service) countCodeAttempt(userID string) (retryAfter time.Duration) {
	s.codeMu.Lock()
	defer s.codeMu.Unlock()
	now := s.now()
	recent := slices.DeleteFunc(s.codeAttempts[userID], func(t time.Time) bool {
		return now.Sub(t) >= codeFailureWindow
	})
	if len(recent) >= maxCodeFailures {
		s.codeAttempts[userID] = recent
		return codeFailureWindow - now.Sub(recent[0])
	}
	s.codeAttempts[userID] = append(recent, now)
	return 0
}

func (s *Service) forgetCodeAttempts(userID string) {
	s.codeMu.Lock()
	defer s.codeMu.Unlock()
	delete(s.codeAttempts, userID)
}

// newRecoveryCodes returns codes such as "ABCD-EFGH-IJKL-MNOP".
func newRecoveryCodes() ([]string, error) {
	codes := make([]string, recoveryCodeCount)
	for i := range codes {
		secret, err := randomBytes(recoveryCodeBytes)
		if err != nil {
			return nil, fmt.Errorf("generate recovery codes: %w", err)
		}
		var groups []string
		for group := range slices.Chunk([]byte(totpBase32.EncodeToString(secret)), recoveryCodeGroup) {
			groups = append(groups, string(group))
		}
		codes[i] = strings.Join(groups, "-")
	}
	return codes, nil
}

// codeSeparators are the characters people type or paste between the groups of
// a code.
var codeSeparators = strings.NewReplacer(" ", "", "-", "", "\t", "", "\r", "", "\n", "")

func normalizeCode(code string) string {
	return strings.ToUpper(codeSeparators.Replace(code))
}

func replaceRecoveryCodes(ctx context.Context, tx *sql.Tx, userID string, codes []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("delete recovery codes: %w", err)
	}
	for _, code := range codes {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)`, userID, HashToken(normalizeCode(code)),
		); err != nil {
			return fmt.Errorf("insert recovery code: %w", err)
		}
	}
	return nil
}

func deleteOtherSessions(ctx context.Context, tx *sql.Tx, userID, keep string) (deleted []string, err error) {
	rows, err := tx.QueryContext(ctx,
		`DELETE FROM sessions WHERE user_id = ? AND token_hash <> ? RETURNING token_hash`, userID, keep)
	if err != nil {
		return nil, fmt.Errorf("delete other sessions: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("delete other sessions: %w", closeErr))
		}
	}()
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return nil, fmt.Errorf("delete other sessions: %w", err)
		}
		deleted = append(deleted, hash)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("delete other sessions: %w", err)
	}
	return deleted, nil
}

// inTx runs fn in a transaction, which is committed unless fn fails.
func (s *Service) inTx(ctx context.Context, fn func(*sql.Tx) error) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("rollback: %w", rbErr))
		}
	}()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// affected reports whether a statement changed any row.
func affected(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("count rows: %w", err)
	}
	return n > 0, nil
}
