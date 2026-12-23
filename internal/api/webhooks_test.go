package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"openttd-server-manager/internal/webhooks"
)

// fakeWebhooks is a WebhookService that records its calls in order.
type fakeWebhooks struct {
	fakeServers // only for record, recorded and reset
}

func (f *fakeWebhooks) List(context.Context) ([]webhooks.Webhook, error) {
	return nil, f.record("list")
}

func (f *fakeWebhooks) Create(_ context.Context, req webhooks.CreateRequest) (webhooks.Webhook, error) {
	return webhooks.Webhook{ID: "wh_1", Name: req.Name}, f.record("create %s", req.Name)
}

func (f *fakeWebhooks) Update(_ context.Context, id string, _ webhooks.UpdateRequest) (webhooks.Webhook, error) {
	return webhooks.Webhook{ID: id}, f.record("update %s", id)
}

// Delete shadows the method of fakeServers.
func (f *fakeWebhooks) Delete(_ context.Context, id string) error {
	return f.record("delete %s", id)
}

func (f *fakeWebhooks) SendTest(_ context.Context, id string) (webhooks.TestResult, error) {
	return webhooks.TestResult{OK: true, StatusCode: 204}, f.record("test %s", id)
}

func TestWebhookRoutesRequireAuthAndMethods(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	expectRoutesRequireAuth(t, env, client, []route{
		{http.MethodGet, "/api/v1/webhooks"},
		{http.MethodPost, "/api/v1/webhooks"},
		{http.MethodPatch, "/api/v1/webhooks/w"},
		{http.MethodDelete, "/api/v1/webhooks/w"},
		{http.MethodPost, "/api/v1/webhooks/w/test"},
	})
}

func TestWebhookRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	check := func(method, path, payload string, status int, calls ...string) string {
		t.Helper()
		env.webhooks.reset(nil)
		resp, body := send(t, client, method, env.url+path, payload)
		if got := env.webhooks.recorded(); resp.StatusCode != status || !slices.Equal(got, calls) {
			t.Errorf("%s %s: %d %q %s", method, path, resp.StatusCode, got, body)
		}
		return body
	}
	body := check(http.MethodGet, "/api/v1/webhooks", "", 200, "list")
	if !strings.Contains(body, `"webhooks":[]`) || !strings.Contains(body, `"supportedEvents":["*"`) {
		t.Errorf("list = %s", body)
	}
	check(http.MethodPost, "/api/v1/webhooks", `{"name":"n"}`, 201, "create n")
	check(http.MethodPost, "/api/v1/webhooks", `{"events":"x"}`, 400)
	check(http.MethodPatch, "/api/v1/webhooks/w", `{"enabled":false}`, 200, "update w")
	check(http.MethodPatch, "/api/v1/webhooks/w", "", 400)
	check(http.MethodDelete, "/api/v1/webhooks/w", "", 204, "delete w")
	check(http.MethodPost, "/api/v1/webhooks/w/test", "", 200, "test w")
}

func TestWebhooksWithRealServices(t *testing.T) {
	t.Parallel()
	env := newRealEnv(t, nil)
	client := env.login(t)
	call := caller(t, client, env.url)

	received := make(chan string, 8)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		select {
		case received <- string(data):
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(target.Close)
	call(http.MethodPost, "/api/v1/webhooks", `{"name":"x","url":"ftp://x","events":["*"]}`, 400)
	body := call(http.MethodPost, "/api/v1/webhooks",
		fmt.Sprintf(`{"name":"x","url":%q,"secret":"s3cret-hook","events":["*"]}`, target.URL), 201)
	hook := decode[webhooks.Webhook](t, body)
	if !hook.HasSecret || strings.Contains(body, "s3cret") {
		t.Errorf("create = %s", body)
	}
	path := "/api/v1/webhooks/" + hook.ID
	if body = call(http.MethodPatch, path, `{"name":"renamed"}`, 200); !strings.Contains(body, `"name":"renamed"`) {
		t.Errorf("update = %s", body)
	}
	if result := decode[webhooks.TestResult](t, call(http.MethodPost, path+"/test", "", 200)); !result.OK || result.StatusCode != 204 {
		t.Errorf("test = %+v", result)
	}
	if got := <-received; !strings.Contains(got, "webhook.test") {
		t.Errorf("delivery = %s", got)
	}
	if body = call(http.MethodGet, "/api/v1/webhooks", "", 200); !strings.Contains(body, `"lastStatus":204`) || strings.Contains(body, "s3cret") {
		t.Errorf("list = %s", body)
	}
	call(http.MethodDelete, path, "", 204)
	call(http.MethodDelete, path, "", 404)
	call(http.MethodPost, path+"/test", "", 404)
	call(http.MethodPatch, path, `{}`, 404)
}
