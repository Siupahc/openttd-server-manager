package server

import (
	"context"
	"fmt"
	"strings"

	"openttd-server-manager/internal/activity"
)

// pauseNotices start the lines with which the OpenTTD 15.3 console reports that
// the game was paused or unpaused, compared in lower case. A pause or unpause
// announces itself as "Game paused (manual)" or "Game unpaused (enough
// players)": the reason is in parentheses. The "pause" and "unpause" commands
// answer "Game is already paused." and "Game is already unpaused." when they
// change nothing.
var pauseNotices = []struct {
	prefix string
	paused bool
}{
	{"game paused", true},
	{"game is already paused", true},
	{"the game is paused", true},
	{"game unpaused", false},
	{"game is already unpaused", false},
	{"the game is unpaused", false},
}

// pauseNotice tells whether a console line reports the game paused or unpaused.
// Only a line that is nothing but such a notice counts, with an optional reason
// in parentheses: a chat line or any other text that mentions pausing does not.
func pauseNotice(line string) (paused, ok bool) {
	text := strings.TrimLeft(line, directionMarks+" \t")
	// Server messages are announced with a "*** " that the console keeps.
	text = strings.TrimLeft(strings.TrimPrefix(text, "***"), directionMarks+" \t")
	text = strings.ToLower(strings.TrimSpace(text))
	for _, n := range pauseNotices {
		rest, found := strings.CutPrefix(text, n.prefix)
		if found && (rest == "" || rest[0] == '.' || strings.HasPrefix(rest, " (")) {
			return n.paused, true
		}
	}
	return false, false
}

// unpauseRefusals are what the output of "unpause" says when OpenTTD leaves the
// game paused: it is held by pause_on_join or min_active_clients, which a
// command cannot override, or it is in an error state.
var unpauseRefusals = []string{
	"cannot be unpaused",
	"cannot unpause",
	"is still paused",
	"not enough players",
}

// unpauseRefused reports whether a line of the output of "unpause" says that
// the game stays paused.
func unpauseRefused(line string) bool {
	if _, notice := pauseNotice(line); notice {
		return false // "Game paused (not enough players)" is not an answer
	}
	text := strings.ToLower(line)
	for _, marker := range unpauseRefusals {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

// setPaused records that the game of the process x is paused or not, and tells
// the clients if that is news.
func (m *Manager) setPaused(i *instance, x *execution, paused bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.run != x || i.live.paused == paused {
		return
	}
	i.live.paused = paused
	m.publishStateLocked(i)
}

// Pause stops the game clock of a running server.
func (m *Manager) Pause(ctx context.Context, id string) error {
	return m.changePause(ctx, id, true)
}

// Unpause resumes the game of a running server. It fails with ErrConflict while
// OpenTTD itself holds the game paused, as it does for a server that has fewer
// active players than min_active_clients.
func (m *Manager) Unpause(ctx context.Context, id string) error {
	return m.changePause(ctx, id, false)
}

func (m *Manager) changePause(ctx context.Context, id string, pause bool) error {
	i, err := m.lookup(id)
	if err != nil {
		return err
	}
	if m.isClosing() {
		return errShuttingDown
	}
	client, x, err := i.adminSession()
	if err != nil {
		return err
	}

	command, action, summary := "unpause", activity.ActionServerUnpaused, "Resumed the game"
	if pause {
		command, action, summary = "pause", activity.ActionServerPaused, "Paused the game"
	}
	lines, err := m.moderate(ctx, i, client, command)
	if err != nil {
		return fmt.Errorf("%s server %s: %w", command, id, err)
	}
	if !pause {
		for _, l := range lines {
			if text := consoleLine(l); unpauseRefused(text) {
				// Whatever holds the game, it is paused.
				m.setPaused(i, x, true)
				return fmt.Errorf("%w: server %s cannot be unpaused: OpenTTD: %s", ErrConflict, id, text)
			}
		}
	}
	m.setPaused(i, x, pause)
	m.record(ctx, id, noteFrom(ctx, action, summary))
	return nil
}
