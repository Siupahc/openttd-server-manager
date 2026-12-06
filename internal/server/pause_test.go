package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
)

func TestPauseNotice(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		line   string
		paused bool
		ok     bool
	}{
		{"Game paused.", true, true},
		{"Game paused", true, true},
		{"Game paused (manual)", true, true},
		{"Game paused (not enough players)", true, true},
		{"*** Game paused (players joining)", true, true},
		{"‎‏*** Game paused (manual)", true, true},
		{"Game is already paused.", true, true},
		{"The game is paused", true, true},
		{"game PAUSED (Manual)", true, true},
		{"Game unpaused.", false, true},
		{"Game unpaused (enough players)", false, true},
		{"*** Game unpaused (manual)", false, true},
		{"Game is already unpaused.", false, true},
		{"The game is unpaused.", false, true},
		// Chat and other text that merely mentions pausing.
		{"[All] bob: Game paused", false, false},
		{"[All] bob: game unpaused (manual)", false, false},
		{"*** bob has joined the game", false, false},
		{"Game paused by the server owner", false, false},
		{"Game pausedness", false, false},
		{"Game unpausedx", false, false},
		{"Game cannot be unpaused manually; disable pause_on_join/min_active_clients.", false, false},
		{"Unpaused", false, false},
		{"", false, false},
	} {
		if paused, ok := pauseNotice(tc.line); paused != tc.paused || ok != tc.ok {
			t.Errorf("pauseNotice(%q) = %v, %v; want %v, %v", tc.line, paused, ok, tc.paused, tc.ok)
		}
	}
}

func TestUnpauseRefused(t *testing.T) {
	t.Parallel()
	for line, want := range map[string]bool{
		"Game cannot be unpaused manually; disable pause_on_join/min_active_clients.": true,
		"Not enough players":               true,
		"You cannot unpause the game":      true,
		"The game is still paused":         true,
		"Game unpaused.":                   false,
		"Game unpaused (enough players)":   false,
		"Game paused (not enough players)": false,
		"Game is already unpaused.":        false,
		"":                                 false,
	} {
		if got := unpauseRefused(line); got != want {
			t.Errorf("unpauseRefused(%q) = %v, want %v", line, got, want)
		}
	}
}

// fakePause answers the pause commands of a session with the given output.
type fakePause struct {
	mu       sync.Mutex
	commands []string
	answers  map[string][]string
	fail     error
}

func usePause(session *fakeAdmin) *fakePause {
	f := &fakePause{answers: map[string][]string{}}
	next := session.onRcon
	session.onRcon = func(command string) ([]admin.RconLine, error) {
		if command != "pause" && command != "unpause" {
			return next(command)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.commands = append(f.commands, command)
		if f.fail != nil {
			return nil, f.fail
		}
		return rconLines(f.answers[command]...), nil
	}
	return f
}

func (f *fakePause) answer(command string, output ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[command] = output
}

func (f *fakePause) history() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.commands)
}

// pausedStates returns the paused flag of the state changes of a server, without
// repetitions.
func pausedStates(r *recorder, id string) []bool {
	var states []bool
	for _, e := range r.of(events.TypeServerStateChanged, id) {
		p := e.Data.(RuntimeState).Paused
		if len(states) == 0 || states[len(states)-1] != p {
			states = append(states, p)
		}
	}
	return states
}

var syncSeq atomic.Int64

// awaitPausedStates waits for the published paused flags of a server.
func (h *harness) awaitPausedStates(t *testing.T, id string, want ...bool) {
	t.Helper()
	eventually(t, fmt.Sprintf("paused states %v", want), func() bool { return slices.Equal(pausedStates(h.rec, id), want) })
}

// say sends console lines and waits until the bridge has handled them, without
// touching the game date: a line of its own follows, which no earlier one
// repeats.
func (h *harness) say(t *testing.T, id string, session *fakeAdmin, lines ...string) {
	t.Helper()
	for _, line := range lines {
		session.send(admin.ConsoleEvent{Origin: "console", Message: line})
	}
	done := fmt.Sprintf("sync #%d", syncSeq.Add(1))
	session.send(admin.ConsoleEvent{Origin: "console", Message: done})
	h.awaitLog(t, id, SourceConsole, done)
}

func TestPauseAndUnpause(t *testing.T) {
	t.Parallel()
	h := newHarness(t, withActivity(t))
	ctx := WithActor(context.Background(), "root")
	id, session := h.startConnected(t)
	f := usePause(session)

	if h.view(t, id).Runtime.Paused {
		t.Fatal("a fresh server is paused")
	}
	if err := h.m.Pause(ctx, id); err != nil {
		t.Fatal(err)
	}
	if !h.view(t, id).Runtime.Paused {
		t.Error("not paused after Pause")
	}
	// The same notice, as the console announces it, changes nothing.
	h.say(t, id, session, "Game paused (manual)")
	if !h.view(t, id).Runtime.Paused {
		t.Error("the notice of our own pause unpaused the game")
	}
	if err := h.m.Unpause(ctx, id); err != nil {
		t.Fatal(err)
	}
	if h.view(t, id).Runtime.Paused {
		t.Error("still paused after Unpause")
	}

	if got := f.history(); !slices.Equal(got, []string{"pause", "unpause"}) {
		t.Errorf("commands = %v", got)
	}
	h.awaitPausedStates(t, id, false, true, false)
	want := []string{"root server.paused Paused the game", "root server.unpaused Resumed the game"}
	got := slices.DeleteFunc(h.activity(t, id), func(l string) bool { return !strings.Contains(l, "paused ") })
	if !slices.Equal(got, want) {
		t.Errorf("activity = %v, want %v", got, want)
	}
}

func TestPauseAnswers(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	id, session := h.startConnected(t)
	f := usePause(session)

	// A console that prints what it did, or that there was nothing to do.
	f.answer("pause", "Game paused.")
	if err := h.m.Pause(ctx, id); err != nil || !h.view(t, id).Runtime.Paused {
		t.Fatalf("pause = %v, %+v", err, h.view(t, id).Runtime)
	}
	f.answer("pause", "Game is already paused.")
	if err := h.m.Pause(ctx, id); err != nil || !h.view(t, id).Runtime.Paused {
		t.Fatalf("pause again = %v", err)
	}
	f.answer("unpause", "Game unpaused (manual)")
	if err := h.m.Unpause(ctx, id); err != nil || h.view(t, id).Runtime.Paused {
		t.Fatalf("unpause = %v", err)
	}
	f.answer("unpause", "Game is already unpaused.")
	if err := h.m.Unpause(ctx, id); err != nil || h.view(t, id).Runtime.Paused {
		t.Fatalf("unpause again = %v", err)
	}
	// Answers that change nothing are not news.
	h.awaitPausedStates(t, id, false, true, false)

	// A command that fails is not a pause.
	f.mu.Lock()
	f.fail = admin.ErrClosed
	f.mu.Unlock()
	if err := h.m.Pause(ctx, id); !errors.Is(err, ErrAdminUnavailable) || h.view(t, id).Runtime.Paused {
		t.Errorf("pause on a closed session = %v", err)
	}
}

func TestUnpauseRefusedByOpenTTD(t *testing.T) {
	t.Parallel()
	h := newHarness(t, withActivity(t))
	ctx := WithActor(context.Background(), "root")
	id, session := h.startConnected(t)
	f := usePause(session)

	// The server is held by min_active_clients: nobody played yet.
	h.say(t, id, session, "Game paused (not enough players)")
	h.await(t, id, "paused", func(r RuntimeState) bool { return r.Paused })
	f.answer("unpause", "Game cannot be unpaused manually; disable pause_on_join/min_active_clients.")
	err := h.m.Unpause(ctx, id)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("unpause = %v, want a conflict", err)
	}
	if !h.view(t, id).Runtime.Paused {
		t.Error("the game was shown as resumed")
	}
	for _, answer := range []string{"Not enough players", "The game is still paused"} {
		f.answer("unpause", answer)
		if err := h.m.Unpause(ctx, id); !errors.Is(err, ErrConflict) {
			t.Errorf("unpause answered %q = %v, want a conflict", answer, err)
		}
	}
	if got := h.activity(t, id); slices.ContainsFunc(got, func(l string) bool { return l == "root server.unpaused Resumed the game" }) {
		t.Errorf("a refused unpause was logged: %v", got)
	}
	// A refusal that we were not told about: the game is paused all the same.
	h.say(t, id, session, "Game unpaused (enough players)")
	h.await(t, id, "unpaused", func(r RuntimeState) bool { return !r.Paused })
	f.answer("unpause", "Game cannot be unpaused manually; disable pause_on_join/min_active_clients.")
	if err := h.m.Unpause(ctx, id); !errors.Is(err, ErrConflict) || !h.view(t, id).Runtime.Paused {
		t.Errorf("unpause = %v, paused = %v", err, h.view(t, id).Runtime.Paused)
	}
}

func TestPauseNeedsARunningServer(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{}, "")
	for name, call := range map[string]func(context.Context, string) error{"pause": h.m.Pause, "unpause": h.m.Unpause} {
		if err := call(ctx, v.ID); !errors.Is(err, ErrNotRunning) {
			t.Errorf("%s while stopped = %v", name, err)
		}
		if err := call(ctx, "srv_000000000000"); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s of an unknown server = %v", name, err)
		}
	}
}

func TestPauseFollowsTheConsole(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	id, session := h.startConnected(t)

	for _, notice := range []string{"Game paused (not enough players)", "‎*** Game paused (manual)"} {
		h.say(t, id, session, notice)
		h.await(t, id, "paused by "+notice, func(r RuntimeState) bool { return r.Paused })
		h.say(t, id, session, "Game unpaused (enough players)")
		h.await(t, id, "unpaused", func(r RuntimeState) bool { return !r.Paused })
	}
	// Chat and other text that only mentions it.
	for _, line := range []string{"[All] bob: Game paused", "*** bob has joined the game", "Game paused by bob"} {
		h.say(t, id, session, line)
		if h.view(t, id).Runtime.Paused {
			t.Fatalf("%q paused the game", line)
		}
	}
	h.awaitPausedStates(t, id, false, true, false, true, false)
}

func TestTheGameDateUnpauses(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	id, session := h.startConnected(t)

	h.say(t, id, session, "Game paused (manual)")
	h.await(t, id, "paused", func(r RuntimeState) bool { return r.Paused })
	// The date that is already known, as a poll answers it, is no progress.
	session.send(admin.DateEvent{Date: fakeWelcome.StartDate})
	h.say(t, id, session, "after the poll")
	if !h.view(t, id).Runtime.Paused {
		t.Fatal("a repeated date unpaused the game")
	}
	// A new day means the clock is running, whatever was announced.
	h.sync(t, id, session, fakeWelcome.StartDate+1)
	if r := h.view(t, id).Runtime; r.Paused {
		t.Errorf("paused while the date advances: %+v", r)
	}
	h.awaitPausedStates(t, id, false, true, false)
}

func TestPauseDoesNotSurviveAnotherGameOrProcess(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	id, session := h.startConnected(t)

	h.say(t, id, session, "Game paused (manual)")
	h.await(t, id, "paused", func(r RuntimeState) bool { return r.Paused })
	next := fakeWelcome
	next.MapWidth = 512
	session.send(admin.NewGameEvent{}, admin.WelcomeEvent{WelcomeInfo: next})
	h.await(t, id, "new map", func(r RuntimeState) bool { return r.MapWidth == 512 })
	if h.view(t, id).Runtime.Paused {
		t.Error("a new game starts paused")
	}

	h.say(t, id, session, "Game paused (manual)")
	h.await(t, id, "paused again", func(r RuntimeState) bool { return r.Paused })
	h.stop(t, id)
	if h.view(t, id).Runtime.Paused {
		t.Error("a stopped server is paused")
	}
	h.start(t, id)
	h.net.session(t, 2)
	if r := h.await(t, id, "running", func(r RuntimeState) bool { return r.State == StateRunning }); r.Paused {
		t.Error("a restarted server is paused")
	}
	if err := h.m.Pause(ctx, id); err != nil {
		t.Errorf("pause after a restart = %v", err)
	}
}
