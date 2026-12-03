package auth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// CookieName is the name of the session cookie.
const CookieName = "ottd_session"

// SetSessionCookie stores a session token in the client. The cookie lifetime is
// derived from expiresAt and the wall clock.
func SetSessionCookie(w http.ResponseWriter, r *http.Request, token string, expiresAt time.Time) {
	cookie := sessionCookie(r, token)
	cookie.Expires = expiresAt
	// Round up so that a still valid session never gets MaxAge 0, which would
	// omit the attribute altogether.
	if remaining := time.Until(expiresAt); remaining > 0 {
		cookie.MaxAge = int((remaining + time.Second - 1) / time.Second)
	} else {
		cookie.MaxAge = -1
	}
	http.SetCookie(w, cookie)
}

// ClearSessionCookie makes the client drop the session cookie.
func ClearSessionCookie(w http.ResponseWriter, r *http.Request) {
	cookie := sessionCookie(r, "")
	cookie.Expires = time.Unix(0, 0)
	cookie.MaxAge = -1
	http.SetCookie(w, cookie)
}

func sessionCookie(r *http.Request, value string) *http.Cookie {
	return &http.Cookie{
		Name:     CookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	}
}

// isHTTPS reports whether the client connection uses TLS, either directly or at
// a reverse proxy. A forged X-Forwarded-Proto header can only make the cookie of
// the forging client stricter.
func isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	// Chained proxies append values; the first one describes the client side.
	proto, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}

// TokenFromRequest returns the session token sent by the client, if any.
func TokenFromRequest(r *http.Request) (string, bool) {
	cookie, err := r.Cookie(CookieName)
	if err != nil || cookie.Value == "" {
		return "", false
	}
	return cookie.Value, true
}

type userKey struct{}

// WithUser returns a context carrying the authenticated user.
func WithUser(ctx context.Context, u User) context.Context {
	return context.WithValue(ctx, userKey{}, u)
}

// UserFromContext returns the user stored by WithUser.
func UserFromContext(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userKey{}).(User)
	return u, ok
}

type sessionKey struct{}

// WithSession returns a context carrying the authenticated session.
func WithSession(ctx context.Context, info SessionInfo) context.Context {
	return context.WithValue(ctx, sessionKey{}, info)
}

// SessionFromContext returns the session stored by WithSession.
func SessionFromContext(ctx context.Context) (SessionInfo, bool) {
	info, ok := ctx.Value(sessionKey{}).(SessionInfo)
	return info, ok
}

// RequireAuth returns middleware that lets only requests with a valid session
// through, with the user available from UserFromContext and the session from
// SessionFromContext. Requests with a
// missing, invalid or expired session are passed to onUnauthorized (a plain 401
// error if nil). A failure to check the session is answered with a 500 error, so
// that a database problem is not mistaken for a logout.
func (s *Service) RequireAuth(onUnauthorized func(http.ResponseWriter, *http.Request)) func(http.Handler) http.Handler {
	if onUnauthorized == nil {
		onUnauthorized = func(w http.ResponseWriter, r *http.Request) {
			s.writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required")
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := TokenFromRequest(r)
			if !ok {
				onUnauthorized(w, r)
				return
			}
			session, err := s.AuthenticateSession(r.Context(), token)
			if errors.Is(err, ErrUnauthorized) {
				onUnauthorized(w, r)
				return
			}
			if err != nil {
				s.log.ErrorContext(r.Context(), "check session", "error", err)
				s.writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Internal server error")
				return
			}
			ctx := WithSession(WithUser(r.Context(), session.User), session)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// writeError writes the API error envelope. code and message must be constants
// that need no JSON escaping.
func (s *Service) writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if _, err := io.WriteString(w, `{"error":{"code":"`+code+`","message":"`+message+`"}}`+"\n"); err != nil {
		s.log.DebugContext(r.Context(), "write error response", "error", err)
	}
}
