package main

import (
	"log/slog"
	"path/filepath"
	"testing"

	"openttd-server-manager/internal/db"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/webhooks"
)

func TestWebhookServiceAnnouncesChanges(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	conn, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Migrate(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	store, err := webhooks.NewStore(conn)
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus(logger)
	t.Cleanup(bus.Close)
	dispatcher, err := webhooks.NewDispatcher(webhooks.DispatcherOptions{Store: store, Bus: bus, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { shutdownDispatcher(dispatcher, logger) })
	changes, unsubscribe := bus.Subscribe(events.Filter{Types: []events.EventType{events.TypeWebhooksChanged}})
	t.Cleanup(unsubscribe)
	service := &webhookService{Store: store, dispatcher: dispatcher, bus: bus}

	// Publishing is synchronous, so the events are there once a call returns.
	expect := func(operation string, want int) {
		t.Helper()
		if got := len(changes); got != want {
			t.Errorf("%s: %d events, want %d", operation, got, want)
		}
		for len(changes) > 0 {
			<-changes
		}
	}
	if _, err := service.Create(t.Context(), webhooks.CreateRequest{}); err == nil {
		t.Error("invalid webhook created")
	}
	expect("rejected create", 0)
	hook, err := service.Create(t.Context(), webhooks.CreateRequest{Name: "n", URL: "http://127.0.0.1:1", Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	expect("create", 1)
	if _, err := service.Update(t.Context(), hook.ID, webhooks.UpdateRequest{}); err != nil {
		t.Fatal(err)
	}
	expect("update", 1)
	if err := service.Delete(t.Context(), hook.ID); err != nil {
		t.Fatal(err)
	}
	expect("delete", 1)
	if err := service.Delete(t.Context(), hook.ID); err == nil {
		t.Error("deleted twice")
	}
	expect("second delete", 0)
}
