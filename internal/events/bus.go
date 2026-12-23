// Package events implements the typed in-process publish/subscribe bus that
// carries all live state of the manager.
package events

import (
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// EventType identifies the kind of an Event.
type EventType string

// Standard event types of the WebSocket protocol.
const (
	TypeSystemHello            EventType = "system.hello"
	TypeSnapshot               EventType = "snapshot"
	TypePong                   EventType = "pong"
	TypeError                  EventType = "error"
	TypeServerCreated          EventType = "server.created"
	TypeServerDeleted          EventType = "server.deleted"
	TypeServerStateChanged     EventType = "server.state_changed"
	TypeServerLog              EventType = "server.log"
	TypeServerConsole          EventType = "server.console"
	TypeServerChat             EventType = "server.chat"
	TypeServerPlayersUpdated   EventType = "server.players_updated"
	TypeServerCompaniesUpdated EventType = "server.companies_updated"
	TypeServerDateChanged      EventType = "server.date_changed"
	TypeServerMetrics          EventType = "server.metrics"
	TypeServerRconResult       EventType = "server.rcon_result"
	TypeServerConfigChanged    EventType = "server.config_changed"
	TypeServerSavesChanged     EventType = "server.saves_changed"
	TypeServerActivity         EventType = "server.activity"
	TypeServerBansChanged      EventType = "server.bans_changed"
	TypeServerBackupsChanged   EventType = "server.backups_changed"
	TypeServerEconomyRecorded  EventType = "server.economy_recorded"
	TypeServerBuildActivity    EventType = "server.build_activity"
	TypeNewGRFsChanged         EventType = "newgrfs.changed"
	TypeWebhooksChanged        EventType = "webhooks.changed"
	TypeVersionsChanged        EventType = "versions.changed"
)

// Event is a single message on the bus. Data is shared between all
// subscribers and must not be mutated after it has been published.
type Event struct {
	Type      EventType `json:"type"`
	ServerID  string    `json:"serverId"`
	Timestamp time.Time `json:"timestamp"`
	Data      any       `json:"data"`
}

// DefaultBuffer is the channel capacity used when Filter.Buffer is not set.
const DefaultBuffer = 256

// dropLogEvery limits the log volume produced by a persistently slow subscriber.
const dropLogEvery = 1000

// Filter selects the events a subscription receives. The zero value matches
// every event.
type Filter struct {
	// ServerID restricts delivery to one server when not empty.
	ServerID string
	// Types restricts delivery to the listed types when not empty.
	Types []EventType
	// Buffer overrides the subscription channel capacity when positive.
	Buffer int
}

type subscriber struct {
	ch       chan Event
	serverID string
	types    []EventType
	dropped  atomic.Uint64
}

func (s *subscriber) matches(evt Event) bool {
	if s.serverID != "" && s.serverID != evt.ServerID {
		return false
	}
	return len(s.types) == 0 || slices.Contains(s.types, evt.Type)
}

// Bus fans events out to subscribers. It is safe for concurrent use.
type Bus struct {
	logger *slog.Logger

	// mu is held for reading while sending and for writing while closing
	// channels, which guarantees that nothing sends on a closed channel.
	mu     sync.RWMutex
	subs   map[*subscriber]struct{}
	closed bool
}

// NewBus creates an empty bus. A nil logger selects slog.Default.
func NewBus(logger *slog.Logger) *Bus {
	if logger == nil {
		logger = slog.Default()
	}
	return &Bus{logger: logger, subs: make(map[*subscriber]struct{})}
}

// Subscribe registers a new subscription. The returned function removes it and
// closes the channel; it may be called any number of times. Subscribing to a
// closed bus yields an already closed channel.
func (b *Bus) Subscribe(filter Filter) (<-chan Event, func()) {
	size := filter.Buffer
	if size <= 0 {
		size = DefaultBuffer
	}
	sub := &subscriber{
		ch:       make(chan Event, size),
		serverID: filter.ServerID,
		types:    slices.Clone(filter.Types),
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		close(sub.ch)
		return sub.ch, func() {}
	}
	b.subs[sub] = struct{}{}
	return sub.ch, func() { b.unsubscribe(sub) }
}

func (b *Bus) unsubscribe(sub *subscriber) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.subs[sub]; !ok {
		return
	}
	delete(b.subs, sub)
	close(sub.ch)
}

// Publish delivers evt to every matching subscriber without ever blocking: if a
// subscriber's buffer is full the event is dropped for that subscriber. A zero
// Timestamp is replaced by the current time. Publishing on a closed bus is a
// no-op.
func (b *Bus) Publish(evt Event) {
	if evt.Timestamp.IsZero() {
		evt.Timestamp = time.Now().UTC()
	}

	var slowest uint64
	b.mu.RLock()
	for sub := range b.subs {
		if !sub.matches(evt) {
			continue
		}
		select {
		case sub.ch <- evt:
		default:
			if n := sub.dropped.Add(1); n == 1 || n%dropLogEvery == 0 {
				slowest = max(slowest, n)
			}
		}
	}
	b.mu.RUnlock()

	// Log outside the lock so a slow log sink cannot stall other bus users.
	if slowest > 0 {
		b.logger.Warn("event dropped: subscriber buffer full",
			"type", evt.Type, "serverId", evt.ServerID, "droppedTotal", slowest)
	}
}

// Close closes every subscription channel. It is safe to call more than once
// and concurrently with Publish and unsubscribe.
func (b *Bus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for sub := range b.subs {
		close(sub.ch)
	}
	clear(b.subs)
}
