// Package webhooks implements outgoing webhooks: their persistent store, the
// generic, Discord and Slack payload formats, and the asynchronous dispatcher
// that forwards activity entries from the event bus.
package webhooks

import (
	"errors"
	"slices"
	"strings"

	"openttd-server-manager/internal/activity"
)

var (
	// ErrNotFound is returned when no webhook has the requested ID.
	ErrNotFound = errors.New("webhook not found")
	// ErrInvalidInput is returned, wrapped with details, for rejected values.
	ErrInvalidInput = errors.New("invalid webhook input")
)

// Payload formats.
const (
	FormatGeneric = "generic"
	FormatDiscord = "discord"
	FormatSlack   = "slack"
)

// eventAll is the pattern that matches every event.
const eventAll = "*"

// eventTest is the event of the payload sent by Dispatcher.SendTest.
const eventTest = "webhook.test"

// Webhook is the public view of a configured webhook. It never carries the
// signing secret, only whether one is set.
type Webhook struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	URL        string   `json:"url"`
	HasSecret  bool     `json:"hasSecret"`
	Format     string   `json:"format"`
	Events     []string `json:"events"`   // never nil
	ServerID   string   `json:"serverId"` // empty means all servers
	Enabled    bool     `json:"enabled"`
	LastStatus int      `json:"lastStatus"` // HTTP status, 0 if none was received
	LastError  string   `json:"lastError"`
	LastSentAt string   `json:"lastSentAt"` // RFC 3339, empty if never sent
	CreatedAt  string   `json:"createdAt"`
	UpdatedAt  string   `json:"updatedAt"`
}

// CreateRequest describes a new webhook.
type CreateRequest struct {
	Name     string   `json:"name"`
	URL      string   `json:"url"`
	Secret   string   `json:"secret"`
	Format   string   `json:"format"` // empty selects FormatGeneric
	Events   []string `json:"events"`
	ServerID string   `json:"serverId"`
	Enabled  *bool    `json:"enabled"` // nil means true
}

// UpdateRequest changes the fields that are not nil.
type UpdateRequest struct {
	Name     *string   `json:"name"`
	URL      *string   `json:"url"`
	Secret   *string   `json:"secret"` // nil keeps, "" clears, else replaces
	Format   *string   `json:"format"`
	Events   *[]string `json:"events"`
	ServerID *string   `json:"serverId"`
	Enabled  *bool     `json:"enabled"`
}

// TestResult is the outcome of a test delivery.
type TestResult struct {
	OK         bool   `json:"ok"`
	StatusCode int    `json:"statusCode"`
	Error      string `json:"error,omitempty"`
	DurationMs int64  `json:"durationMs"`
}

// SupportedEvents returns the standard event choices offered for a webhook,
// starting with "*". The caller owns the returned slice.
func SupportedEvents() []string {
	return []string{
		eventAll,
		activity.ActionServerCreated,
		activity.ActionServerDeleted,
		activity.ActionServerStarted,
		activity.ActionServerStopped,
		activity.ActionServerRestarted,
		activity.ActionServerCrashed,
		activity.ActionConfigUpdated,
		activity.ActionPlayerJoined,
		activity.ActionPlayerLeft,
		activity.ActionPlayerKicked,
		activity.ActionPlayerBanned,
		activity.ActionPlayerUnbanned,
		activity.ActionPlayerMoved,
		activity.ActionCompanyFounded,
		activity.ActionCompanyRemoved,
		activity.ActionCompanyReset,
		activity.ActionSaveCreated,
		activity.ActionSaveUploaded,
		activity.ActionSaveLoaded,
		activity.ActionSaveDeleted,
		activity.ActionBackupCreated,
		activity.ActionBackupDeleted,
		activity.ActionNewGRFUploaded,
		activity.ActionNewGRFDeleted,
	}
}

// MatchesEvent reports whether any pattern selects action: "*" selects every
// action, a pattern ending with "." selects all actions starting with it, and
// any other pattern selects only the identical action.
func MatchesEvent(patterns []string, action string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool {
		return p == eventAll || p == action ||
			(strings.HasSuffix(p, ".") && strings.HasPrefix(action, p))
	})
}
