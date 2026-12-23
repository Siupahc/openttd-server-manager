package updates

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

const releaseJSON = `{
	"tag_name": "v1.2.0",
	"html_url": "https://github.com/acme/manager/releases/tag/v1.2.0",
	"body": "  Shiny new things.\r\nMore of them.  ",
	"published_at": "2026-11-30T10:15:00+01:00"
}`

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// newTestChecker serves handler and returns a checker pointed at it, along
// with the number of requests received.
func newTestChecker(t *testing.T, opts Options, handler http.HandlerFunc) (*Checker, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	opts.APIBaseURL = srv.URL + "/"
	opts.Logger = quietLogger()
	return NewChecker(opts), &hits
}

func respond(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body) // the client side asserts on the result
	}
}

func defaultOptions() Options {
	return Options{CurrentVersion: "v1.0.0", Repo: "acme/manager"}
}

func TestCompareSemver(t *testing.T) {
	tests := []struct {
		current, latest string
		want            int
	}{
		{"1.0.0", "1.0.0", 0},
		{"v1.0.0", "1.0.0", 0},
		{"1.0.0+build.1", "1.0.0+build.2", 0},
		{"1.0.0", "1.0.1", -1},
		{"1.9.0", "1.10.0", -1},
		{"1.99.99", "2.0.0", -1},
		{"2.0.0", "1.99.99", 1},
		{"1.0.0", "1.0.0-rc1", 1},
		{"1.0.0-rc1", "1.0.0", -1},
		{"0.1.0", "0.1.0-dev", 1},
		{"0.1.0-dev", "v0.1.0", -1},
		{"1.0.0-rc1", "1.0.0-rc2", -1},
		{"1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"1.0.0-alpha.1", "1.0.0-alpha.beta", -1},
		{"1.0.0-rc.2", "1.0.0-rc.10", -1},
		{"1.0.0-rc-1", "1.0.0-rc-1", 0},
		{"1.1.0-rc1", "1.0.0", 1},
		{"dev", "v1.0.0", -1},
		{"", "0.0.1", -1},
		{"1.0.0", "nightly", 1},
		{"dev", "nightly", 0},
		{"1.0", "1.0.0", -1},
		{"1.0.0-", "1.0.0", -1},
		{"1.0.0-rc..1", "1.0.0", -1},
		{"1.0.x", "1.0.0", -1},
		{" v1.0.0\n", "1.0.0", 0},
		{"1", "0.0.1", -1},
		{"v1.2", "0.0.1", -1},
		{"1.0.0.0", "0.0.1", -1},
		{"01.0.0", "0.0.1", -1},
		{"1.0.0-rc.01", "0.0.1", -1},
		{"vv1.0.0", "0.0.1", -1},
		{"1.0.0+", "0.0.1", -1},
	}
	for _, tt := range tests {
		if got := CompareSemver(tt.current, tt.latest); got != tt.want {
			t.Errorf("CompareSemver(%q, %q) = %d, want %d", tt.current, tt.latest, got, tt.want)
		}
	}
}

func TestStatusUpdateAvailable(t *testing.T) {
	c, _ := newTestChecker(t, defaultOptions(), func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/manager/releases/latest" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("Accept = %q", got)
		}
		if got := r.Header.Get("User-Agent"); got != "OpenTTD-Server-Manager/v1.0.0" {
			t.Errorf("User-Agent = %q", got)
		}
		respond(http.StatusOK, releaseJSON)(w, r)
	})
	c.now = func() time.Time { return time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC) }

	want := Status{
		CurrentVersion:  "v1.0.0",
		LatestVersion:   "v1.2.0",
		UpdateAvailable: true,
		ReleaseURL:      "https://github.com/acme/manager/releases/tag/v1.2.0",
		ReleaseNotes:    "Shiny new things.\nMore of them.",
		PublishedAt:     "2026-11-30T09:15:00Z",
		CheckedAt:       "2026-12-03T12:00:00Z",
		Repo:            "acme/manager",
		Enabled:         true,
	}
	if got := c.Status(t.Context()); got != want {
		t.Errorf("Status() = %+v\nwant %+v", got, want)
	}
}

func TestGitHubTokenSentAsBearer(t *testing.T) {
	for _, tt := range []struct{ name, token, want string }{
		{"set", "ghp_example", "Bearer ghp_example"},
		{"trimmed", "  ghp_example\n", "Bearer ghp_example"},
		{"empty", "", ""},
		{"blank", "   ", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			opts := defaultOptions()
			opts.GitHubToken = tt.token
			var got atomic.Value
			c, _ := newTestChecker(t, opts, func(w http.ResponseWriter, r *http.Request) {
				got.Store(r.Header.Values("Authorization"))
				respond(http.StatusOK, releaseJSON)(w, r)
			})
			if st := c.Status(t.Context()); st.Error != "" || st.LatestVersion != "v1.2.0" {
				t.Fatalf("Status() = %+v", st)
			}
			headers, _ := got.Load().([]string)
			switch {
			case tt.want == "" && len(headers) != 0:
				t.Errorf("Authorization sent without a token: %v", headers)
			case tt.want != "" && (len(headers) != 1 || headers[0] != tt.want):
				t.Errorf("Authorization = %v, want %q", headers, tt.want)
			}
		})
	}
}

func TestStatusUpToDate(t *testing.T) {
	for _, current := range []string{"v1.2.0", "1.3.0"} {
		opts := defaultOptions()
		opts.CurrentVersion = current
		c, _ := newTestChecker(t, opts, respond(http.StatusOK, releaseJSON))
		if got := c.Status(t.Context()); got.UpdateAvailable || got.Error != "" {
			t.Errorf("current %s: Status() = %+v", current, got)
		}
	}
}

func TestDisabledNeverCalls(t *testing.T) {
	tests := map[string]Options{
		"disabled":   {CurrentVersion: "1.0.0", Repo: "acme/manager", Disabled: true},
		"empty repo": {CurrentVersion: "1.0.0"},
	}
	for name, opts := range tests {
		t.Run(name, func(t *testing.T) {
			c, hits := newTestChecker(t, opts, respond(http.StatusOK, releaseJSON))
			for _, got := range []Status{c.Status(t.Context()), c.CheckNow(t.Context())} {
				if got.Enabled || got.UpdateAvailable || got.Error != "" || got.CheckedAt != "" {
					t.Errorf("status = %+v", got)
				}
			}
			if n := hits.Load(); n != 0 {
				t.Errorf("requests = %d, want 0", n)
			}
		})
	}
}

func TestInvalidRepo(t *testing.T) {
	for _, repo := range []string{"manager", "a/b/c", "acme/..", "acme/.", "acme/man ager", "acme/x?y=1"} {
		opts := defaultOptions()
		opts.Repo = repo
		c, hits := newTestChecker(t, opts, respond(http.StatusOK, releaseJSON))
		got := c.CheckNow(t.Context())
		if got.Enabled || got.Error == "" || hits.Load() != 0 {
			t.Errorf("repo %q: status = %+v, requests = %d", repo, got, hits.Load())
		}
	}
}

func TestNoReleases(t *testing.T) {
	c, hits := newTestChecker(t, defaultOptions(), respond(http.StatusNotFound, `{"message":"Not Found"}`))
	got := c.Status(t.Context())
	if !got.Enabled || got.Error != "" || got.LatestVersion != "" || got.UpdateAvailable || got.CheckedAt == "" {
		t.Errorf("Status() = %+v", got)
	}
	c.Status(t.Context())
	if n := hits.Load(); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
}

func TestFailures(t *testing.T) {
	tests := map[string]struct {
		status    int
		body      string
		wantError string
	}{
		"server error": {http.StatusInternalServerError, "", "HTTP 500"},
		"rate limited": {http.StatusForbidden, "", "rate limited"},
		"bad JSON":     {http.StatusOK, "<html>", "invalid response"},
		"no tag":       {http.StatusOK, "{}", "invalid response"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c, _ := newTestChecker(t, defaultOptions(), respond(tt.status, tt.body))
			got := c.Status(t.Context())
			if !strings.Contains(got.Error, tt.wantError) || got.UpdateAvailable || got.CheckedAt == "" {
				t.Errorf("Status() = %+v, want error containing %q", got, tt.wantError)
			}
		})
	}
}

func TestOffline(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	opts := defaultOptions()
	opts.APIBaseURL = srv.URL
	opts.Logger = quietLogger()
	got := NewChecker(opts).Status(t.Context())
	if got.Error != "could not contact GitHub" || got.UpdateAvailable || !got.Enabled {
		t.Errorf("Status() = %+v", got)
	}
}

func TestCache(t *testing.T) {
	opts := defaultOptions()
	opts.CacheTTL = time.Hour
	c, hits := newTestChecker(t, opts, respond(http.StatusOK, releaseJSON))
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }

	steps := []struct {
		advance time.Duration
		force   bool
		want    int32
	}{
		{0, false, 1},
		{59 * time.Minute, false, 1},
		{time.Minute, false, 2},
		{0, true, 3},
		{0, false, 3},
	}
	for i, step := range steps {
		now = now.Add(step.advance)
		if step.force {
			c.CheckNow(t.Context())
		} else {
			c.Status(t.Context())
		}
		if n := hits.Load(); n != step.want {
			t.Fatalf("step %d: requests = %d, want %d", i, n, step.want)
		}
	}
}

func TestFailureIsRetriedSooner(t *testing.T) {
	c, hits := newTestChecker(t, defaultOptions(), respond(http.StatusBadGateway, ""))
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }

	c.Status(t.Context())
	c.Status(t.Context())
	if n := hits.Load(); n != 1 {
		t.Fatalf("requests = %d, want 1", n)
	}
	now = now.Add(errorTTL)
	c.Status(t.Context())
	if n := hits.Load(); n != 2 {
		t.Errorf("requests = %d, want 2", n)
	}
}

// blockingHandler answers with a release once release is closed.
func blockingHandler(release <-chan struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
			respond(http.StatusOK, releaseJSON)(w, r)
		case <-r.Context().Done():
		}
	}
}

func TestConcurrentCallsShareOneRequest(t *testing.T) {
	release := make(chan struct{})
	c, hits := newTestChecker(t, defaultOptions(), blockingHandler(release))

	const callers = 20
	results := make([]Status, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			if i%2 == 0 {
				results[i] = c.Status(t.Context())
			} else {
				results[i] = c.CheckNow(t.Context())
			}
		})
	}
	// Give every caller time to join before the answer arrives. A late caller
	// of CheckNow would start a second request and fail the count below.
	time.Sleep(200 * time.Millisecond)
	close(release)
	wg.Wait()

	if n := hits.Load(); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
	for i, got := range results {
		if got.LatestVersion != "v1.2.0" {
			t.Errorf("caller %d: status = %+v", i, got)
		}
	}
}

func TestCancelledCallerDoesNotAbortCheck(t *testing.T) {
	release := make(chan struct{})
	c, hits := newTestChecker(t, defaultOptions(), blockingHandler(release))

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	got := c.Status(ctx)
	if got.Error == "" || got.UpdateAvailable || !got.Enabled {
		t.Errorf("cancelled Status() = %+v", got)
	}

	close(release)
	if got := c.Status(t.Context()); got.LatestVersion != "v1.2.0" || got.Error != "" {
		t.Errorf("Status() = %+v", got)
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
}

func TestDoneContextStartsNothing(t *testing.T) {
	c, hits := newTestChecker(t, defaultOptions(), respond(http.StatusOK, releaseJSON))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := c.CheckNow(ctx); got.Error == "" {
		t.Errorf("CheckNow() = %+v", got)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
}

func TestTrimNotes(t *testing.T) {
	got := trimNotes(strings.Repeat("é", 2000))
	if n := utf8.RuneCountInString(got); n != maxNotesRunes || !strings.HasSuffix(got, "…") {
		t.Errorf("length = %d, value = %q", n, got)
	}
	exact := strings.Repeat("a", maxNotesRunes)
	if trimNotes(exact) != exact {
		t.Error("notes at the limit were modified")
	}
}

func TestUnsafeReleaseURLDropped(t *testing.T) {
	c, _ := newTestChecker(t, defaultOptions(),
		respond(http.StatusOK, `{"tag_name":"v2.0.0","html_url":"javascript:alert(1)"}`))
	if got := c.Status(t.Context()); got.ReleaseURL != "" || !got.UpdateAvailable || got.PublishedAt != "" {
		t.Errorf("Status() = %+v", got)
	}
}

func TestUserAgent(t *testing.T) {
	tests := map[string]string{
		"1.0.0":      "OpenTTD-Server-Manager/1.0.0",
		"":           "OpenTTD-Server-Manager/unknown",
		"dev\n x/y ": "OpenTTD-Server-Manager/devxy",
	}
	for in, want := range tests {
		if got := userAgent(in); got != want {
			t.Errorf("userAgent(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStatusJSONTags(t *testing.T) {
	raw, err := json.Marshal(Status{})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"currentVersion":"","latestVersion":"","updateAvailable":false,"enabled":false}`
	if string(raw) != want {
		t.Errorf("JSON = %s, want %s", raw, want)
	}
}
