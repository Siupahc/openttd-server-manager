package bananas

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

const (
	// maxCatalogEntries and maxCatalogBytes bound what one exchange may make
	// the client hold. The largest real catalog is far below both.
	maxCatalogEntries = 20000
	maxCatalogBytes   = 16 << 20
)

// timeouts bound an exchange with the content server.
type timeouts struct {
	total time.Duration // a whole exchange, connecting included
	first time.Duration // waiting for the first answer
	idle  time.Duration // silence after which the answers are taken as complete
}

var defaultTimeouts = timeouts{total: time.Minute, first: 15 * time.Second, idle: 5 * time.Second}

// converse sends request to the content server and passes every content info it
// answers with to handle. handle may return a further request to send, and
// reports when it has all it wanted.
//
// The protocol has no end marker. Besides handle being done, the server closing
// the connection or falling silent between two packets ends an exchange that has
// had at least one answer.
func (c *Client) converse(ctx context.Context, request []byte, handle func(Entry) (next []byte, done bool)) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeouts.total)
	defer cancel()

	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", c.tcpAddr)
	if err != nil {
		return fmt.Errorf("connect to content server: %w", err)
	}
	// Closing the connection is what unblocks I/O when ctx ends.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer func() {
		if stop() {
			// Nothing left to lose once the answers are in.
			_ = conn.Close()
		}
	}()

	fail := func(what string, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return fmt.Errorf("%s: %w", what, err)
	}
	send := func(p []byte) error {
		if err := conn.SetWriteDeadline(time.Now().Add(c.timeouts.first)); err != nil {
			return fail("send to content server", err)
		}
		if _, err := conn.Write(p); err != nil {
			return fail("send to content server", err)
		}
		return nil
	}

	if err := send(request); err != nil {
		return err
	}
	reader := bufio.NewReader(conn)
	received, size := 0, 0
	for {
		wait := c.timeouts.idle
		if received == 0 {
			wait = c.timeouts.first
		}
		if err := conn.SetReadDeadline(time.Now().Add(wait)); err != nil {
			return fail("receive from content server", err)
		}
		// Waiting for a packet to begin is kept apart from reading it: only
		// silence or a close between packets may end the exchange.
		if _, err := reader.Peek(1); err != nil {
			var netErr net.Error
			ended := errors.Is(err, io.EOF) || (errors.As(err, &netErr) && netErr.Timeout())
			switch {
			case ctx.Err() != nil || !ended:
				return fail("receive from content server", err)
			case received == 0:
				return fail("receive from content server", fmt.Errorf("%w: no answer: %w", ErrUpstream, err))
			}
			c.log.Warn("bananas: no end marker, the content server's answer may be incomplete",
				"entries", received, "cause", err)
			return nil
		}
		t, payload, err := readPacket(reader)
		if err != nil {
			return fail("receive from content server", err)
		}
		if t != packetServerInfo {
			return fmt.Errorf("%w: unexpected packet type %d", ErrUpstream, t)
		}
		entry, err := decodeInfo(payload)
		if err != nil {
			return err
		}
		received++
		size += headerLen + len(payload)
		if received > maxCatalogEntries || size > maxCatalogBytes {
			return fmt.Errorf("%w: content server sent more than %d entries or %d bytes",
				ErrTooLarge, maxCatalogEntries, maxCatalogBytes)
		}
		next, done := handle(entry)
		if done {
			return nil
		}
		if next != nil {
			if err := send(next); err != nil {
				return err
			}
		}
	}
}

// fetchCatalog lists the content of one type.
//
// To find the end of the list without waiting for silence, the first entry is
// asked about again: the server answers requests in order, so seeing it a second
// time means the list is complete.
func (c *Client) fetchCatalog(ctx context.Context, t ContentType) ([]Entry, error) {
	entries := []Entry{}
	seen := map[uint32]bool{}
	var marker uint32
	started := false
	err := c.converse(ctx, encodeInfoList(t), func(e Entry) (next []byte, done bool) {
		switch {
		case !started:
			started, marker = true, e.ContentID
			next = encodeInfoID(marker)
		case e.ContentID == marker:
			return nil, true
		}
		// An entry without a file cannot be downloaded; OpenTTD hides it too.
		if e.Type == t.String() && e.FileSize > 0 && !seen[e.ContentID] {
			seen[e.ContentID] = true
			entries = append(entries, e)
		}
		return next, false
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// fetchInfo asks about content of any type by ID. The server answers in order
// and skips unknown IDs, so the answer for the last ID, which should be one the
// server knows, completes the exchange. Unknown IDs are missing from the result.
func (c *Client) fetchInfo(ctx context.Context, ids []uint32) (map[uint32]Entry, error) {
	wanted := make(map[uint32]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	last := ids[len(ids)-1]
	found := make(map[uint32]Entry, len(ids))
	err := c.converse(ctx, encodeInfoID(ids...), func(e Entry) ([]byte, bool) {
		if wanted[e.ContentID] && e.FileSize > 0 {
			found[e.ContentID] = e
		}
		return nil, e.ContentID == last
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}
