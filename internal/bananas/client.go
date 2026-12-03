package bananas

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	defaultTCPAddr          = "content.openttd.org:3978"
	defaultDownloadIndexURL = "https://binaries.openttd.org/bananas"
	defaultCacheTTL         = 30 * time.Minute
	defaultHTTPTimeout      = 2 * time.Minute

	defaultSearchLimit = 50
	maxSearchLimit     = 100

	// maxResolved is the most entries ResolveWithDependencies returns, the
	// requested one included.
	maxResolved = 32
)

// Options configure a Client. The zero value uses the official service.
type Options struct {
	TCPAddr          string        // content server, default "content.openttd.org:3978"
	DownloadIndexURL string        // default "https://binaries.openttd.org/bananas"
	CacheTTL         time.Duration // how long a catalog is reused, default 30 minutes
	HTTPClient       *http.Client  // default: a client with a 2 minute timeout
	Logger           *slog.Logger  // default: slog.Default()
}

// Client reads the BaNaNaS catalog and downloads content. It is safe for
// concurrent use.
type Client struct {
	tcpAddr  string
	indexURL string
	ttl      time.Duration
	http     *http.Client
	log      *slog.Logger

	// Tests replace these.
	timeouts    timeouts
	maxDownload int64
	now         func() time.Time

	catalogs map[ContentType]*catalog // fixed after NewClient
}

// catalog caches the content list of one type.
type catalog struct {
	// fetching holds a token while the list is being fetched, so that
	// concurrent callers share one fetch.
	fetching chan struct{}

	mu       sync.Mutex // guards the fields below
	snapshot snapshot
	fetches  uint64 // successful fetches so far
}

// snapshot is a content list as fetched. It is never modified; copy entries
// before handing them out.
type snapshot struct {
	entries []Entry // sorted by name
	byID    map[uint32]Entry
	updated time.Time // zero before the first fetch
}

// NewClient returns a Client. Nothing is contacted until it is used.
func NewClient(opts Options) *Client {
	c := &Client{
		tcpAddr:     cmp.Or(opts.TCPAddr, defaultTCPAddr),
		indexURL:    cmp.Or(opts.DownloadIndexURL, defaultDownloadIndexURL),
		ttl:         opts.CacheTTL,
		http:        opts.HTTPClient,
		log:         opts.Logger,
		timeouts:    defaultTimeouts,
		maxDownload: MaxDownloadBytes,
		now:         time.Now,
		catalogs:    make(map[ContentType]*catalog, len(typeNames)),
	}
	if c.ttl <= 0 {
		c.ttl = defaultCacheTTL
	}
	if c.http == nil {
		c.http = &http.Client{Timeout: defaultHTTPTimeout}
	}
	if c.log == nil {
		c.log = slog.Default()
	}
	for t := range typeNames {
		c.catalogs[t] = &catalog{fetching: make(chan struct{}, 1)}
	}
	return c
}

func (c *Client) fresh(s snapshot) bool {
	return !s.updated.IsZero() && c.now().Sub(s.updated) < c.ttl
}

func (cat *catalog) load() (snapshot, uint64) {
	cat.mu.Lock()
	defer cat.mu.Unlock()
	return cat.snapshot, cat.fetches
}

// catalog returns the content list of a type, fetching it when there is no fresh
// one or forceRefresh is set.
func (c *Client) catalog(ctx context.Context, t ContentType, forceRefresh bool) (snapshot, error) {
	cat := c.catalogs[t]
	cached, before := cat.load()
	if !forceRefresh && c.fresh(cached) {
		return cached, nil
	}

	select {
	case cat.fetching <- struct{}{}:
	case <-ctx.Done():
		return snapshot{}, fmt.Errorf("wait for %s catalog: %w", t, ctx.Err())
	}
	defer func() { <-cat.fetching }()

	// Another caller may have fetched while this one waited.
	cached, after := cat.load()
	if c.fresh(cached) && (!forceRefresh || after != before) {
		return cached, nil
	}

	entries, err := c.fetchCatalog(ctx, t)
	if err != nil {
		return snapshot{}, fmt.Errorf("fetch %s catalog: %w", t, err)
	}
	slices.SortFunc(entries, compareEntries)
	s := snapshot{entries: entries, byID: make(map[uint32]Entry, len(entries)), updated: c.now().UTC()}
	for _, e := range entries {
		s.byID[e.ContentID] = e
	}
	c.log.Debug("bananas: fetched catalog", "type", t.String(), "entries", len(entries))

	cat.mu.Lock()
	defer cat.mu.Unlock()
	cat.snapshot = s
	cat.fetches++
	return s, nil
}

// compareEntries orders entries by name, ignoring case.
func compareEntries(a, b Entry) int {
	return cmp.Or(
		strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
		strings.Compare(a.Version, b.Version),
		cmp.Compare(a.ContentID, b.ContentID),
	)
}

func cloneEntry(e Entry) Entry {
	e.Dependencies = append([]uint32{}, e.Dependencies...)
	e.Tags = append([]string{}, e.Tags...)
	return e
}

func cloneEntries(entries []Entry) []Entry {
	out := make([]Entry, len(entries))
	for i, e := range entries {
		out[i] = cloneEntry(e)
	}
	return out
}

// List returns all content of a type that OpenTTD 15.3 can use, sorted by name,
// along with the time it was fetched. The result is cached; forceRefresh fetches
// it anew. contentType is a name such as "newgrf" or "scenario".
func (c *Client) List(ctx context.Context, contentType string, forceRefresh bool) ([]Entry, time.Time, error) {
	t, err := ParseContentType(contentType)
	if err != nil {
		return nil, time.Time{}, err
	}
	s, err := c.catalog(ctx, t, forceRefresh)
	if err != nil {
		return nil, time.Time{}, err
	}
	return cloneEntries(s.entries), s.updated, nil
}

// Search returns the entries of a type whose name, description, unique ID or
// tags contain query, ignoring case. An empty query matches everything. Exact
// name matches come first, then names starting with the query, then the rest,
// each group sorted by name. A limit of zero or less means 50; at most 100
// entries are returned. A negative offset counts as zero.
func (c *Client) Search(ctx context.Context, contentType, query string, limit, offset int, forceRefresh bool) (SearchResult, error) {
	t, err := ParseContentType(contentType)
	if err != nil {
		return SearchResult{}, err
	}
	s, err := c.catalog(ctx, t, forceRefresh)
	if err != nil {
		return SearchResult{}, err
	}

	q := strings.ToLower(strings.TrimSpace(query))
	var exact, prefix, other []Entry
	for _, e := range s.entries {
		name := strings.ToLower(e.Name)
		switch {
		case q == "":
			other = append(other, e)
		case name == q:
			exact = append(exact, e)
		case strings.HasPrefix(name, q):
			prefix = append(prefix, e)
		case matches(e, name, q):
			other = append(other, e)
		}
	}
	found := slices.Concat(exact, prefix, other)

	if limit <= 0 {
		limit = defaultSearchLimit
	}
	limit = min(limit, maxSearchLimit)
	start := min(max(offset, 0), len(found))
	end := start + min(limit, len(found)-start)
	return SearchResult{Items: cloneEntries(found[start:end]), Total: len(found), UpdatedAt: s.updated}, nil
}

// matches reports whether an entry mentions q, which is in lower case, as is name.
func matches(e Entry, name, q string) bool {
	contains := func(s string) bool { return strings.Contains(strings.ToLower(s), q) }
	return strings.Contains(name, q) || contains(e.Description) || contains(e.UniqueID) ||
		slices.ContainsFunc(e.Tags, contains)
}

// ResolveWithDependencies returns the entry with contentID from the catalog of
// contentType, followed by everything it depends on, directly or indirectly,
// nearest first. Dependencies may be of other types, and each appears once.
//
// The error wraps ErrNotFound when the entry or a dependency is unknown, and
// ErrTooLarge when there would be more than 32 entries.
func (c *Client) ResolveWithDependencies(ctx context.Context, contentType string, contentID uint32) ([]Entry, error) {
	t, err := ParseContentType(contentType)
	if err != nil {
		return nil, err
	}
	if err := checkContentID(contentID); err != nil {
		return nil, err
	}
	s, err := c.catalog(ctx, t, false)
	if err != nil {
		return nil, err
	}
	target, ok := s.byID[contentID]
	if !ok {
		return nil, fmt.Errorf("%w: no %s with content ID %d", ErrNotFound, t, contentID)
	}

	result := []Entry{cloneEntry(target)}
	seen := map[uint32]bool{contentID: true}
	for level := result; len(level) > 0; {
		var wanted []uint32
		for _, e := range level {
			for _, id := range e.Dependencies {
				if !seen[id] {
					seen[id] = true
					wanted = append(wanted, id)
				}
			}
		}
		if len(wanted) == 0 {
			break
		}
		if len(result)+len(wanted) > maxResolved {
			return nil, fmt.Errorf("%w: content %d needs more than %d entries", ErrTooLarge, contentID, maxResolved)
		}
		found, err := c.lookup(ctx, wanted, contentID)
		if err != nil {
			return nil, fmt.Errorf("resolve dependencies of content %d: %w", contentID, err)
		}
		start := len(result)
		for _, id := range wanted {
			e, ok := found[id]
			if !ok {
				return nil, fmt.Errorf("%w: dependency %d of content %d", ErrNotFound, id, contentID)
			}
			result = append(result, cloneEntry(e))
		}
		level = result[start:]
	}
	return result, nil
}

// cached returns the entry with an ID from any fresh catalog.
func (c *Client) cached(id uint32) (Entry, bool) {
	for _, cat := range c.catalogs {
		if s, _ := cat.load(); c.fresh(s) {
			if e, ok := s.byID[id]; ok {
				return e, true
			}
		}
	}
	return Entry{}, false
}

// lookup returns the entries with the given IDs, from the cache or else the
// content server. marker, unless zero, is the ID of content known to exist,
// which lets the server's answer be recognised as complete. Unknown IDs are
// missing from the result.
func (c *Client) lookup(ctx context.Context, ids []uint32, marker uint32) (map[uint32]Entry, error) {
	found := make(map[uint32]Entry, len(ids))
	var ask []uint32
	for _, id := range ids {
		if e, ok := c.cached(id); ok {
			found[id] = e
		} else {
			ask = append(ask, id)
		}
	}
	if len(ask) == 0 {
		return found, nil
	}
	if marker != 0 {
		ask = append(ask, marker)
	}
	fetched, err := c.fetchInfo(ctx, ask)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if e, ok := fetched[id]; ok {
			found[id] = e
		}
	}
	return found, nil
}

func checkContentID(id uint32) error {
	if id == 0 || id == invalidContentID {
		return fmt.Errorf("%w: content ID %d", ErrInvalidInput, id)
	}
	return nil
}
