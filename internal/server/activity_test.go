package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/openttd/settings"
)

// withActivity gives the manager of a harness an activity log.
func withActivity(t *testing.T) func(*Options) {
	return func(o *Options) {
		store, err := activity.NewStore(o.DB, activity.Options{Logger: o.Logger})
		if err != nil {
			t.Fatal(err)
		}
		o.Activity = store
	}
}

// activity returns the log of a server, oldest first, one "actor action summary"
// per entry.
func (h *harness) activity(t *testing.T, id string) []string {
	t.Helper()
	entries, err := h.opts.Activity.List(context.Background(), activity.ListFilter{ServerID: id, Limit: activity.MaxListLimit})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, e := range slices.Backward(entries) {
		lines = append(lines, e.Actor+" "+e.Action+" "+e.Summary)
	}
	return lines
}

// awaitActivity waits until the log of a server has an entry starting like each
// of want.
func (h *harness) awaitActivity(t *testing.T, id string, want ...string) {
	t.Helper()
	var lines []string
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("activity of %s:\n%s", id, strings.Join(lines, "\n"))
		}
	})
	eventually(t, "activity "+strings.Join(want, "; "), func() bool {
		lines = h.activity(t, id)
		return !slices.ContainsFunc(want, func(w string) bool {
			return !slices.ContainsFunc(lines, func(line string) bool { return strings.HasPrefix(line, w) })
		})
	})
}

func TestActorFromContext(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for want, ctx := range map[string]context.Context{
		"system": ctx, "root": WithActor(ctx, "root"),
	} {
		if got := ActorFromContext(ctx); got != want {
			t.Errorf("actor = %q, want %q", got, want)
		}
	}
	if got := ActorFromContext(WithActor(ctx, "  ")); got != activity.ActorSystem {
		t.Errorf("blank actor = %q", got)
	}
}

func TestWithoutActivityLog(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{}, "")
	for _, filter := range []activity.ListFilter{{}, {ServerID: v.ID}} {
		entries, err := h.m.ListActivity(ctx, filter)
		if err != nil || entries == nil || len(entries) != 0 {
			t.Errorf("entries = %#v, %v", entries, err)
		}
	}
	h.start(t, v.ID)
	h.awaitState(t, v.ID, StateRunning)
	h.stop(t, v.ID)
	if got := h.rec.of(events.TypeServerActivity, v.ID); len(got) != 0 {
		t.Errorf("events = %+v", got)
	}
}

func TestActivityOfUserActions(t *testing.T) {
	t.Parallel()
	h := newHarness(t, withActivity(t))
	// The context of a request that is over must not lose its entry.
	ctx := WithActor(context.Background(), "root")
	v, err := h.m.Create(ctx, CreateRequest{Name: "Logged"})
	if err != nil {
		t.Fatal(err)
	}
	id := v.ID
	h.useConsole(t, id)

	if _, err := h.m.UpdateServer(ctx, id, UpdateServerRequest{Description: ptr("d"), AutoStart: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.PatchSettings(ctx, id, map[string]any{"network.server_password": "hunter2"}); err != nil {
		t.Fatal(err)
	}
	// Nothing changes, nothing is recorded.
	if _, err := h.m.PatchSettings(ctx, id, map[string]any{"network.server_password": "hunter2"}); err != nil {
		t.Fatal(err)
	}
	raw, err := h.m.GetRawConfig(id, settings.FilePrivate)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.PutRawConfig(ctx, id, settings.FilePrivate, raw.Content); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.UploadSave(ctx, id, "up.sav", strings.NewReader(completeSave), false); err != nil {
		t.Fatal(err)
	}
	if err := h.m.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	h.awaitState(t, id, StateRunning)
	if _, err := h.m.SaveNow(ctx, id, "now"); err != nil {
		t.Fatal(err)
	}
	if err := h.m.LoadSave(ctx, id, "up.sav"); err != nil {
		t.Fatal(err)
	}
	if err := h.m.DeleteSave(ctx, id, "up.sav"); err != nil {
		t.Fatal(err)
	}
	if err := h.m.DeleteSave(ctx, id, "up.sav"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := h.m.Restart(ctx, id); err != nil {
		t.Fatal(err)
	}
	h.awaitState(t, id, StateRunning)
	if err := h.m.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	// Started without anybody asking.
	h.start(t, id)
	h.awaitState(t, id, StateRunning)

	listed, err := h.m.ListActivity(ctx, activity.ListFilter{ServerID: id, Action: "save."})
	if err != nil || len(listed) != 4 {
		t.Errorf("saves = %+v, %v", listed, err)
	}
	if _, err := h.m.ListActivity(ctx, activity.ListFilter{ServerID: "srv_000000000000"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown server = %v", err)
	}
	if err := h.m.Delete(ctx, id, true); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"root server.created Created server Logged",
		"root config.updated Updated server: description, auto start",
		"root config.updated Changed settings: network.server_password",
		"root config.updated Replaced private.cfg",
		"root save.uploaded Uploaded up.sav",
		"root server.started Server started",
		"root save.created Saved the game as now.sav",
		"root save.loaded Loaded up.sav",
		"root save.deleted Deleted up.sav",
		"root server.restarted Server restarted",
		"root server.stopped Server stopped",
		"system server.started Server started",
		"root server.stopped Server stopped for its deletion",
		"root server.deleted Deleted server Logged",
	}
	if got := h.activity(t, id); !slices.Equal(got, want) {
		t.Errorf("activity =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	eventually(t, "activity events", func() bool { return len(h.rec.of(events.TypeServerActivity, id)) == len(want) })
	entry := h.rec.of(events.TypeServerActivity, id)[0].Data.(activity.Entry)
	if entry.ID == 0 || entry.ServerID != id || entry.Actor != "root" || entry.Action != activity.ActionServerCreated || entry.CreatedAt.IsZero() {
		t.Errorf("event = %+v", entry)
	}
	all, err := h.m.ListActivity(ctx, activity.ListFilter{})
	if err != nil || len(all) != len(want) {
		t.Errorf("global log: %d entries, %v", len(all), err)
	}
}

func TestActivityOfPlayersAndSupervision(t *testing.T) {
	t.Parallel()
	h := newHarness(t, withActivity(t))
	id, session := h.startConnected(t)
	session.send(
		// The client list as polled: nobody has just joined.
		admin.ClientInfoEvent{ClientID: 3, Name: "old"},
		// Somebody joining.
		admin.ClientInfoEvent{ClientID: 4, Name: "new", CompanyID: admin.CompanySpectator},
		admin.ClientJoinEvent{ClientID: 4},
		admin.ClientInfoEvent{ClientID: admin.ServerClientID, Name: "Server"},
		admin.ClientJoinEvent{ClientID: admin.ServerClientID},
		admin.ClientQuitEvent{ClientID: 4},
		admin.ClientErrorEvent{ClientID: 4},
		admin.ClientErrorEvent{ClientID: 3, ErrorCode: admin.NetworkErrorKicked},
		admin.ClientQuitEvent{ClientID: 77},
	)
	h.sync(t, id, session, 730000)

	// A deliberate quit from the console.
	h.typeLine(t, id, "quit")
	h.awaitState(t, id, StateStopped)
	h.setMode(t, id, "crash")
	h.start(t, id)
	h.awaitState(t, id, StateCrashed)

	h.awaitActivity(t, id, "system server.crashed Server crashed: process exited unexpectedly with code 7")
	got := h.activity(t, id)
	want := []string{
		"system server.created Created server Test",
		"system server.started Server started",
		"new player.joined new joined the game",
		"new player.left new left the game",
		"old player.left old was disconnected: kicked",
		"system server.stopped Server quit",
		"system server.started Server started",
		"system server.crashed Server crashed: process exited unexpectedly with code 7: fake: assertion failed",
	}
	if !slices.Equal(got, want) {
		t.Errorf("activity =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestActivityOfAutomaticRestartsAndShutdown(t *testing.T) {
	t.Parallel()
	h := newHarness(t, withActivity(t))
	ctx := context.Background()
	crashing := h.create(t, CreateRequest{AutoRestart: true}, "crash")
	h.start(t, crashing.ID)
	h.awaitState(t, crashing.ID, StateCrashed)
	eventually(t, "automatic restarts", func() bool {
		lines := h.activity(t, crashing.ID)
		restarted := slices.Index(lines, "system server.restarted Server restarted automatically after a crash")
		return restarted > 0 && strings.HasPrefix(lines[restarted-1], "system server.crashed Server crashed: ") &&
			restarted+1 < len(lines) && strings.HasPrefix(lines[restarted+1], "system server.crashed Server crashed: ")
	})

	broken := h.create(t, CreateRequest{}, "")
	if err := os.Remove(filepath.Join(h.dir(broken.ID), "openttd.cfg")); err != nil {
		t.Fatal(err)
	}
	if err := h.m.Start(WithActor(ctx, "root"), broken.ID); err == nil {
		t.Fatal("started without a configuration")
	}
	h.awaitActivity(t, broken.ID, "system server.crashed Server failed to start: ")

	steady := h.create(t, CreateRequest{}, "")
	h.start(t, steady.ID)
	h.awaitState(t, steady.ID, StateRunning)
	if err := h.m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	h.awaitActivity(t, steady.ID, "system server.stopped Server stopped as the manager shut down")
}

func TestActivityFailureIsNotFatal(t *testing.T) {
	t.Parallel()
	h := newHarness(t, withActivity(t))
	if _, err := h.opts.DB.Exec(`CREATE TRIGGER mute BEFORE INSERT ON activity_log BEGIN SELECT RAISE(ABORT, 'mute'); END`); err != nil {
		t.Fatal(err)
	}
	v := h.create(t, CreateRequest{}, "")
	h.start(t, v.ID)
	h.awaitState(t, v.ID, StateRunning)
	h.stop(t, v.ID)
	if got := h.rec.of(events.TypeServerActivity, v.ID); len(got) != 0 {
		t.Errorf("events = %+v", got)
	}
}
