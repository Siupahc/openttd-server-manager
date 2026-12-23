package api

import (
	"errors"
	"net/http"
	"time"

	"openttd-server-manager/internal/auth"
)

// PrepareTwoFactorRequest is the body of POST /api/v1/auth/2fa/prepare.
type PrepareTwoFactorRequest struct {
	Password string `json:"password"`
}

// EnableTwoFactorRequest is the body of POST /api/v1/auth/2fa/enable.
type EnableTwoFactorRequest struct {
	Code string `json:"code"`
}

// BothFactorsRequest confirms an action with the password and a two-factor or
// recovery code.
type BothFactorsRequest struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

// RecoveryCodesResponse hands out new recovery codes, the only time they can be
// read.
type RecoveryCodesResponse struct {
	RecoveryCodes []string `json:"recoveryCodes"`
}

func (s *Server) handleTwoFactorStatus(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.UserFromContext(r.Context())
	status, err := s.auth.TwoFactorStatus(r.Context(), user.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, status)
}

func (s *Server) handlePrepareTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req PrepareTwoFactorRequest
	if !s.allowPasswordAttempt(w, r) || !decodeJSON(w, r, &req) {
		return
	}
	user, _ := auth.UserFromContext(r.Context())
	setup, err := s.auth.PrepareTwoFactor(r.Context(), user.ID, req.Password)
	if err != nil {
		s.writeTwoFactorError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, setup)
}

func (s *Server) handleEnableTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req EnableTwoFactorRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	session, _ := auth.SessionFromContext(r.Context())
	codes, revoked, err := s.auth.EnableTwoFactor(r.Context(), session.User.ID, req.Code, session.TokenHash)
	if err != nil {
		s.writeTwoFactorError(w, r, err)
		return
	}
	// Open WebSocket connections were only authenticated on upgrade.
	if s.sessions != nil {
		for _, hash := range revoked {
			s.sessions.DisconnectSession(hash)
		}
	}
	WriteJSON(w, http.StatusOK, RecoveryCodesResponse{RecoveryCodes: codes})
}

func (s *Server) handleDisableTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req BothFactorsRequest
	if !s.allowPasswordAttempt(w, r) || !decodeJSON(w, r, &req) {
		return
	}
	user, _ := auth.UserFromContext(r.Context())
	if err := s.auth.DisableTwoFactor(r.Context(), user.ID, req.Password, req.Code); err != nil {
		s.writeTwoFactorError(w, r, err)
		return
	}
	writeNoContent(w)
}

func (s *Server) handleRegenerateRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	var req BothFactorsRequest
	if !s.allowPasswordAttempt(w, r) || !decodeJSON(w, r, &req) {
		return
	}
	user, _ := auth.UserFromContext(r.Context())
	codes, err := s.auth.RegenerateRecoveryCodes(r.Context(), user.ID, req.Password, req.Code)
	if err != nil {
		s.writeTwoFactorError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, RecoveryCodesResponse{RecoveryCodes: codes})
}

// writeTwoFactorError answers a failed request of a signed in user. Wrong
// passwords and codes are a 403: a 401 would tell the client that its session
// has ended.
func (s *Server) writeTwoFactorError(w http.ResponseWriter, r *http.Request, err error) {
	if writeCodeError(w, http.StatusForbidden, err) {
		return
	}
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		WriteError(w, http.StatusForbidden, CodeInvalidCredentials, "Wrong password.")
	case errors.Is(err, auth.ErrTwoFactorEnabled):
		WriteError(w, http.StatusConflict, CodeConflict, auth.ErrTwoFactorEnabled.Error())
	case errors.Is(err, auth.ErrTwoFactorNotEnabled):
		WriteError(w, http.StatusConflict, CodeConflict, auth.ErrTwoFactorNotEnabled.Error())
	case errors.Is(err, auth.ErrTwoFactorNotPrepared):
		WriteError(w, http.StatusConflict, CodeConflict, auth.ErrTwoFactorNotPrepared.Error())
	default:
		s.internalError(w, r, err)
	}
}

// writeCodeError answers with status if err is about a missing or wrong
// two-factor code, and reports whether it did.
func writeCodeError(w http.ResponseWriter, status int, err error) bool {
	var limit *auth.CodeLimitError
	switch {
	case errors.Is(err, auth.ErrCodeRequired):
		WriteError(w, status, CodeTwoFactorRequired, auth.ErrCodeRequired.Error())
	case errors.Is(err, auth.ErrInvalidCode):
		// A wrong clock, common on boards without a battery, rejects every code.
		// Showing it is what makes that problem visible.
		WriteError(w, status, CodeInvalidCode, "Invalid or already used code. If every code is rejected, check the clocks: the manager's shows "+
			time.Now().UTC().Format("15:04:05")+" UTC.")
	case errors.As(err, &limit):
		rateLimited(w, limit.RetryAfter, "Too many wrong codes. Wait a few minutes, or use a recovery code.")
	default:
		return false
	}
	return true
}
