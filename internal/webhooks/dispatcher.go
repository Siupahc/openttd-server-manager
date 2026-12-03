package webhooks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
)

const (
	workerCount    = 2
	queueSize      = 128
	defaultTimeout = 10 * time.Second
	storeTimeout   = 5 * time.Second
	maxRedirects   = 10
	// maxDrainBytes bounds how much of a response is read to reuse a connection.
	maxDrainBytes = 64 << 10
)

// DispatcherOptions configures a Dispatcher.
type DispatcherOptions struct {
	Store *Store      // required
	Bus   *events.Bus // required
	// ServerName resolves the display name of a server. Optional.
	ServerName func(serverID string) string
	// HTTPClient defaults to a client with a 10 s timeout. A client without a
	// CheckRedirect function is copied and given the default redirect policy.
	HTTPClient *http.Client
	// Logger defaults to slog.Default.
	Logger *slog.Logger
}

type delivery struct {
	hook    record
	payload Payload
}

// Dispatcher forwards activity events to the matching webhooks. Deliveries are
// made once, without retries, in no guaranteed order, and are dropped when the
// queue is full.
type Dispatcher struct {
	store      *Store
	bus        *events.Bus
	serverName func(string) string
	client     *http.Client
	logger     *slog.Logger

	// ctx is canceled to abort pending deliveries when Shutdown runs out of time.
	ctx         context.Context
	cancel      context.CancelFunc
	queue       chan delivery
	unsubscribe func()
	done        chan struct{} // closed once all goroutines have returned
}

// NewDispatcher subscribes to the activity events of the bus and starts the
// delivery workers. Call Shutdown to stop them.
func NewDispatcher(opts DispatcherOptions) (*Dispatcher, error) {
	if opts.Store == nil {
		return nil, errors.New("new webhook dispatcher: nil store")
	}
	if opts.Bus == nil {
		return nil, errors.New("new webhook dispatcher: nil event bus")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	client := &http.Client{Timeout: defaultTimeout}
	if opts.HTTPClient != nil {
		copied := *opts.HTTPClient
		client = &copied
	}
	if client.CheckRedirect == nil {
		client.CheckRedirect = checkRedirect
	}

	ctx, cancel := context.WithCancel(context.Background())
	d := &Dispatcher{
		store:      opts.Store,
		bus:        opts.Bus,
		serverName: opts.ServerName,
		client:     client,
		logger:     opts.Logger,
		ctx:        ctx,
		cancel:     cancel,
		queue:      make(chan delivery, queueSize),
		done:       make(chan struct{}),
	}
	ch, unsubscribe := opts.Bus.Subscribe(events.Filter{Types: []events.EventType{events.TypeServerActivity}})
	d.unsubscribe = unsubscribe

	var wg sync.WaitGroup
	wg.Go(func() { d.route(ch) })
	for range workerCount {
		wg.Go(d.work)
	}
	go func() {
		wg.Wait()
		cancel()
		close(d.done)
	}()
	return d, nil
}

// route turns events into queued deliveries until the subscription is closed.
func (d *Dispatcher) route(ch <-chan events.Event) {
	defer close(d.queue)
	for evt := range ch {
		if d.ctx.Err() != nil {
			continue
		}
		entry, ok := evt.Data.(activity.Entry)
		if !ok {
			d.logger.Warn("webhooks: unexpected activity event data", "type", fmt.Sprintf("%T", evt.Data))
			continue
		}
		d.enqueue(evt, entry)
	}
}

// enqueue queues one delivery of entry for every matching webhook.
func (d *Dispatcher) enqueue(evt events.Event, entry activity.Entry) {
	serverID := entry.ServerID
	if serverID == "" {
		serverID = evt.ServerID
	}
	ctx, cancel := context.WithTimeout(d.ctx, storeTimeout)
	defer cancel()
	hooks, err := d.store.listMatching(ctx, serverID, entry.Action)
	if err != nil {
		d.logger.Warn("webhooks: find matching webhooks", "action", entry.Action, "error", err)
		return
	}
	if len(hooks) == 0 {
		return
	}
	payload := Payload{
		Event:      entry.Action,
		ServerID:   serverID,
		ServerName: d.nameOf(serverID),
		Actor:      entry.Actor,
		Summary:    entry.Summary,
		Timestamp:  entry.CreatedAt,
	}
	if payload.Timestamp.IsZero() {
		payload.Timestamp = evt.Timestamp
	}
	for _, hook := range hooks {
		select {
		case d.queue <- delivery{hook: hook, payload: payload}:
		default:
			d.logger.Warn("webhooks: delivery dropped: queue full", "webhookId", hook.ID, "action", entry.Action)
		}
	}
}

func (d *Dispatcher) nameOf(serverID string) string {
	if serverID == "" || d.serverName == nil {
		return ""
	}
	return d.serverName(serverID)
}

func (d *Dispatcher) work() {
	for job := range d.queue {
		if d.ctx.Err() != nil {
			continue // out of time: discard the rest of the queue
		}
		result := d.send(d.ctx, job.hook, job.payload)
		if !result.OK {
			d.logger.Warn("webhooks: delivery failed", "webhookId", job.hook.ID,
				"action", job.payload.Event, "status", result.StatusCode, "error", result.Error)
		}
		// A webhook deleted in the meantime has nothing left to record.
		if err := d.record(d.ctx, job.hook.ID, result); err != nil && !errors.Is(err, ErrNotFound) {
			d.logger.Warn("webhooks: record delivery", "webhookId", job.hook.ID, "error", err)
		}
	}
}

// SendTest synchronously delivers a "webhook.test" payload to a webhook, even a
// disabled one, and records the outcome. A failed delivery is reported in the
// result; the error is only set if the webhook cannot be read or updated.
func (d *Dispatcher) SendTest(ctx context.Context, id string) (TestResult, error) {
	hook, err := d.store.getRecord(ctx, id)
	if err != nil {
		return TestResult{}, err
	}
	result := d.send(ctx, hook, Payload{
		Event:      eventTest,
		ServerID:   hook.ServerID,
		ServerName: d.nameOf(hook.ServerID),
		Actor:      activity.ActorSystem,
		Summary:    "Test delivery from OpenTTD Server Manager",
		Timestamp:  time.Now().UTC(),
	})
	if err := d.record(ctx, id, result); err != nil {
		return result, fmt.Errorf("send test: %w", err)
	}
	return result, nil
}

// record stores the outcome of a delivery, which has happened even if ctx is
// canceled by now, and announces the change.
func (d *Dispatcher) record(ctx context.Context, id string, result TestResult) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if err := d.store.RecordDelivery(ctx, id, result.StatusCode, result.Error, time.Now()); err != nil {
		return err
	}
	d.bus.Publish(events.Event{Type: events.TypeWebhooksChanged, Data: map[string]string{"id": id}})
	return nil
}

// send performs one delivery. Any 2xx response is a success.
func (d *Dispatcher) send(ctx context.Context, hook record, p Payload) (result TestResult) {
	start := time.Now()
	defer func() { result.DurationMs = time.Since(start).Milliseconds() }()

	body, header, err := encode(hook, p)
	if err != nil {
		return TestResult{Error: err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.URL, bytes.NewReader(body))
	if err != nil {
		return TestResult{Error: truncate("invalid request: "+withoutURL(err), maxErrorBytes)}
	}
	req.Header = header
	resp, err := d.client.Do(req)
	if err != nil {
		return TestResult{Error: truncate("request failed: "+withoutURL(err), maxErrorBytes)}
	}
	// The status is all that matters; failing to drain or close the body only
	// costs the reuse of the connection.
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrainBytes))
		_ = resp.Body.Close()
	}()
	result.StatusCode = resp.StatusCode
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		result.Error = fmt.Sprintf("unexpected status %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
		return result
	}
	result.OK = true
	return result
}

// withoutURL describes err without the request URL, which for Discord and Slack
// contains the access token and must not reach the logs.
func withoutURL(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err.Error()
	}
	return err.Error()
}

// checkRedirect follows only http and https redirects that keep the method, as
// a POST turned into a GET would silently lose the payload.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return errors.New("refusing redirect to a non-http scheme")
	}
	if req.Method != via[0].Method {
		return errors.New("refusing redirect that would drop the payload")
	}
	return nil
}

// Shutdown unsubscribes from the bus and waits for the pending deliveries. If
// ctx ends first, they are aborted and its error is returned. In both cases all
// goroutines have returned afterwards. It may be called repeatedly.
func (d *Dispatcher) Shutdown(ctx context.Context) error {
	d.unsubscribe()
	select {
	case <-d.done:
		return nil
	case <-ctx.Done():
		d.cancel()
		<-d.done
		return fmt.Errorf("shut down webhook dispatcher: %w", ctx.Err())
	}
}
