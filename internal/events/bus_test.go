package events

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

func receive(t *testing.T, ch <-chan Event) Event {
	t.Helper()
	select {
	case evt, ok := <-ch:
		if !ok {
			t.Fatal("channel closed")
		}
		return evt
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for an event")
		return Event{}
	}
}

func expectEmpty(t *testing.T, ch <-chan Event) {
	t.Helper()
	select {
	case evt, ok := <-ch:
		if ok {
			t.Fatalf("unexpected event %+v", evt)
		}
	default:
	}
}

func TestPublishFilters(t *testing.T) {
	bus := NewBus(nil)
	defer bus.Close()

	all, _ := bus.Subscribe(Filter{})
	byServer, _ := bus.Subscribe(Filter{ServerID: "a"})
	byType, _ := bus.Subscribe(Filter{Types: []EventType{TypeServerLog}})
	both, _ := bus.Subscribe(Filter{ServerID: "b", Types: []EventType{TypeServerLog}})

	bus.Publish(Event{Type: TypeServerStateChanged, ServerID: "a"})
	bus.Publish(Event{Type: TypeServerLog, ServerID: "b"})

	first := receive(t, all)
	if first.Type != TypeServerStateChanged || first.Timestamp.IsZero() {
		t.Fatalf("unexpected first event %+v", first)
	}
	if got := receive(t, all); got.Type != TypeServerLog {
		t.Fatalf("unexpected second event %+v", got)
	}
	if got := receive(t, byServer); got.ServerID != "a" {
		t.Fatalf("server filter delivered %+v", got)
	}
	if got := receive(t, byType); got.Type != TypeServerLog {
		t.Fatalf("type filter delivered %+v", got)
	}
	if got := receive(t, both); got.ServerID != "b" {
		t.Fatalf("combined filter delivered %+v", got)
	}
	for _, ch := range []<-chan Event{all, byServer, byType, both} {
		expectEmpty(t, ch)
	}
}

func TestPublishKeepsTimestamp(t *testing.T) {
	bus := NewBus(nil)
	defer bus.Close()
	ch, _ := bus.Subscribe(Filter{})
	ts := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	bus.Publish(Event{Type: TypePong, Timestamp: ts})
	if got := receive(t, ch).Timestamp; !got.Equal(ts) {
		t.Fatalf("timestamp = %v, want %v", got, ts)
	}
}

func TestSlowSubscriberDoesNotBlock(t *testing.T) {
	var logs bytes.Buffer
	bus := NewBus(slog.New(slog.NewTextHandler(&logs, nil)))
	defer bus.Close()
	slow, _ := bus.Subscribe(Filter{Buffer: 2})
	fast, _ := bus.Subscribe(Filter{Buffer: 100})

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 50 {
			bus.Publish(Event{Type: TypeServerLog})
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("publisher blocked on a slow subscriber")
	}

	if len(slow) != 2 {
		t.Errorf("slow subscriber holds %d events, want 2", len(slow))
	}
	if len(fast) != 50 {
		t.Errorf("fast subscriber holds %d events, want 50", len(fast))
	}
	if got := strings.Count(logs.String(), "event dropped"); got != 1 {
		t.Errorf("drop warnings = %d, want 1 (rate limited):\n%s", got, logs.String())
	}
}

func TestUnsubscribe(t *testing.T) {
	bus := NewBus(nil)
	defer bus.Close()
	ch, unsubscribe := bus.Subscribe(Filter{})
	unsubscribe()
	unsubscribe()
	bus.Publish(Event{Type: TypePong})
	if _, ok := <-ch; ok {
		t.Fatal("expected a closed channel")
	}
}

func TestClose(t *testing.T) {
	bus := NewBus(nil)
	ch, unsubscribe := bus.Subscribe(Filter{})
	bus.Close()
	bus.Close()
	unsubscribe()
	bus.Publish(Event{Type: TypePong})
	if _, ok := <-ch; ok {
		t.Fatal("expected a closed channel")
	}
	late, lateUnsubscribe := bus.Subscribe(Filter{})
	lateUnsubscribe()
	if _, ok := <-late; ok {
		t.Fatal("subscribing after Close must yield a closed channel")
	}
}

func TestConcurrentUse(t *testing.T) {
	bus := NewBus(slog.New(slog.DiscardHandler))
	var wg sync.WaitGroup

	for range 8 {
		wg.Go(func() {
			for range 500 {
				bus.Publish(Event{Type: TypeServerMetrics, ServerID: "a"})
			}
		})
		wg.Go(func() {
			for range 100 {
				ch, unsubscribe := bus.Subscribe(Filter{Buffer: 4})
				select {
				case <-ch:
				default:
				}
				unsubscribe()
			}
		})
	}
	drained, _ := bus.Subscribe(Filter{})
	consumerDone := make(chan struct{})
	go func() {
		defer close(consumerDone)
		for range drained {
		}
	}()
	// Close while publishers and subscribers are still active.
	wg.Go(bus.Close)

	wg.Wait()
	select {
	case <-consumerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("consumer channel was never closed")
	}
}
