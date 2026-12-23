package auth

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"time"
)

// TOTP parameters (RFC 6238). They are the ones every authenticator app
// supports; some ignore any others.
const (
	totpDigits      = 6
	totpModulo      = 1_000_000
	totpPeriod      = 30 // seconds
	totpSecretBytes = 20
	// totpSkew is how many time steps the clocks may be apart, either way.
	totpSkew = 1
	// totpIssuer names the manager in the authenticator app.
	totpIssuer = "OpenTTD Server Manager"
)

var totpBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func newTOTPSecret() (string, error) {
	secret, err := randomBytes(totpSecretBytes)
	if err != nil {
		return "", fmt.Errorf("generate totp secret: %w", err)
	}
	return totpBase32.EncodeToString(secret), nil
}

// totpCode returns the code of a time step.
func totpCode(key []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:]) // never fails
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, value%totpModulo)
}

// matchTOTP returns the time step around now that code belongs to.
func matchTOTP(secret, code string, now time.Time) (step int64, ok bool, err error) {
	key, err := totpBase32.DecodeString(secret)
	if err != nil {
		return 0, false, fmt.Errorf("decode totp secret: %w", err)
	}
	current := now.Unix() / totpPeriod
	for candidate := current - totpSkew; candidate <= current+totpSkew; candidate++ {
		if subtle.ConstantTimeCompare([]byte(totpCode(key, candidate)), []byte(code)) == 1 {
			step, ok = candidate, true
		}
	}
	return step, ok, nil
}

// totpURI returns the content of the QR code that authenticator apps scan.
func totpURI(username, secret string) string {
	// PathEscape rather than url.Values, whose "+" for a space some apps show.
	issuer := url.PathEscape(totpIssuer)
	return "otpauth://totp/" + issuer + ":" + url.PathEscape(username) + "?secret=" + secret + "&issuer=" + issuer
}

// isTOTPCode reports whether a normalized code looks like one of an
// authenticator app, as opposed to a recovery code.
func isTOTPCode(code string) bool {
	if len(code) != totpDigits {
		return false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
