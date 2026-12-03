package bananas

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
)

// MaxDownloadBytes is the largest download accepted, both compressed and
// decompressed.
const MaxDownloadBytes int64 = 64 << 20

const (
	maxIndexBytes = 64 << 10
	maxStemBytes  = 100
	maxRedirects  = 10

	// tcpOnlyPrefix starts the URL of content the resolver only offers over the
	// TCP protocol.
	tcpOnlyPrefix = "ottd"
)

// reservedStems are the Windows device names, which cannot name a file.
var reservedStems = []string{
	"CON", "PRN", "AUX", "NUL",
	"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
	"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
}

// download is where the resolver says a piece of content can be fetched.
type download struct {
	size int64 // of the compressed file
	url  *url.URL
}

// Download fetches a piece of content and decompresses it to a tar archive.
// Dependencies are not included; see ResolveWithDependencies.
//
// The error wraps ErrNotFound for unknown content and ErrTooLarge for content
// over MaxDownloadBytes.
func (c *Client) Download(ctx context.Context, contentID uint32) (DownloadedArchive, error) {
	archive, err := c.download(ctx, contentID)
	if err != nil {
		return DownloadedArchive{}, fmt.Errorf("download content %d: %w", contentID, err)
	}
	return archive, nil
}

func (c *Client) download(ctx context.Context, contentID uint32) (DownloadedArchive, error) {
	if err := checkContentID(contentID); err != nil {
		return DownloadedArchive{}, err
	}
	// The resolver goes first: it answers at once for unknown content, where the
	// content server stays silent.
	d, err := c.resolveDownload(ctx, contentID)
	if err != nil {
		return DownloadedArchive{}, err
	}
	found, err := c.lookup(ctx, []uint32{contentID}, 0)
	if err != nil {
		return DownloadedArchive{}, fmt.Errorf("look up content: %w", err)
	}
	entry, ok := found[contentID]
	if !ok {
		return DownloadedArchive{}, fmt.Errorf("%w: the content server does not describe it", ErrNotFound)
	}

	body, err := c.fetch(ctx, http.MethodGet, d.url.String(), "", c.maxDownload)
	if err != nil {
		return DownloadedArchive{}, fmt.Errorf("fetch archive: %w", err)
	}
	if int64(len(body)) != d.size {
		return DownloadedArchive{}, fmt.Errorf("%w: archive has %d bytes, expected %d", ErrUpstream, len(body), d.size)
	}
	data, err := gunzip(body, c.maxDownload)
	if err != nil {
		return DownloadedArchive{}, err
	}
	return DownloadedArchive{Entry: cloneEntry(entry), Filename: tarName(d.url, contentID), TarData: data}, nil
}

// resolveDownload asks the resolver where to fetch a piece of content.
func (c *Client) resolveDownload(ctx context.Context, contentID uint32) (download, error) {
	id := strconv.FormatUint(uint64(contentID), 10)
	body, err := c.fetch(ctx, http.MethodPost, c.indexURL, id+"\n", maxIndexBytes)
	if err != nil {
		return download{}, fmt.Errorf("resolve download: %w", err)
	}
	// Each line is "<content id>,<type>,<file size>,<url>".
	for line := range strings.Lines(string(body)) {
		fields := strings.SplitN(strings.TrimSpace(line), ",", 4)
		if len(fields) == 1 && fields[0] == "" {
			continue
		}
		if len(fields) != 4 {
			return download{}, fmt.Errorf("%w: malformed resolver line", ErrUpstream)
		}
		if fields[0] != id {
			continue
		}
		size, err := strconv.ParseUint(fields[2], 10, 32)
		if err != nil || size == 0 {
			return download{}, fmt.Errorf("%w: resolver gave file size %q", ErrUpstream, fields[2])
		}
		if int64(size) > c.maxDownload {
			return download{}, fmt.Errorf("%w: %d bytes, at most %d are accepted", ErrTooLarge, size, c.maxDownload)
		}
		if strings.HasPrefix(fields[3], tcpOnlyPrefix) {
			return download{}, fmt.Errorf("%w: content is not offered over HTTPS", ErrUpstream)
		}
		u, err := url.Parse(fields[3])
		if err != nil || u.Host == "" || u.User != nil || !c.allowedScheme(u.Scheme) {
			return download{}, fmt.Errorf("%w: resolver gave unacceptable URL %q", ErrUpstream, fields[3])
		}
		return download{size: int64(size), url: u}, nil
	}
	return download{}, fmt.Errorf("%w: the resolver has no download", ErrNotFound)
}

// allowedScheme reports whether content may be fetched over a scheme. Plain HTTP
// is only accepted when the resolver itself is configured to use it.
func (c *Client) allowedScheme(scheme string) bool {
	return scheme == "https" || (scheme == "http" && strings.HasPrefix(strings.ToLower(c.indexURL), "http://"))
}

// fetch performs an HTTP request and returns the body of a 200 response of at
// most limit bytes.
func (c *Client) fetch(ctx context.Context, method, target, body string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "text/plain")
	}

	// Redirects must not lead anywhere the resolver could not have.
	client := *c.http
	next := client.CheckRedirect
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if !c.allowedScheme(r.URL.Scheme) {
			return fmt.Errorf("%w: redirect to %s is not allowed", ErrUpstream, r.URL.Scheme)
		}
		if next != nil {
			return next(r, via)
		}
		if len(via) >= maxRedirects {
			return fmt.Errorf("%w: too many redirects", ErrUpstream)
		}
		return nil
	}

	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	// The body is read in full or abandoned; closing cannot lose anything.
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP status %d", ErrUpstream, res.StatusCode)
	}
	if res.ContentLength > limit {
		return nil, fmt.Errorf("%w: %d bytes, at most %d are accepted", ErrTooLarge, res.ContentLength, limit)
	}
	return readLimited(res.Body, limit)
}

// readLimited reads all of r, failing with ErrTooLarge beyond limit bytes.
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: more than %d bytes", ErrTooLarge, limit)
	}
	return data, nil
}

// gunzip decompresses a .tar.gz into a tar archive of at most limit bytes.
func gunzip(compressed []byte, limit int64) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("%w: archive is not gzip: %w", ErrUpstream, err)
	}
	// Reading to the end verifies the checksum; there is nothing to flush.
	defer func() { _ = zr.Close() }()
	data, err := readLimited(zr, limit)
	if errors.Is(err, ErrTooLarge) {
		return nil, fmt.Errorf("decompress archive: %w", err)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: decompress archive: %w", ErrUpstream, err)
	}
	if _, err := tar.NewReader(bytes.NewReader(data)).Next(); err != nil {
		return nil, fmt.Errorf("%w: download is not a tar archive: %w", ErrUpstream, err)
	}
	return data, nil
}

// tarName derives a filename that is safe on any system from the URL of a
// .tar.gz download.
func tarName(u *url.URL, contentID uint32) string {
	stem := path.Base(u.Path)
	for _, ext := range []string{".gz", ".tar"} {
		if len(stem) >= len(ext) && strings.EqualFold(stem[len(stem)-len(ext):], ext) {
			stem = stem[:len(stem)-len(ext)]
		}
	}
	stem = strings.Map(func(c rune) rune {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.ContainsRune("._+-", c):
			return c
		}
		return '_'
	}, stem)
	stem = strings.Trim(stem[:min(len(stem), maxStemBytes)], ".")
	device := func(reserved string) bool {
		first, _, _ := strings.Cut(stem, ".")
		return strings.EqualFold(first, reserved)
	}
	if strings.Trim(stem, "_") == "" || slices.ContainsFunc(reservedStems, device) {
		stem = fmt.Sprintf("content-%d", contentID)
	}
	return stem + ".tar"
}
