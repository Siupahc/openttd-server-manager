package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"openttd-server-manager/internal/auth"
)

// Credentials is the body of the login request.
type Credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
	// Code is a two-factor or recovery code, for accounts that need one: a login
	// without it is answered with TWO_FACTOR_REQUIRED.
	Code string `json:"code"`
}

// SetupRequest is the body of POST /api/v1/auth/setup.
type SetupRequest struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	SetupToken string `json:"setupToken"`
}

// AuthStatus is the body of GET /api/v1/auth/status.
type AuthStatus struct {
	NeedsSetup         bool       `json:"needsSetup"`
	SetupTokenRequired bool       `json:"setupTokenRequired,omitempty"`
	Authenticated      bool       `json:"authenticated"`
	User               *auth.User `json:"user"`
}

// SessionResponse answers a successful setup or login. The session token
// travels in the cookie only.
type SessionResponse struct {
	User      auth.User `json:"user"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// UserResponse is the body of GET /api/v1/auth/me.
type UserResponse struct {
	User auth.User `json:"user"`
}

func unauthorized(w http.ResponseWriter, _ *http.Request) {
	WriteError(w, http.StatusUnauthorized, CodeUnauthorized, "authentication required")
}

// internalError logs err and answers with a generic 500.
func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.logger.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	WriteError(w, http.StatusInternalServerError, CodeInternal, "internal server error")
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	needsSetup, err := s.auth.NeedsSetup(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	status := AuthStatus{
		NeedsSetup:         needsSetup,
		SetupTokenRequired: needsSetup && s.setupToken != "",
	}
	if token, ok := auth.TokenFromRequest(r); ok {
		user, err := s.auth.Authenticate(r.Context(), token)
		switch {
		case err == nil:
			status.Authenticated, status.User = true, &user
		case !errors.Is(err, auth.ErrUnauthorized):
			s.internalError(w, r, err)
			return
		}
	}
	WriteJSON(w, http.StatusOK, status)
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if s.setupToken != "" {
		if ok, retryAfter := s.setups.allow(clientIP(r, s.trustedProxies)); !ok {
			rateLimited(w, retryAfter, "too many setup attempts, try again later")
			return
		}
	}
	var req SetupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if s.setupToken != "" {
		needsSetup, err := s.auth.NeedsSetup(r.Context())
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if !needsSetup {
			WriteError(w, http.StatusConflict, CodeAlreadyConfigured, auth.ErrAlreadyConfigured.Error())
			return
		}
		got := strings.TrimSpace(req.SetupToken)
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.setupToken)) != 1 {
			WriteError(w, http.StatusForbidden, CodeForbidden, "invalid setup token; check the manager startup logs for the one-time setup token")
			return
		}
	}
	_, err := s.auth.SetupAdmin(r.Context(), req.Username, req.Password)
	switch {
	case errors.Is(err, auth.ErrAlreadyConfigured):
		WriteError(w, http.StatusConflict, CodeAlreadyConfigured, auth.ErrAlreadyConfigured.Error())
	case errors.Is(err, auth.ErrInvalidInput):
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, err.Error())
	case err != nil:
		s.internalError(w, r, err)
	default:
		s.startSession(w, r, Credentials{Username: req.Username, Password: req.Password}, http.StatusCreated)
	}
}

// allowPasswordAttempt applies the per client limit on password checks. If it is
// exceeded, it answers the request and returns false.
func (s *Server) allowPasswordAttempt(w http.ResponseWriter, r *http.Request) bool {
	ok, retryAfter := s.logins.allow(clientIP(r, s.trustedProxies))
	if !ok {
		rateLimited(w, retryAfter, "Too many attempts. Wait a minute before trying again.")
	}
	return ok
}

func rateLimited(w http.ResponseWriter, retryAfter time.Duration, message string) {
	seconds := max(1, int(math.Ceil(retryAfter.Seconds())))
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	WriteError(w, http.StatusTooManyRequests, CodeRateLimited, message)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.allowPasswordAttempt(w, r) {
		return
	}
	var creds Credentials
	if !decodeJSON(w, r, &creds) {
		return
	}
	s.startSession(w, r, creds, http.StatusOK)
}

// startSession logs in and answers with the session cookie.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, creds Credentials, status int) {
	session, err := s.auth.Login(r.Context(), creds.Username, creds.Password, creds.Code)
	if errors.Is(err, auth.ErrInvalidCredentials) {
		WriteError(w, http.StatusUnauthorized, CodeInvalidCredentials, auth.ErrInvalidCredentials.Error())
		return
	}
	if writeCodeError(w, http.StatusUnauthorized, err) {
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auth.SetSessionCookie(w, r, session.Token, session.ExpiresAt)
	WriteJSON(w, status, SessionResponse{User: session.User, ExpiresAt: session.ExpiresAt})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	auth.ClearSessionCookie(w, r)
	if token, ok := auth.TokenFromRequest(r); ok {
		// A client that goes away must still end up logged out.
		if err := s.auth.Logout(context.WithoutCancel(r.Context()), token); err != nil {
			// The session is still valid: do not report success.
			s.internalError(w, r, err)
			return
		}
		// Open WebSocket connections were only authenticated on upgrade.
		if s.sessions != nil {
			s.sessions.DisconnectSession(auth.HashToken(token))
		}
	}
	writeNoContent(w)
}

// UpdateProfileRequest is the body of PATCH /api/v1/auth/me. Fields left out
// are not changed.
type UpdateProfileRequest struct {
	// Language is the language of the UI, one of auth.Languages, or empty to
	// follow the browser.
	Language *string `json:"language"`
}

// handleUpdateProfile changes what a user decides about their own account.
func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		unauthorized(w, r)
		return
	}
	var req UpdateProfileRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Language != nil {
		err := s.auth.SetLanguage(r.Context(), user.ID, *req.Language)
		switch {
		case errors.Is(err, auth.ErrInvalidInput):
			WriteError(w, http.StatusBadRequest, CodeInvalidInput, err.Error())
			return
		case errors.Is(err, auth.ErrUnauthorized):
			unauthorized(w, r)
			return
		case err != nil:
			s.internalError(w, r, err)
			return
		}
		user.Language = *req.Language
	}
	WriteJSON(w, http.StatusOK, UserResponse{User: user})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		unauthorized(w, r)
		return
	}
	WriteJSON(w, http.StatusOK, UserResponse{User: user})
}
