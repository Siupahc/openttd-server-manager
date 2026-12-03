package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"openttd-server-manager/internal/webhooks"
)

// WebhookService manages the outgoing webhooks. A *webhooks.Store together with
// the SendTest of a *webhooks.Dispatcher provides the methods; implementations
// also announce changes on the event bus.
type WebhookService interface {
	List(ctx context.Context) ([]webhooks.Webhook, error)
	Create(ctx context.Context, req webhooks.CreateRequest) (webhooks.Webhook, error)
	Update(ctx context.Context, id string, req webhooks.UpdateRequest) (webhooks.Webhook, error)
	Delete(ctx context.Context, id string) error
	SendTest(ctx context.Context, id string) (webhooks.TestResult, error)
}

// WebhookListResponse is the body of GET /api/v1/webhooks.
type WebhookListResponse struct {
	Webhooks        []webhooks.Webhook `json:"webhooks"`
	SupportedEvents []string           `json:"supportedEvents"`
}

func (s *Server) webhookError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, webhooks.ErrNotFound):
		WriteError(w, http.StatusNotFound, CodeNotFound, webhooks.ErrNotFound.Error())
	case errors.Is(err, webhooks.ErrInvalidInput):
		// Validation messages never repeat URLs or secrets.
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, strings.ReplaceAll(err.Error(), "\n", "; "))
	default:
		s.internalError(w, r, err)
	}
}

func (s *Server) handleListWebhooks(w http.ResponseWriter, r *http.Request) {
	hooks, err := s.webhooks.List(r.Context())
	if err != nil {
		s.webhookError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, WebhookListResponse{Webhooks: nonNil(hooks), SupportedEvents: webhooks.SupportedEvents()})
}

func (s *Server) handleCreateWebhook(w http.ResponseWriter, r *http.Request) {
	var req webhooks.CreateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	hook, err := s.webhooks.Create(r.Context(), req)
	if err != nil {
		s.webhookError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusCreated, hook)
}

func (s *Server) handleUpdateWebhook(w http.ResponseWriter, r *http.Request) {
	var req webhooks.UpdateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	hook, err := s.webhooks.Update(r.Context(), r.PathValue("id"), req)
	if err != nil {
		s.webhookError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, hook)
}

func (s *Server) handleDeleteWebhook(w http.ResponseWriter, r *http.Request) {
	if err := s.webhooks.Delete(r.Context(), r.PathValue("id")); err != nil {
		s.webhookError(w, r, err)
		return
	}
	writeNoContent(w)
}

// handleTestWebhook reports a failed delivery in the result, not as an error.
func (s *Server) handleTestWebhook(w http.ResponseWriter, r *http.Request) {
	result, err := s.webhooks.SendTest(r.Context(), r.PathValue("id"))
	if err != nil {
		s.webhookError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, result)
}
