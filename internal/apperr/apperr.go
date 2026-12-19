// Package apperr defines the stable error codes and structured errors shared
// by the core packages, the CLI, and the GUI.
package apperr

// Code is a stable machine-readable error code.
type Code string

const (
	CodeUsage             Code = "usage"
	CodeInternal          Code = "internal_error"
	CodeAuthRequired      Code = "auth_required"
	CodeInvalidToken      Code = "invalid_token"
	CodeNoTikTokLink      Code = "no_tiktok_link"
	CodeEligibilityDenied Code = "eligibility_denied"
	CodeNetwork           Code = "network_error"
	CodeUpstream          Code = "upstream_error"
	CodeRateLimited       Code = "rate_limited"
	CodeAlreadyLive       Code = "already_live"
	CodeStateConflict     Code = "state_conflict"
	CodeNotFound          Code = "not_found"
	CodeConfirmation      Code = "confirmation_required"
	CodeLoginPending      Code = "login_pending"
	CodeTimeout           Code = "timeout"
	CodeUnsupported       Code = "unsupported"
)

// Error is the structured error returned by core operations. Its fields map
// directly to the CLI's JSON error object.
type Error struct {
	Code      Code           `json:"code"`
	Message   string         `json:"message"`
	Hint      string         `json:"hint,omitempty"`
	Retryable bool           `json:"retryable"`
	Details   map[string]any `json:"details,omitempty"`
	Cause     error          `json:"-"`
}

func (e *Error) Error() string { return e.Message }

// Unwrap exposes the underlying cause for errors.Is and errors.As.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Warning is a non-fatal condition reported alongside a successful result.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// New returns an Error with the given code and message.
func New(code Code, message string) *Error {
	return &Error{Code: code, Message: message}
}
