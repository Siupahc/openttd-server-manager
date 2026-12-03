package api

import (
	"math"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// Defaults of LoginRateLimit.
const (
	DefaultLoginsPerMinute = 10
	DefaultLoginBurst      = 5
)

const (
	// bucketSweepInterval is how often idle buckets are discarded.
	bucketSweepInterval = time.Minute
	// maxBuckets bounds the memory that many distinct addresses can occupy.
	maxBuckets = 10_000
)

// LoginRateLimit configures the per client IP limit on login attempts. Zero
// fields select the defaults.
type LoginRateLimit struct {
	PerMinute int              // sustained attempts, default DefaultLoginsPerMinute
	Burst     int              // attempts allowed at once, default DefaultLoginBurst
	Now       func() time.Time // default time.Now
}

type bucket struct {
	tokens  float64
	updated time.Time
}

// rateLimiter is a set of token buckets, one per key. It needs no background
// goroutine: stale buckets are swept while serving requests.
type rateLimiter struct {
	interval time.Duration // time to regain one token
	burst    float64
	now      func() time.Time

	mu      sync.Mutex
	buckets map[string]bucket
	swept   time.Time
}

func newRateLimiter(cfg LoginRateLimit) *rateLimiter {
	if cfg.PerMinute <= 0 {
		cfg.PerMinute = DefaultLoginsPerMinute
	}
	if cfg.Burst <= 0 {
		cfg.Burst = DefaultLoginBurst
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &rateLimiter{
		interval: time.Minute / time.Duration(cfg.PerMinute),
		burst:    float64(cfg.Burst),
		now:      cfg.Now,
		buckets:  make(map[string]bucket),
		swept:    cfg.Now(),
	}
}

// allow takes a token from the bucket of key. If there is none, it returns how
// long it takes until one is available.
func (l *rateLimiter) allow(key string) (ok bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.swept) >= bucketSweepInterval {
		l.sweepLocked(now)
	}

	b, found := l.buckets[key]
	if !found {
		if len(l.buckets) >= maxBuckets {
			l.evictLocked()
		}
		b = bucket{tokens: l.burst, updated: now}
	}
	b.tokens = l.refilled(b, now)
	b.updated = now
	if b.tokens >= 1 {
		b.tokens--
		ok = true
	} else {
		retryAfter = time.Duration(math.Ceil((1 - b.tokens) * float64(l.interval)))
	}
	l.buckets[key] = b
	return ok, retryAfter
}

func (l *rateLimiter) refilled(b bucket, now time.Time) float64 {
	elapsed := max(now.Sub(b.updated), 0)
	return min(l.burst, b.tokens+float64(elapsed)/float64(l.interval))
}

// sweepLocked discards full buckets, which behave exactly like absent ones.
func (l *rateLimiter) sweepLocked(now time.Time) {
	for key, b := range l.buckets {
		if l.refilled(b, now) >= l.burst {
			delete(l.buckets, key)
		}
	}
	l.swept = now
}

// evictLocked drops an arbitrary bucket to make room for a new one.
func (l *rateLimiter) evictLocked() {
	for key := range l.buckets {
		delete(l.buckets, key)
		return
	}
}

// clientIP identifies the client of a request, for rate limiting. This is the
// peer of the connection, unless that peer is a trusted proxy: only then is
// X-Forwarded-For consulted, as any client can forge it.
//
// Each proxy appends the address it received the request from, so the header is
// read from right to left, and the client is the first address that is not
// itself a trusted proxy. Everything further left was supplied by that client.
// If the chain ends before such an address, or at an entry that is not an IP
// address, the result is the last trusted proxy reached.
func clientIP(r *http.Request, trustedProxies []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	client, ok := parseIP(host)
	if !ok {
		return host
	}
	if !containsIP(trustedProxies, client) {
		return client.String()
	}
	// Repeated header lines are equivalent to one comma separated list.
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for _, hop := range slices.Backward(hops) {
		addr, ok := parseIP(strings.TrimSpace(hop))
		if !ok {
			break
		}
		client = addr
		if !containsIP(trustedProxies, client) {
			break
		}
	}
	return client.String()
}

// parseIP parses an IP address into its canonical form: IPv4-mapped IPv6
// addresses become IPv4 ones, and zones are dropped.
func parseIP(s string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap().WithZone(""), true
}

func containsIP(prefixes []netip.Prefix, addr netip.Addr) bool {
	return slices.ContainsFunc(prefixes, func(p netip.Prefix) bool { return p.Contains(addr) })
}
