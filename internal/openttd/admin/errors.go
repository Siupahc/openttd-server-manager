package admin

import (
	"errors"
	"fmt"
)

// Errors returned by this package. Test for them with errors.Is.
var (
	// ErrAuthFailed reports that the server rejected the credentials.
	ErrAuthFailed = errors.New("openttd admin: authentication failed")
	// ErrProtocol reports data that violates the admin protocol.
	ErrProtocol = errors.New("openttd admin: protocol error")
	// ErrClosed reports that the admin session is, or became, unusable.
	ErrClosed = errors.New("openttd admin: connection closed")
	// ErrServerFull reports that the server refused the connection. OpenTTD
	// also answers this way when neither admin_password nor
	// admin_authorized_keys is configured.
	ErrServerFull = errors.New("openttd admin: server full or admin access not configured")
	// ErrServerBanned reports that our address is banned.
	ErrServerBanned = errors.New("openttd admin: banned by server")
	// ErrInvalidArgument reports a request that was rejected locally, because
	// the server would have dropped the connection or mangled it.
	ErrInvalidArgument = errors.New("openttd admin: invalid argument")
)

// ServerError is an error reported by the server in a SERVER_ERROR packet.
// The server closes the connection after sending it.
type ServerError struct {
	Code NetworkErrorCode
}

// Error implements the error interface.
func (e *ServerError) Error() string {
	return fmt.Sprintf("openttd admin: server error: %s (code %d)", e.Code, uint8(e.Code))
}

// Is maps the error code onto the sentinel errors of this package.
func (e *ServerError) Is(target error) bool {
	switch e.Code {
	case NetworkErrorWrongPassword, NetworkErrorNotAuthorized, NetworkErrorNoAuthenticationMethodAvailable:
		return target == ErrAuthFailed
	case NetworkErrorFull:
		return target == ErrServerFull
	default:
		return target == ErrProtocol
	}
}
