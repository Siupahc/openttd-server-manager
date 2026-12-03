package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
)

// chatCapacity is the number of chat messages kept per server.
const chatCapacity = 200

// Values of ChatMessage.Scope and ChatMessage.SenderType.
const (
	ChatScopeBroadcast = "broadcast"
	ChatScopeCompany   = "company"
	ChatScopeClient    = "client"
	ChatScopeServer    = "server"

	ChatSenderPlayer = "player"
	ChatSenderAdmin  = "admin"
	ChatSenderSystem = "system"
)

// serverChatName is the name the dedicated server chats under.
const serverChatName = "Server"

// ChatMessage is one message of the in-game chat; it is the payload of
// "server.chat".
type ChatMessage struct {
	ID         uint64    `json:"id"` // increases per server
	Timestamp  time.Time `json:"timestamp"`
	Scope      string    `json:"scope"`
	SenderType string    `json:"senderType"`
	ClientID   uint32    `json:"clientId,omitempty"` // of the sender
	SenderName string    `json:"senderName"`
	CompanyID  *uint8    `json:"companyId,omitempty"` // of the sender
	// TargetID is the zero based company ID or the client ID the message is
	// addressed to, depending on Scope.
	TargetID   *uint32 `json:"targetId,omitempty"`
	TargetName string  `json:"targetName,omitempty"`
	Message    string  `json:"message"`
}

// SendChatRequest is a chat message of the server.
type SendChatRequest struct {
	Scope    string `json:"scope"`              // "broadcast" (or ""), "company", "client"
	TargetID uint32 `json:"targetId,omitempty"` // zero based company ID or client ID
	Message  string `json:"message"`
}

// appendChat adds a message to the history of a server, gives it its ID and
// publishes it.
func (m *Manager) appendChat(i *instance, msg ChatMessage) ChatMessage {
	i.chatMu.Lock()
	defer i.chatMu.Unlock()
	i.chatSeq++
	msg.ID = i.chatSeq
	msg.Timestamp = time.Now().UTC()
	i.chat = append(i.chat, msg)
	if excess := len(i.chat) - chatCapacity; excess > 0 {
		i.chat = slices.Delete(i.chat, 0, excess)
	}
	m.publish(i, events.TypeServerChat, msg)
	return msg
}

// ChatHistory returns the buffered chat of a server, oldest first. It is never
// nil.
func (m *Manager) ChatHistory(id string) ([]ChatMessage, error) {
	i, err := m.lookup(id)
	if err != nil {
		return nil, err
	}
	i.chatMu.Lock()
	defer i.chatMu.Unlock()
	return append(make([]ChatMessage, 0, len(i.chat)), i.chat...), nil
}

// companyNameLocked names a company ID as used by players, spectators included.
func (i *instance) companyNameLocked(id uint8) string {
	if id == admin.CompanySpectator {
		return "Spectators"
	}
	return i.live.companies[id].Name
}

// chatRoute is how a SendChatRequest travels over the admin port.
type chatRoute struct {
	scope    string
	action   admin.NetworkAction
	destType admin.DestType
	dest     uint32
}

func routeChat(req SendChatRequest) (chatRoute, error) {
	switch req.Scope {
	case "", ChatScopeBroadcast:
		return chatRoute{ChatScopeBroadcast, admin.ActionChat, admin.DestBroadcast, 0}, nil
	case ChatScopeCompany:
		if req.TargetID >= maxCompanies {
			return chatRoute{}, fmt.Errorf("%w: company id must be below %d", ErrInvalidInput, maxCompanies)
		}
		return chatRoute{ChatScopeCompany, admin.ActionChatCompany, admin.DestTeam, req.TargetID}, nil
	case ChatScopeClient:
		if req.TargetID == 0 || req.TargetID == admin.ServerClientID {
			return chatRoute{}, fmt.Errorf("%w: client id %d cannot be sent messages", ErrInvalidInput, req.TargetID)
		}
		return chatRoute{ChatScopeClient, admin.ActionChatClient, admin.DestClient, req.TargetID}, nil
	}
	return chatRoute{}, fmt.Errorf("%w: unknown chat scope %q", ErrInvalidInput, req.Scope)
}

func validateChatMessage(message string) (string, error) {
	message = strings.TrimSpace(message)
	switch {
	case message == "":
		return "", fmt.Errorf("%w: message is empty", ErrInvalidInput)
	case len(message) > admin.MaxChatLength:
		return "", fmt.Errorf("%w: message exceeds %d bytes", ErrInvalidInput, admin.MaxChatLength)
	case !utf8.ValidString(message) || strings.ContainsFunc(message, unicode.IsControl):
		return "", fmt.Errorf("%w: message contains control characters or invalid UTF-8", ErrInvalidInput)
	}
	return message, nil
}

// SendChat says something in the game of a running server. Its sender is the
// actor of ctx, which players see as "Server". A company without players and an
// unknown client are not reported by OpenTTD: nobody receives such a message.
func (m *Manager) SendChat(ctx context.Context, id string, req SendChatRequest) (ChatMessage, error) {
	i, err := m.lookup(id)
	if err != nil {
		return ChatMessage{}, err
	}
	message, err := validateChatMessage(req.Message)
	if err != nil {
		return ChatMessage{}, err
	}
	route, err := routeChat(req)
	if err != nil {
		return ChatMessage{}, err
	}
	client, _, err := i.adminSession()
	if err != nil {
		return ChatMessage{}, err
	}

	msg := ChatMessage{
		Scope:      route.scope,
		SenderType: ChatSenderAdmin,
		ClientID:   admin.ServerClientID,
		SenderName: serverChatName,
		Message:    message,
	}
	if actor := ActorFromContext(ctx); actor != activity.ActorSystem {
		msg.SenderName = actor
	}
	// The target is named as it is now; it may be gone once the message is sent.
	if route.scope != ChatScopeBroadcast {
		target := route.dest
		msg.TargetID = &target
		i.mu.Lock()
		if route.scope == ChatScopeCompany {
			msg.TargetName = i.companyNameLocked(uint8(target))
		} else {
			msg.TargetName = i.live.players[target].Name
		}
		i.mu.Unlock()
	}

	ctx, cancel := context.WithTimeout(ctx, m.timing.CommandTimeout)
	defer cancel()
	if err := client.SendChat(ctx, route.action, route.destType, route.dest, message); err != nil {
		switch {
		case errors.Is(err, admin.ErrInvalidArgument):
			return ChatMessage{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
		case errors.Is(err, admin.ErrClosed):
			return ChatMessage{}, fmt.Errorf("%w: %w", ErrAdminUnavailable, err)
		}
		return ChatMessage{}, fmt.Errorf("send chat to server %s: %w", id, err)
	}
	// OpenTTD does not echo what an admin says.
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.deleted {
		return ChatMessage{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	return m.appendChat(i, msg), nil
}

// onChatLocked records a chat message the server told us about. OpenTTD only
// passes on what it can read itself: everything said to all, messages to the
// server and the team chat of spectators, but not that of companies.
func (m *Manager) onChatLocked(i *instance, e admin.ChatEvent) {
	var scope string
	switch e.Action {
	case admin.ActionChat, admin.ActionExternalChat:
		scope = ChatScopeBroadcast
	case admin.ActionChatCompany:
		scope = ChatScopeCompany
	case admin.ActionChatClient:
		scope = ChatScopeClient
	case admin.ActionServerMessage:
		scope = ChatScopeServer
	default:
		return // joins, leaves and the like are not chat
	}
	message := strings.TrimSpace(strings.Trim(e.Message, directionMarks))
	if message == "" {
		return
	}
	msg := ChatMessage{Scope: scope, ClientID: e.ClientID, Message: message}
	player, known := i.live.players[e.ClientID]
	switch {
	case e.ClientID == admin.ServerClientID:
		msg.SenderType, msg.SenderName = ChatSenderAdmin, serverChatName
	case e.ClientID == 0:
		msg.SenderType, msg.SenderName = ChatSenderSystem, serverChatName
	case known:
		msg.SenderType, msg.SenderName = ChatSenderPlayer, player.Name
		company := player.CompanyID
		msg.CompanyID = &company
	default:
		msg.SenderType, msg.SenderName = ChatSenderPlayer, fmt.Sprintf("Client #%d", e.ClientID)
	}
	if e.Action == admin.ActionServerMessage {
		msg.SenderType = ChatSenderSystem
	}
	// The event does not say whom it addresses, but it follows from the above.
	switch {
	case scope == ChatScopeCompany && known:
		target := uint32(player.CompanyID)
		msg.TargetID, msg.TargetName = &target, i.companyNameLocked(player.CompanyID)
	case scope == ChatScopeClient && e.ClientID != admin.ServerClientID:
		target := admin.ServerClientID
		msg.TargetID, msg.TargetName = &target, serverChatName
	}
	m.appendChat(i, msg)
}
