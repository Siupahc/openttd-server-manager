package server

import (
	"context"
	"errors"
	"strings"
	"testing"

	"openttd-server-manager/internal/config"
	"openttd-server-manager/internal/openttd/ini"
)

func TestAdminAccessIsOptIn(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{Name: "Metrics"}, "")
	if v.AdminAccess || v.AdminPort != 0 {
		t.Fatalf("a new server tells its admin port: %+v", v)
	}
	if _, err := h.m.GetAdminAccess(v.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("disabled: err = %v, want ErrForbidden", err)
	}
	if _, err := h.m.GetAdminAccess("srv_000000000000"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown server: err = %v, want ErrNotFound", err)
	}

	got, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{AdminAccess: ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	stored := h.stored(t, v.ID)
	if !got.AdminAccess || got.AdminPort != stored.AdminPort || !stored.AdminAccess {
		t.Errorf("view = %+v, stored = %+v", got, stored)
	}
	h.awaitConfigEvent(t, v.ID, func(s ServerView) bool { return s.AdminAccess && s.AdminPort == stored.AdminPort })

	access, err := h.m.GetAdminAccess(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	password := ini.Unquote(h.iniValue(t, v.ID, ini.SecretsConfigName, "admin_password"))
	if access.Port != stored.AdminPort || access.Password != password || password == "" || access.Running {
		t.Errorf("access = %+v, want port %d and the password of %s", access, stored.AdminPort, ini.SecretsConfigName)
	}
	// The password is only told when asked for, never with the server itself.
	h.assertNoSecret(t, v.ID, password)

	// An unrelated change keeps the access, turning it off hides the port again.
	if got, err = h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{Description: ptr("hi")}); err != nil || !got.AdminAccess {
		t.Errorf("after description change: %+v, %v", got, err)
	}
	if got, err = h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{AdminAccess: ptr(false)}); err != nil || got.AdminAccess || got.AdminPort != 0 {
		t.Errorf("after turning it off: %+v, %v", got, err)
	}
	if _, err := h.m.GetAdminAccess(v.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("turned off: err = %v, want ErrForbidden", err)
	}
}

func TestAdminAccessSurvivesRestartOfTheManager(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{Name: "Kept"}, "")
	if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{AdminAccess: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if err := h.m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	again := h.newManager(t)
	if err := again.LoadExisting(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := again.Get(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.AdminAccess || got.AdminPort == 0 {
		t.Errorf("after a restart: %+v", got)
	}
}

func TestRotateAdminPassword(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{Name: "Rotate"}, "")
	if _, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{AdminAccess: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	before, err := h.m.GetAdminAccess(v.ID)
	if err != nil {
		t.Fatal(err)
	}

	// A running OpenTTD keeps the password it started with.
	h.start(t, v.ID)
	h.awaitState(t, v.ID, StateRunning)
	if running, err := h.m.GetAdminAccess(v.ID); err != nil || !running.Running {
		t.Errorf("running: %+v, %v", running, err)
	}
	if err := h.m.RotateAdminPassword(ctx, v.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("running: err = %v, want ErrConflict", err)
	}
	if same, err := h.m.GetAdminAccess(v.ID); err != nil || same.Password != before.Password {
		t.Errorf("a refused rotation changed the password: %v", err)
	}
	h.stop(t, v.ID)
	h.awaitState(t, v.ID, StateStopped)

	if err := h.m.RotateAdminPassword(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	after, err := h.m.GetAdminAccess(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Password == before.Password || len(after.Password) != 32 || after.Port != before.Port {
		t.Errorf("after = port %d, password of %d bytes; before port %d", after.Port, len(after.Password), before.Port)
	}
	if strings.ContainsAny(after.Password, "\"\n ") {
		t.Errorf("password %q needs quoting", after.Password)
	}
	// The manager itself signs in with the new one.
	h.start(t, v.ID)
	h.await(t, v.ID, "admin connection", func(r RuntimeState) bool { return r.State == StateRunning && r.AdminConnected })
	h.stop(t, v.ID)
	h.awaitState(t, v.ID, StateStopped)
}

func TestAdminPortsComeFromTheConfiguredRange(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) {
		// The first port of the range is a game port, which is skipped.
		o.Config.PortRangeStart, o.Config.PortRangeEnd = 15000, 15001
		o.Config.AdminPortRangeStart, o.Config.AdminPortRangeEnd = 15001, 15003
	})
	first := h.create(t, CreateRequest{Name: "First"}, "")
	second := h.create(t, CreateRequest{Name: "Second"}, "")
	if a, b := h.stored(t, first.ID).AdminPort, h.stored(t, second.ID).AdminPort; a != 15002 || b != 15003 {
		t.Errorf("admin ports = %d, %d, want 15002, 15003", a, b)
	}
	if _, err := h.m.Create(context.Background(), CreateRequest{Name: "Third", GamePort: 15010}); !errors.Is(err, ErrNoPortsAvailable) {
		t.Errorf("range used up: err = %v, want ErrNoPortsAvailable", err)
	}

	// A configuration that names no range gets the default one.
	if got := adminPorts(config.Config{}); got != (portRange{config.DefaultAdminPortRangeStart, config.DefaultAdminPortRangeEnd}) {
		t.Errorf("default admin ports = %+v", got)
	}
}
