package ws

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime/debug"
	"sync"
)

// ChatRequest is the payload of a "chat.send" client message.
type ChatRequest struct {
	Scope    string `json:"scope"`
	TargetID uint32 `json:"targetId,omitempty"`
	Message  string `json:"message"`
}

// ChatHandler sends the chat messages of clients.
//
// SendChat must return once ctx is done: a connection is only released after its
// messages have been dealt with. The text of a returned error is shown to the
// client, so it must not carry internal details or secrets. A message that was
// sent is expected to reach the clients as a "server.chat" event on the bus.
type ChatHandler interface {
	SendChat(ctx context.Context, serverID, actor string, req ChatRequest) error
}

// chatSend validates a "chat.send" message and sends it in the background. Only
// failures are answered, and to the sender only.
func (h *Hub) chatSend(c *client, tasks *sync.WaitGroup, msg ClientMessage) {
	if h.opts.Chat == nil {
		h.replyError(c, msg.ServerID, CodeUnsupported, fmt.Sprintf("%q is not supported", msg.Type))
		return
	}
	if msg.ServerID == "" || len(msg.ServerID) > maxServerIDLen {
		h.replyError(c, "", CodeInvalidMessage, fmt.Sprintf(`%s requires a valid "serverId"`, msg.Type))
		return
	}
	// A pointer tells "null" apart from an object.
	var request *ChatRequest
	if err := json.Unmarshal(msg.Data, &request); err != nil || request == nil {
		h.replyError(c, msg.ServerID, CodeInvalidMessage,
			fmt.Sprintf(`%s requires "data" of the form {"scope": string, "targetId": number, "message": string}`, msg.Type))
		return
	}
	select {
	case c.chatSlots <- struct{}{}:
	default:
		h.replyError(c, msg.ServerID, CodeLimitExceeded, "too many chat messages in progress")
		return
	}
	tasks.Go(func() {
		err := h.deliverChat(c, msg.ServerID, *request)
		// Free the slot first: the client may send its next message as soon as
		// it sees the error.
		<-c.chatSlots
		if err != nil {
			h.replyError(c, msg.ServerID, CodeChatFailed, err.Error())
		}
	})
}

// deliverChat hands one chat message to the handler. It runs outside of the HTTP
// server's goroutine, so it has to contain panics itself.
func (h *Hub) deliverChat(c *client, serverID string, request ChatRequest) (err error) {
	defer func() {
		if v := recover(); v != nil {
			h.opts.Logger.Error("panic while sending chat message",
				"serverId", serverID, "panic", v, "stack", string(debug.Stack()))
			err = errInternal
		}
	}()

	ctx, cancel := context.WithTimeout(c.commandCtx, h.opts.CommandTimeout)
	defer cancel()
	return h.opts.Chat.SendChat(ctx, serverID, c.actor, request)
}
