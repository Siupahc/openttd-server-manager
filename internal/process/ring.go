// Package process supervises child processes: it runs them, captures their
// output, samples their resource usage and stops them gracefully.
package process

import (
	"sync"
	"time"
)

// DefaultRingCapacity is the capacity used by NewRingBuffer when none is given.
const DefaultRingCapacity = 500

// LogEntry is one line of a server's terminal history.
type LogEntry struct {
	// ID increases monotonically within one RingBuffer, also across Clear.
	ID        uint64    `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	Source    string    `json:"source"` // "stdout", "stderr", "console", "command", "rcon", "system"
	Origin    string    `json:"origin"` // "process", "console", "net", "system", etc.
	Line      string    `json:"line"`
}

// RingBuffer keeps the most recent log entries. It is safe for concurrent use.
type RingBuffer struct {
	mu      sync.Mutex
	entries []LogEntry // grows up to capacity, then wraps around
	next    int        // index of the oldest entry once the buffer is full
	cap     int
	lastID  uint64
}

// NewRingBuffer returns a buffer holding at most capacity entries. A capacity
// of zero or less selects DefaultRingCapacity.
func NewRingBuffer(capacity int) *RingBuffer {
	if capacity <= 0 {
		capacity = DefaultRingCapacity
	}
	return &RingBuffer{cap: capacity}
}

// Append stores a line, evicting the oldest one if the buffer is full, and
// returns the stored entry with its ID and UTC timestamp.
func (r *RingBuffer) Append(source, origin, line string) LogEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastID++
	e := LogEntry{ID: r.lastID, Timestamp: time.Now().UTC(), Source: source, Origin: origin, Line: line}
	if len(r.entries) < r.cap {
		r.entries = append(r.entries, e)
		return e
	}
	r.entries[r.next] = e
	r.next = (r.next + 1) % r.cap
	return e
}

// Entries returns a copy of the buffered entries, oldest first. It is never nil.
func (r *RingBuffer) Entries() []LogEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]LogEntry, 0, len(r.entries))
	out = append(out, r.entries[r.next:]...)
	return append(out, r.entries[:r.next]...)
}

// Clear removes all entries.
func (r *RingBuffer) Clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries, r.next = nil, 0
}
