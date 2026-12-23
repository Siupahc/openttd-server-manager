package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

// Error codes of the JSON error envelope.
const (
	CodeNotFound           = "NOT_FOUND"
	CodeMethodNotAllowed   = "METHOD_NOT_ALLOWED"
	CodeInternal           = "INTERNAL_ERROR"
	CodeUnauthorized       = "UNAUTHORIZED"
	CodeBadRequest         = "BAD_REQUEST"
	CodeInvalidInput       = "INVALID_INPUT"
	CodeInvalidCredentials = "INVALID_CREDENTIALS"
	CodeTwoFactorRequired  = "TWO_FACTOR_REQUIRED"
	CodeInvalidCode        = "INVALID_CODE"
	CodeAlreadyConfigured  = "ALREADY_CONFIGURED"
	CodeConflict           = "CONFLICT"
	CodeNoPortsAvailable   = "NO_PORTS_AVAILABLE"
	CodeServerNotRunning   = "SERVER_NOT_RUNNING"
	CodeAdminUnavailable   = "ADMIN_UNAVAILABLE"
	CodeRateLimited        = "RATE_LIMITED"
	CodeTooLarge           = "PAYLOAD_TOO_LARGE"
	CodeForbidden          = "FORBIDDEN"
	CodeUpstream           = "UPSTREAM_ERROR"
	CodeUnavailable        = "SERVICE_UNAVAILABLE"
)

// ErrorBody describes a failed request.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ErrorResponse is the JSON error envelope of the HTTP API.
type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

const contentTypeJSON = "application/json; charset=utf-8"

// WriteJSON writes v as a JSON response with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		slog.Error("encode JSON response", "error", err)
		status = http.StatusInternalServerError
		body = []byte(`{"error":{"code":"` + CodeInternal + `","message":"failed to encode response"}}`)
	}
	h := w.Header()
	h.Set("Content-Type", contentTypeJSON)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if _, err := w.Write(append(body, '\n')); err != nil {
		slog.Debug("write JSON response", "error", err)
	}
}

// WriteError writes the JSON error envelope.
func WriteError(w http.ResponseWriter, status int, code, message string) {
	WriteJSON(w, status, ErrorResponse{Error: ErrorBody{Code: code, Message: message}})
}
