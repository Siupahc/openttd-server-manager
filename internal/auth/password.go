// Package auth implements local user accounts, password hashing, server-side
// sessions and the HTTP cookie middleware that protects the API.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters used for new password hashes (19 MiB, 3 passes, 1 thread —
// meets OWASP's 19 MiB / t=2 recommendation with an extra pass while keeping
// peak RAM low on small hosts such as a Raspberry Pi).
const (
	argonMemory  uint32 = 19 * 1024 // KiB
	argonTime    uint32 = 3
	argonThreads uint8  = 1
	argonKeyLen  uint32 = 32
	argonSaltLen        = 16

	// freeMemoryThreshold is the minimum Argon2id memory cost (KiB) that
	// triggers debug.FreeOSMemory after hashing, so real hashes return their
	// multi-megabyte work buffer to the OS while tiny test hashes stay fast.
	freeMemoryThreshold uint32 = 1024
)

// argonMu serialises Argon2id derivations so concurrent logins cannot stack
// multiple multi-megabyte work buffers in memory at the same time.
var argonMu sync.Mutex

// Limits accepted when parsing a stored hash. They keep a corrupted or hostile
// value from panicking argon2 or exhausting memory and CPU.
const (
	maxArgonMemory  = 256 * 1024 // KiB
	maxArgonTime    = 16
	maxArgonThreads = 16
	minSaltLen      = 8
	maxSaltLen      = 64
	minKeyLen       = 16
	maxKeyLen       = 128
)

// ErrInvalidHash reports an encoded password hash that cannot be used.
var ErrInvalidHash = errors.New("invalid password hash")

var phcBase64 = base64.RawStdEncoding.Strict()

type argonHash struct {
	memory  uint32
	time    uint32
	threads uint8
	salt    []byte
	key     []byte
}

// ArgonParams configures Argon2id cost parameters. Production code should leave
// Options.HashParams nil to use the secure defaults (19 MiB, 3 passes, 1 thread).
type ArgonParams struct {
	Memory  uint32 // KiB
	Time    uint32 // passes
	Threads uint8
}

func defaultArgonParams() ArgonParams {
	return ArgonParams{Memory: argonMemory, Time: argonTime, Threads: argonThreads}
}

func (p ArgonParams) validate() error {
	if p.Threads == 0 || uint32(p.Threads) > maxArgonThreads ||
		p.Time == 0 || p.Time > maxArgonTime ||
		p.Memory < 8*uint32(p.Threads) || p.Memory > maxArgonMemory {
		return fmt.Errorf("%w: argon2id parameters out of range", ErrInvalidInput)
	}
	return nil
}

// HashPassword derives an Argon2id hash of password with a random salt and
// returns it in PHC string format.
func HashPassword(password string) (string, error) {
	return hashPasswordWith(password, defaultArgonParams())
}

func hashPasswordWith(password string, p ArgonParams) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	key := deriveKey(password, salt, p.Time, p.Memory, p.Threads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.Memory, p.Time, p.Threads,
		phcBase64.EncodeToString(salt), phcBase64.EncodeToString(key)), nil
}

// VerifyPassword reports whether password matches the PHC encoded Argon2id
// hash. A wrong password yields (false, nil); a malformed or unsupported hash
// yields an error wrapping ErrInvalidHash.
func VerifyPassword(password, encoded string) (bool, error) {
	h, err := parseHash(encoded)
	if err != nil {
		return false, err
	}
	key := deriveKey(password, h.salt, h.time, h.memory, h.threads, uint32(len(h.key)))
	return subtle.ConstantTimeCompare(key, h.key) == 1, nil
}

func deriveKey(password string, salt []byte, passes, memory uint32, threads uint8, keyLen uint32) []byte {
	argonMu.Lock()
	defer argonMu.Unlock()

	key := argon2.IDKey([]byte(password), salt, passes, memory, threads, keyLen)
	if memory >= freeMemoryThreshold {
		debug.FreeOSMemory()
	}
	return key
}

func parseHash(encoded string) (argonHash, error) {
	invalid := func(reason string) (argonHash, error) {
		return argonHash{}, fmt.Errorf("%w: %s", ErrInvalidHash, reason)
	}

	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" {
		return invalid("not a PHC string")
	}
	if parts[1] != "argon2id" {
		return invalid("unsupported algorithm")
	}
	if parts[2] != "v="+strconv.Itoa(argon2.Version) {
		return invalid("unsupported version")
	}

	params := strings.Split(parts[3], ",")
	if len(params) != 3 {
		return invalid("malformed parameters")
	}
	memory, okM := parseParam(params[0], "m=", maxArgonMemory)
	passes, okT := parseParam(params[1], "t=", maxArgonTime)
	threads, okP := parseParam(params[2], "p=", maxArgonThreads)
	if !okM || !okT || !okP || memory < 8*threads {
		return invalid("parameters malformed or out of range")
	}

	salt, err := phcBase64.DecodeString(parts[4])
	if err != nil || len(salt) < minSaltLen || len(salt) > maxSaltLen {
		return invalid("malformed salt")
	}
	key, err := phcBase64.DecodeString(parts[5])
	if err != nil || len(key) < minKeyLen || len(key) > maxKeyLen {
		return invalid("malformed digest")
	}

	return argonHash{memory: memory, time: passes, threads: uint8(threads), salt: salt, key: key}, nil
}

// parseParam parses a "<prefix><n>" parameter with 1 <= n <= limit.
func parseParam(s, prefix string, limit uint32) (uint32, bool) {
	digits, found := strings.CutPrefix(s, prefix)
	if !found {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, 10, 32)
	if err != nil || n < 1 || n > uint64(limit) {
		return 0, false
	}
	return uint32(n), true
}
