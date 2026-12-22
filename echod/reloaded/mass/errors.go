package mass

import (
	"errors"
	"strconv"
)

// Errors of the Music Assistant client. None of them (nor anything wrapped in them) carries the
// address, the token or any part of an answer body.
var (
	ErrNotConfigured   = errors.New("music assistant is not configured")
	ErrAuth            = errors.New("music assistant refused the token")
	ErrNetwork         = errors.New("music assistant not reachable")
	ErrPlayerMissing   = errors.New("music assistant player not found")
	ErrPlayerAmbiguous = errors.New("music assistant player name is ambiguous")
	ErrServer          = errors.New("music assistant reported an error")
	ErrBadAnswer       = errors.New("music assistant answer not understood")
)

// ServerError is an ErrServer carrying only the HTTP status and the server's error_code (when the
// body had a short plain one); never the details.
type ServerError struct {
	Status int
	Code   string
}

func (e *ServerError) Error() string {
	if e.Code != "" {
		return ErrServer.Error() + ": " + e.Code
	}
	return ErrServer.Error() + ": http " + strconv.Itoa(e.Status)
}

func (e *ServerError) Is(target error) bool { return target == ErrServer }

// plainCode keeps an error_code only if it is a short identifier.
func plainCode(s string) string {
	if len(s) == 0 || len(s) > 64 {
		return ""
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.') {
			return ""
		}
	}
	return s
}

// TargetError is a speaker asked for by a name MA does not have, or that fits several; Names are those it has.
type TargetError struct{ Names []string }

func (e *TargetError) Error() string { return "mass: no such speaker" }
