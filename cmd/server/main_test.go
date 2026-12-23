package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"openttd-server-manager/internal/api"
	"openttd-server-manager/internal/auth"
	"openttd-server-manager/internal/db"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/server"
	"openttd-server-manager/internal/ws"
)

// stubService fails or records the two operations of WebSocket clients.
type stubService struct {
	api.ServerService // nil: nothing else is called
	err               error
	chats             chan sentChat
}

type sentChat struct {
	serverID, actor string
	req             server.SendChatRequest
}

func (s *stubService) SendChat(ctx context.Context, id string, req server.SendChatRequest) (server.ChatMessage, error) {
	if s.chats != nil {
		s.chats <- sentChat{id, server.ActorFromContext(ctx), req}
	}
	return server.ChatMessage{}, s.err
}

func (s *stubService) RunCommand(context.Context, string, string) ([]admin.RconLine, error) {
	return nil, s.err
}

func TestChatAdapter(t *testing.T) {
	service := &stubService{chats: make(chan sentChat, 1)}
	adapter := &chatAdapter{manager: service, logger: slog.New(slog.DiscardHandler)}
	req := ws.ChatRequest{Scope: "client", TargetID: 7, Message: "hi"}
	for actor, want := range map[string]string{"alice": "alice", "": "system"} {
		if err := adapter.SendChat(t.Context(), "a", actor, req); err != nil {
			t.Fatalf("SendChat: %v", err)
		}
		expected := sentChat{"a", want, server.SendChatRequest{Scope: "client", TargetID: 7, Message: "hi"}}
		if got := <-service.chats; got != expected {
			t.Errorf("sent %+v, want %+v", got, expected)
		}
	}
}

func TestPublicErrors(t *testing.T) {
	var logs strings.Builder
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	service := &stubService{}
	chat := &chatAdapter{manager: service, logger: logger}
	console := &commandAdapter{runner: service, logger: logger}
	internal := errors.New("open /data/secret")
	for _, tc := range []struct {
		err           error
		chat, command string
		logged        bool
	}{
		{fmt.Errorf("%w: message is empty", server.ErrInvalidInput), "invalid input: message is empty", "invalid input: message is empty", false},
		{fmt.Errorf("%w: server a is stopped", server.ErrNotRunning), "server is not running", "server is not running", false},
		{fmt.Errorf("%w: %q", server.ErrNotFound, "a"), "server not found", "server not found", false},
		{fmt.Errorf("send: %w", context.DeadlineExceeded), "chat message timed out; it may still be delivered", "command timed out; it may still be executed", false},
		{fmt.Errorf("send: %w", context.Canceled), "chat message cancelled", "command cancelled", false},
		{internal, "chat message failed", "command failed", true},
	} {
		service.err = tc.err
		logs.Reset()
		if err := chat.SendChat(t.Context(), "a", "alice", ws.ChatRequest{}); err == nil || err.Error() != tc.chat {
			t.Errorf("chat %v: error = %v, want %q", tc.err, err, tc.chat)
		}
		if _, err := console.ExecuteConsoleCommand(t.Context(), "a", "status"); err == nil || err.Error() != tc.command {
			t.Errorf("command %v: error = %v, want %q", tc.err, err, tc.command)
		}
		if got := strings.Contains(logs.String(), "/data/secret"); got != tc.logged {
			t.Errorf("%v: logs = %q", tc.err, logs.String())
		}
	}
}

// request sends a request that must be answered with the given status.
func request(t *testing.T, client *http.Client, method, url, payload string, status int) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != status {
		t.Fatalf("%s %s: status %d, want %d, body %s", method, url, resp.StatusCode, status, body)
	}
	return string(body)
}

func newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar}
}

func readMessage(ctx context.Context, t *testing.T, conn *websocket.Conn, want string) map[string]any {
	t.Helper()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("waiting for %s: %v", want, err)
		}
		var msg struct {
			Type string         `json:"type"`
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(data, &msg); err != nil {
			t.Fatalf("decode %s: %v", data, err)
		}
		if msg.Type == want {
			return msg.Data
		}
	}
}

func dial(ctx context.Context, t *testing.T, client *http.Client, url string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	readMessage(ctx, t, conn, "snapshot")
	return conn
}

// The user who logged in is the actor of the chat messages of their WebSocket.
func TestWebSocketChatActor(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	logger := slog.New(slog.DiscardHandler)
	conn, err := db.Open(ctx, t.TempDir()+"/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	authSvc, err := auth.NewService(conn, auth.Options{Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	if err := authSvc.Bootstrap(ctx, "alice", "correct-horse-battery"); err != nil {
		t.Fatal(err)
	}
	session, err := authSvc.Login(ctx, "alice", "correct-horse-battery", "")
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus(logger)
	t.Cleanup(bus.Close)
	service := &stubService{chats: make(chan sentChat, 1)}
	hub, err := ws.NewHub(ws.Options{Bus: bus, Logger: logger,
		Chat: &chatAdapter{manager: service, logger: logger}, ActorExtractor: webSocketActor})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(authSvc.RequireAuth(nil)(hub))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := hub.Shutdown(shutdownCtx); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		srv.Close()
	})

	socket, _, err := websocket.Dial(ctx, srv.URL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {auth.CookieName + "=" + session.Token}},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = socket.CloseNow() })
	if err := socket.Write(ctx, websocket.MessageText, []byte(`{"type":"chat.send","serverId":"a","data":{"message":"hi"}}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-service.chats:
		if got.actor != "alice" {
			t.Errorf("actor = %q", got.actor)
		}
	case <-ctx.Done():
		t.Fatal("chat message was not sent")
	}
	if actor := webSocketActor(httptest.NewRequest(http.MethodGet, "/", nil)); actor != "" {
		t.Errorf("actor without a user = %q", actor)
	}
}

// TestRun drives the manager as wired up by run: the activity log is recorded
// and served, and WebSocket chat reaches the server manager.
func TestRun(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr().String()
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"LISTEN_ADDR": addr, "DATA_DIR": t.TempDir(), "OPENTTD_BIN": "definitely-not-an-openttd-binary",
		"ADMIN_USER": "alice", "ADMIN_PASSWORD": "correct-horse-battery", "LOG_LEVEL": "error",
		"PORT_RANGE_START": "", "PORT_RANGE_END": "", "TRUSTED_PROXIES": "",
	} {
		t.Setenv(key, value)
	}
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- run(runCtx) }()
	defer func() {
		stop()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("run: %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("run did not return")
		}
	}()

	base := "http://" + addr
	for {
		resp, err := http.Get(base + "/api/health")
		if err == nil {
			_ = resp.Body.Close()
			break
		}
		select {
		case err := <-done:
			done <- err
			t.Fatalf("run ended early: %v", err)
		case <-ctx.Done():
			t.Fatal("manager did not come up")
		case <-time.After(20 * time.Millisecond):
		}
	}

	client := newClient(t)
	request(t, client, http.MethodPost, base+"/api/v1/auth/login", `{"username":"alice","password":"correct-horse-battery"}`, 200)
	socket := dial(ctx, t, client, "ws://"+addr+"/api/ws")
	// Close the client socket before the deferred stop() runs, so hub.Shutdown
	// does not wait for its 5s unresponsive-client timeout.
	defer func() { _ = socket.CloseNow() }()

	var view server.ServerView
	body := request(t, client, http.MethodPost, base+"/api/v1/servers", `{"name":"One"}`, 201)
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatal(err)
	}
	if entry := readMessage(ctx, t, socket, "server.activity"); entry["actor"] != "alice" || entry["action"] != "server.created" {
		t.Errorf("activity event = %v", entry)
	}
	body = request(t, client, http.MethodGet, base+"/api/v1/activity", "", 200)
	if !strings.Contains(body, `"actor":"alice"`) || !strings.Contains(body, `"action":"server.created"`) {
		t.Errorf("activity = %s", body)
	}

	chat := fmt.Sprintf(`{"type":"chat.send","serverId":%q,"data":{"message":"hi"}}`, view.ID)
	if err := socket.Write(ctx, websocket.MessageText, []byte(chat)); err != nil {
		t.Fatal(err)
	}
	if got := readMessage(ctx, t, socket, "error"); got["code"] != ws.CodeChatFailed || got["message"] != "server is not running" {
		t.Errorf("chat error = %v", got)
	}
}
