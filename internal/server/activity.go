package server

import (
	"context"
	"fmt"
	"strings"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
)

// activityTimeout bounds the write of one activity entry.
const activityTimeout = 5 * time.Second

type actorKey struct{}

// WithActor returns a context that attributes the operations run with it to
// actor in the activity log.
func WithActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

// ActorFromContext returns the actor of ctx, activity.ActorSystem if there is
// none.
func ActorFromContext(ctx context.Context) string {
	if actor, ok := ctx.Value(actorKey{}).(string); ok && strings.TrimSpace(actor) != "" {
		return actor
	}
	return activity.ActorSystem
}

// activityNote is an entry that is known while a lock is held and recorded once
// it has been released.
type activityNote struct {
	actor, action, summary string
}

// noteFrom attributes an action to the actor of ctx.
func noteFrom(ctx context.Context, action, summary string) activityNote {
	return activityNote{actor: ActorFromContext(ctx), action: action, summary: summary}
}

// systemNote attributes an action to the manager or the game.
func systemNote(action, summary string) activityNote {
	return activityNote{actor: activity.ActorSystem, action: action, summary: summary}
}

// recordActivity adds an entry to the activity log and publishes it. A failure
// is only logged: what it describes has happened already, and a caller that
// left must not make the entry disappear. It must not be called with i.mu held.
func (m *Manager) recordActivity(ctx context.Context, serverID, actor, action, summary string) {
	if m.activity == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), activityTimeout)
	defer cancel()
	entry, err := m.activity.Record(ctx, serverID, actor, action, redactSecrets(summary))
	if err != nil {
		m.logger.Warn("record activity", "serverId", serverID, "action", action, "error", err)
		return
	}
	m.bus.Publish(events.Event{Type: events.TypeServerActivity, ServerID: serverID, Data: entry})
}

// record is recordActivity for a note; the zero note is ignored.
func (m *Manager) record(ctx context.Context, serverID string, note activityNote) {
	if note.action != "" {
		m.recordActivity(ctx, serverID, note.actor, note.action, note.summary)
	}
}

// ListActivity returns the entries of the activity log matching filter, newest
// first. It is never nil unless there is an error.
func (m *Manager) ListActivity(ctx context.Context, filter activity.ListFilter) ([]activity.Entry, error) {
	if filter.ServerID != "" {
		if _, err := m.lookup(filter.ServerID); err != nil {
			return nil, err
		}
	}
	if m.activity == nil {
		return []activity.Entry{}, nil
	}
	entries, err := m.activity.List(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("list server activity: %w", err)
	}
	return entries, nil
}
