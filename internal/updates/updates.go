// Package updates checks GitHub Releases for a newer version of the manager.
//
// It only reports: nothing is downloaded or installed.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	defaultAPIBaseURL = "https://api.github.com"
	defaultCacheTTL   = 6 * time.Hour
	defaultTimeout    = 10 * time.Second

	// fetchTimeout bounds one check, whatever the HTTP client allows.
	fetchTimeout = 5 * time.Second
	// errorTTL is how long a failed check is cached (never longer than the
	// cache TTL), so that an outage is neither remembered for hours nor
	// retried on every call.
	errorTTL = 5 * time.Minute

	maxResponseBytes = 1 << 20
	maxNotesRunes    = 500

	userAgentProduct = "OpenTTD-Server-Manager"
)

// repoPattern matches a GitHub "owner/repo" name.
var repoPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)

// Status is the outcome of an update check.
type Status struct {
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion"`
	UpdateAvailable bool   `json:"updateAvailable"`
	ReleaseURL      string `json:"releaseUrl,omitempty"`
	ReleaseNotes    string `json:"releaseNotes,omitempty"` // trimmed, <= 500 chars
	PublishedAt     string `json:"publishedAt,omitempty"`  // RFC 3339
	CheckedAt       string `json:"checkedAt,omitempty"`    // RFC 3339
	Repo            string `json:"repo,omitempty"`
	Enabled         bool   `json:"enabled"`
	Error           string `json:"error,omitempty"`
}

// Options configures a Checker.
type Options struct {
	// CurrentVersion is the version of the running manager.
	CurrentVersion string
	// Repo is the "owner/repo" that publishes releases. Empty disables checks.
	Repo string
	// Disabled turns checks off: no HTTP request is ever made.
	Disabled bool
	// APIBaseURL defaults to https://api.github.com.
	APIBaseURL string
	// CacheTTL is how long a result is reused. Defaults to 6 hours.
	CacheTTL time.Duration
	// GitHubToken is an optional token sent as "Authorization: Bearer" with
	// every request to the GitHub API, for a higher rate limit.
	GitHubToken string
	// HTTPClient defaults to a client with a 10 second timeout.
	HTTPClient *http.Client
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

// Checker looks up the latest release and caches the result. It is safe for
// concurrent use.
type Checker struct {
	current    string
	repo       string
	enabled    bool
	configErr  string
	apiBaseURL string
	token      string
	cacheTTL   time.Duration
	client     *http.Client
	logger     *slog.Logger
	now        func() time.Time

	mu       sync.Mutex
	cached   Status
	expires  time.Time // zero until the first check completes
	inflight *refresh  // nil when no check is running
}

// refresh is a running check shared by every caller waiting for it.
type refresh struct {
	done   chan struct{}
	status Status // set before done is closed
}

// NewChecker returns a Checker. It makes no request until asked for a status.
func NewChecker(opts Options) *Checker {
	c := &Checker{
		current:    opts.CurrentVersion,
		repo:       strings.TrimSpace(opts.Repo),
		apiBaseURL: strings.TrimRight(opts.APIBaseURL, "/"),
		token:      strings.TrimSpace(opts.GitHubToken),
		cacheTTL:   opts.CacheTTL,
		client:     opts.HTTPClient,
		logger:     opts.Logger,
		now:        time.Now,
	}
	if c.apiBaseURL == "" {
		c.apiBaseURL = defaultAPIBaseURL
	}
	if c.cacheTTL <= 0 {
		c.cacheTTL = defaultCacheTTL
	}
	if c.client == nil {
		c.client = &http.Client{Timeout: defaultTimeout}
	}
	if c.logger == nil {
		c.logger = slog.Default()
	}
	c.enabled = !opts.Disabled && c.repo != ""
	if c.enabled && !validRepo(c.repo) {
		c.enabled = false
		c.configErr = `invalid update repository, expected "owner/repo"`
		c.logger.Warn("update checks disabled", "reason", c.configErr, "repo", c.repo)
	}
	return c
}

// Status returns the cached result if it is still fresh and checks otherwise.
// Failures are reported in Status.Error. A check takes at most 5 seconds, and
// the call returns earlier if ctx is done.
func (c *Checker) Status(ctx context.Context) Status {
	return c.get(ctx, false)
}

// CheckNow is like Status but ignores the cache. It joins a check that is
// already running instead of starting a second one.
func (c *Checker) CheckNow(ctx context.Context) Status {
	return c.get(ctx, true)
}

func (c *Checker) get(ctx context.Context, force bool) Status {
	if !c.enabled {
		st := c.baseStatus()
		st.Error = c.configErr
		return st
	}

	c.mu.Lock()
	if !force && c.now().Before(c.expires) {
		st := c.cached
		c.mu.Unlock()
		return st
	}
	r := c.inflight
	if r == nil {
		if ctx.Err() != nil {
			c.mu.Unlock()
			return c.interrupted()
		}
		r = &refresh{done: make(chan struct{})}
		c.inflight = r
		// The check is shared, so one caller giving up must not abort it for
		// the others: it is detached from ctx and bounded by fetchTimeout.
		go c.run(context.WithoutCancel(ctx), r)
	}
	c.mu.Unlock()

	select {
	case <-r.done:
		return r.status
	case <-ctx.Done():
		return c.interrupted()
	}
}

// run performs one check, caches its result and releases the waiting callers.
func (c *Checker) run(ctx context.Context, r *refresh) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	st := c.baseStatus()
	ttl := c.cacheTTL
	rel, err := c.fetchLatest(ctx)
	switch {
	case err != nil:
		c.logger.Warn("update check failed", "repo", c.repo, "error", err)
		st.Error = userMessage(err)
		ttl = min(ttl, errorTTL)
	case rel != nil:
		st.LatestVersion = rel.TagName
		st.UpdateAvailable = isNewer(c.current, rel.TagName)
		st.ReleaseURL = webURL(rel.HTMLURL)
		st.ReleaseNotes = trimNotes(rel.Body)
		if !rel.PublishedAt.IsZero() {
			st.PublishedAt = rel.PublishedAt.UTC().Format(time.RFC3339)
		}
	}
	now := c.now()
	st.CheckedAt = now.UTC().Format(time.RFC3339)

	c.mu.Lock()
	c.cached = st
	c.expires = now.Add(ttl)
	c.inflight = nil
	r.status = st
	c.mu.Unlock()
	close(r.done)
}

func (c *Checker) baseStatus() Status {
	return Status{CurrentVersion: c.current, Repo: c.repo, Enabled: c.enabled}
}

// interrupted is the result for a caller whose context ended before the check.
func (c *Checker) interrupted() Status {
	st := c.baseStatus()
	st.Error = "update check did not finish in time"
	return st
}

// release is the part of a GitHub release that the checker uses.
type release struct {
	TagName     string    `json:"tag_name"`
	HTMLURL     string    `json:"html_url"`
	Body        string    `json:"body"`
	PublishedAt time.Time `json:"published_at"`
}

// statusError is an unexpected HTTP status from the GitHub API.
type statusError int

func (e statusError) Error() string {
	return fmt.Sprintf("unexpected HTTP status %d", int(e))
}

var errInvalidResponse = errors.New("invalid release response")

// fetchLatest returns the latest published release, or nil if the repository
// has none. GitHub leaves drafts and prereleases out of "latest".
func (c *Checker) fetchLatest(ctx context.Context) (*release, error) {
	endpoint := c.apiBaseURL + "/repos/" + c.repo + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", userAgent(c.current))
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request latest release: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			c.logger.Debug("close update check response", "error", closeErr)
		}
	}()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, nil
	default:
		return nil, statusError(resp.StatusCode)
	}

	var rel release
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidResponse, err)
	}
	if rel.TagName == "" {
		return nil, fmt.Errorf("%w: missing tag name", errInvalidResponse)
	}
	return &rel, nil
}

// userMessage turns a check failure into a short message for the UI. The
// details are only logged.
func userMessage(err error) string {
	var status statusError
	switch {
	case errors.As(err, &status):
		if status == http.StatusForbidden || status == http.StatusTooManyRequests {
			return fmt.Sprintf("GitHub refused the request (HTTP %d), possibly rate limited", int(status))
		}
		return fmt.Sprintf("GitHub returned HTTP %d", int(status))
	case errors.Is(err, errInvalidResponse):
		return "GitHub returned an invalid response"
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out contacting GitHub"
	default:
		return "could not contact GitHub"
	}
}

func validRepo(repo string) bool {
	if !repoPattern.MatchString(repo) {
		return false
	}
	_, name, _ := strings.Cut(repo, "/")
	return name != "." && name != ".."
}

func userAgent(version string) string {
	// Keep only characters that are valid in a product version token.
	version = strings.Map(func(r rune) rune {
		if r > ' ' && r < 0x7f && r != '/' {
			return r
		}
		return -1
	}, version)
	if version == "" {
		version = "unknown"
	}
	return userAgentProduct + "/" + version
}

// webURL returns raw if it is an absolute http(s) URL and "" otherwise, since
// the UI renders it as a link.
func webURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return raw
}

// trimNotes shortens release notes to at most maxNotesRunes characters,
// ellipsis included.
func trimNotes(body string) string {
	body = strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	runes := []rune(body)
	if len(runes) <= maxNotesRunes {
		return body
	}
	return strings.TrimSpace(string(runes[:maxNotesRunes-1])) + "…"
}
