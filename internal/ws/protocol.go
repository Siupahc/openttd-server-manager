package ws

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/coder/websocket"

	"openttd-server-manager/internal/events"
)

// ServerMessage is a message sent from the server to a client.
type ServerMessage struct {
	Type      string    `json:"type"`
	ServerID  string    `json:"serverId"`
	Timestamp time.Time `json:"timestamp"`
	Data      any       `json:"data"`
}

// ClientMessage is a message sent from a client to the server.
type ClientMessage struct {
	Type     string          `json:"type"`
	ServerID string          `json:"serverId"`
	Topics   []string        `json:"topics"`
	Data     json.RawMessage `json:"data"`
}

// Client message types.
const (
	ClientSubscribe      = "subscribe"
	ClientUnsubscribe    = "unsubscribe"
	ClientPing           = "ping"
	ClientConsoleCommand = "console.command"
	ClientChatSend       = "chat.send"
)

// Subscription topics for high-volume, server-scoped events.
const (
	TopicLogs    = "logs"
	TopicConsole = "console"
	TopicMetrics = "metrics"
)

// Wildcard matches any server ID or any topic in a subscription.
const Wildcard = "*"

// Error codes carried by "error" messages.
const (
	CodeInvalidMessage = "INVALID_MESSAGE"
	CodeUnsupported    = "UNSUPPORTED"
	CodeUnknownTopic   = "UNKNOWN_TOPIC"
	CodeLimitExceeded  = "LIMIT_EXCEEDED"
	CodeSnapshotFailed = "SNAPSHOT_FAILED"
	CodeChatFailed     = "CHAT_FAILED"
)

// StatusSessionEnded is the close code of connections whose session was revoked
// or has expired. It lies in the range reserved for applications and mirrors
// HTTP 401.
const StatusSessionEnded websocket.StatusCode = 4401

// CommandData is the payload of a "console.command" client message.
type CommandData struct {
	Command string `json:"command"`
	// RequestID is optional and echoed in the result, so that the client can
	// match it with its request.
	RequestID string `json:"requestId,omitempty"`
}

// RconLine is one line of console command output.
type RconLine struct {
	Colour uint16 `json:"colour"` // OpenTTD TextColour
	Output string `json:"output"`
}

// RconResultData is the payload of "server.rcon_result". It answers a
// "console.command" and is only sent to the client that issued it.
type RconResultData struct {
	RequestID string     `json:"requestId,omitempty"`
	Command   string     `json:"command"`
	Lines     []RconLine `json:"lines"` // never null
	Error     string     `json:"error,omitempty"`
}

// HelloData is the payload of "system.hello".
type HelloData struct {
	Version    string `json:"version"`
	ServerTime string `json:"serverTime"`
}

// PongData is the payload of "pong".
type PongData struct {
	Timestamp string `json:"timestamp"`
}

// ErrorData is the payload of "error".
type ErrorData struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// topicFor returns the topic a client must subscribe to in order to receive
// events of type t. Events without a topic, such as "server.created",
// "server.deleted", "server.state_changed", "server.chat",
// "server.companies_updated", "server.bans_changed" and "server.activity", are
// delivered to every client.
func topicFor(t events.EventType) (string, bool) {
	switch t {
	case events.TypeServerLog:
		return TopicLogs, true
	case events.TypeServerConsole:
		return TopicConsole, true
	case events.TypeServerMetrics:
		return TopicMetrics, true
	default:
		return "", false
	}
}

func validTopic(topic string) bool {
	switch topic {
	case TopicLogs, TopicConsole, TopicMetrics, Wildcard:
		return true
	default:
		return false
	}
}

// encode serialises a server message. Nil data is sent as an empty object.
func encode(t events.EventType, serverID string, ts time.Time, data any) ([]byte, error) {
	if data == nil {
		data = struct{}{}
	}
	payload, err := json.Marshal(ServerMessage{
		Type:      string(t),
		ServerID:  serverID,
		Timestamp: ts.UTC(),
		Data:      data,
	})
	if err != nil {
		return nil, fmt.Errorf("encode %s message: %w", t, err)
	}
	return payload, nil
}
