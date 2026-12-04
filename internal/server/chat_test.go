package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
)

func (h *harness) chat(t *testing.T, id string) []ChatMessage {
	t.Helper()
	history, err := h.m.ChatHistory(id)
	if err != nil || history == nil {
		t.Fatalf("history = %#v, %v", history, err)
	}
	return history
}

// describe renders everything but the ID and time of a message.
func describe(m ChatMessage) string {
	company, target := "-", "-"
	if m.CompanyID != nil {
		company = fmt.Sprint(*m.CompanyID)
	}
	if m.TargetID != nil {
		target = fmt.Sprint(*m.TargetID)
	}
	return fmt.Sprintf("%s %s #%d %q company=%s target=%s %q: %s",
		m.Scope, m.SenderType, m.ClientID, m.SenderName, company, target, m.TargetName, m.Message)
}

func TestSendChat(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	stopped := h.create(t, CreateRequest{}, "")
	if _, err := h.m.SendChat(ctx, stopped.ID, SendChatRequest{Message: "x"}); !errors.Is(err, ErrNotRunning) {
		t.Errorf("stopped = %v", err)
	}
	for _, err := range []error{
		errOf(h.m.SendChat(ctx, "srv_000000000000", SendChatRequest{Message: "x"})),
		errOf(h.m.ChatHistory("srv_000000000000")),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("unknown server = %v", err)
		}
	}
	if history := h.chat(t, stopped.ID); len(history) != 0 {
		t.Errorf("history = %v", history)
	}

	h.start(t, stopped.ID)
	id := stopped.ID
	session := h.net.session(t, 1)
	h.awaitState(t, id, StateRunning)
	session.send(
		admin.CompanyInfoEvent{CompanyID: 0, Name: "Acme"},
		admin.ClientInfoEvent{ClientID: 5, Name: "amy", CompanyID: 0},
	)
	h.await(t, id, "player", func(r RuntimeState) bool { return r.PlayerCount == 1 && len(r.Companies) == 1 })

	for name, req := range map[string]SendChatRequest{
		"empty":          {Message: "  "},
		"newline":        {Message: "a\nb"},
		"control":        {Message: "a\x00b"},
		"utf-8":          {Message: "a\xff"},
		"long":           {Message: strings.Repeat("x", admin.MaxChatLength+1)},
		"scope":          {Scope: "server", Message: "x"},
		"company":        {Scope: ChatScopeCompany, TargetID: 15, Message: "x"},
		"spectators":     {Scope: ChatScopeCompany, TargetID: 255, Message: "x"},
		"no client":      {Scope: ChatScopeClient, Message: "x"},
		"server client":  {Scope: ChatScopeClient, TargetID: admin.ServerClientID, Message: "x"},
		"unknown scope.": {Scope: "Broadcast", Message: "x"},
	} {
		if _, err := h.m.SendChat(ctx, id, req); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(session.sentChats()) != 0 {
		t.Fatalf("invalid messages were sent: %v", session.sentChats())
	}

	long := strings.Repeat("x", admin.MaxChatLength)
	var sent []ChatMessage
	for _, req := range []SendChatRequest{
		{Message: "  hello all "},
		{Scope: ChatScopeBroadcast, TargetID: 9, Message: long},
		{Scope: ChatScopeCompany, TargetID: 0, Message: "team"},
		{Scope: ChatScopeClient, TargetID: 5, Message: "psst"},
	} {
		msg, err := h.m.SendChat(WithActor(ctx, "root"), id, req)
		if err != nil {
			t.Fatal(err)
		}
		sent = append(sent, msg)
	}
	anonymous, err := h.m.SendChat(ctx, id, SendChatRequest{Message: "anonymous"})
	if err != nil {
		t.Fatal(err)
	}
	sent = append(sent, anonymous)
	wantWire := []fakeChat{
		{admin.ActionChat, admin.DestBroadcast, 0, "hello all"},
		{admin.ActionChat, admin.DestBroadcast, 0, long},
		{admin.ActionChatCompany, admin.DestTeam, 0, "team"},
		{admin.ActionChatClient, admin.DestClient, 5, "psst"},
		{admin.ActionChat, admin.DestBroadcast, 0, "anonymous"},
	}
	if got := session.sentChats(); !slices.Equal(got, wantWire) {
		t.Errorf("sent = %+v", got)
	}
	for n, want := range map[int]string{
		0: `broadcast admin #1 "root" company=- target=- "": hello all`,
		2: `company admin #1 "root" company=- target=0 "Acme": team`,
		3: `client admin #1 "root" company=- target=5 "amy": psst`,
		4: `broadcast admin #1 "Server" company=- target=- "": anonymous`,
	} {
		if got := describe(sent[n]); got != want {
			t.Errorf("message %d = %s, want %s", n, got, want)
		}
	}
	history := h.chat(t, id)
	for n, msg := range history {
		if msg.ID != uint64(n+1) || msg.Timestamp.IsZero() || describe(msg) != describe(sent[n]) {
			t.Errorf("history %d = %+v", n, msg)
		}
	}
	eventually(t, "chat events", func() bool { return len(h.rec.of(events.TypeServerChat, id)) == len(sent) })
	if data := h.rec.of(events.TypeServerChat, id)[0].Data.(ChatMessage); data.ID != 1 || data.Message != "hello all" {
		t.Errorf("event = %+v", data)
	}

	for from, want := range map[error]error{admin.ErrClosed: ErrAdminUnavailable, admin.ErrInvalidArgument: ErrInvalidInput} {
		session.mu.Lock()
		session.chatErr = from
		session.mu.Unlock()
		if _, err := h.m.SendChat(ctx, id, SendChatRequest{Message: "lost"}); !errors.Is(err, want) {
			t.Errorf("%v: %v", from, err)
		}
	}
	if n := len(h.chat(t, id)); n != len(sent) {
		t.Errorf("a message that was not sent is in the history: %d", n)
	}
}

func TestIncomingChatAndCapacity(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	id, session := h.startConnected(t)
	session.send(
		admin.CompanyInfoEvent{CompanyID: 2, Name: "Acme"},
		admin.ClientInfoEvent{ClientID: 5, Name: "amy", CompanyID: 2},
		admin.ClientInfoEvent{ClientID: 6, Name: "bob", CompanyID: admin.CompanySpectator},
		admin.ChatEvent{Action: admin.ActionChat, ClientID: 5, Message: "‎hi‏"},
		admin.ChatEvent{Action: admin.ActionChatCompany, DestType: admin.DestTeam, ClientID: 6, Message: "watching"},
		admin.ChatEvent{Action: admin.ActionChatCompany, DestType: admin.DestTeam, ClientID: 5, Message: "ours"},
		admin.ChatEvent{Action: admin.ActionChatClient, DestType: admin.DestClient, ClientID: 5, Message: "to the server"},
		admin.ChatEvent{Action: admin.ActionServerMessage, ClientID: admin.ServerClientID, Message: "maintenance"},
		admin.ChatEvent{Action: admin.ActionExternalChat, ClientID: 0, Message: "from outside"},
		admin.ChatEvent{Action: admin.ActionChat, ClientID: admin.ServerClientID, Message: "console say", Data: 1},
		admin.ChatEvent{Action: admin.ActionChat, ClientID: 40, Message: "who"},
		admin.ChatEvent{Action: admin.ActionJoin, ClientID: 5},
		admin.ChatEvent{Action: admin.ActionCompanyJoin, ClientID: 5, Message: "Acme"},
		admin.ChatEvent{Action: admin.ActionGiveMoney, ClientID: 5, Data: 10},
		admin.ChatEvent{Action: admin.ActionChat, ClientID: 5, Message: "‎"},
	)
	h.sync(t, id, session, 730000)
	var got []string
	for _, m := range h.chat(t, id) {
		got = append(got, describe(m))
	}
	want := []string{
		describe(ChatMessage{Scope: "broadcast", SenderType: "player", ClientID: 5, SenderName: "amy", CompanyID: ptr[uint8](2), Message: "hi"}),
		describe(ChatMessage{Scope: "company", SenderType: "player", ClientID: 6, SenderName: "bob", CompanyID: ptr[uint8](255), TargetID: ptr[uint32](255), TargetName: "Spectators", Message: "watching"}),
		describe(ChatMessage{Scope: "company", SenderType: "player", ClientID: 5, SenderName: "amy", CompanyID: ptr[uint8](2), TargetID: ptr[uint32](2), TargetName: "Acme", Message: "ours"}),
		describe(ChatMessage{Scope: "client", SenderType: "player", ClientID: 5, SenderName: "amy", CompanyID: ptr[uint8](2), TargetID: ptr[uint32](1), TargetName: "Server", Message: "to the server"}),
		describe(ChatMessage{Scope: "server", SenderType: "system", ClientID: 1, SenderName: "Server", Message: "maintenance"}),
		describe(ChatMessage{Scope: "broadcast", SenderType: "system", SenderName: "Server", Message: "from outside"}),
		describe(ChatMessage{Scope: "broadcast", SenderType: "admin", ClientID: 1, SenderName: "Server", Message: "console say"}),
		describe(ChatMessage{Scope: "broadcast", SenderType: "player", ClientID: 40, SenderName: "Client #40", Message: "who"}),
	}
	if !slices.Equal(got, want) {
		t.Errorf("chat =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	eventually(t, "chat events", func() bool { return len(h.rec.of(events.TypeServerChat, id)) == len(want) })

	for n := range chatCapacity {
		if _, err := h.m.SendChat(context.Background(), id, SendChatRequest{Message: fmt.Sprint(n)}); err != nil {
			t.Fatal(err)
		}
	}
	history := h.chat(t, id)
	last := uint64(len(want) + chatCapacity)
	if len(history) != chatCapacity || history[0].Message != "0" || history[chatCapacity-1].ID != last ||
		history[0].ID != last-chatCapacity+1 {
		t.Errorf("%d messages, %+v .. %+v", len(history), history[0], history[len(history)-1])
	}

	// The history outlives the process, and the IDs go on.
	h.stop(t, id)
	h.start(t, id)
	h.net.session(t, 2)
	h.awaitState(t, id, StateRunning)
	msg, err := h.m.SendChat(context.Background(), id, SendChatRequest{Message: "again"})
	if err != nil || msg.ID != last+1 {
		t.Errorf("message = %+v, %v", msg, err)
	}
}
