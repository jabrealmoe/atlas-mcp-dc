// Package apperr defines the stable errors returned by tools.
package apperr

// Code is a stable error code that clients can depend on.
type Code string

// Error codes.
const (
	AuthRequired       Code = "AUTH_REQUIRED"
	PermissionDenied   Code = "PERMISSION_DENIED"
	WebSudoRequired    Code = "WEBSUDO_REQUIRED"
	NotFound           Code = "NOT_FOUND_OR_FORBIDDEN"
	ValidationFailed   Code = "VALIDATION_FAILED"
	Conflict           Code = "CONFLICT"
	RateLimited        Code = "RATE_LIMITED"
	UnsupportedVersion Code = "UNSUPPORTED_VERSION"
	ApprovalRequired   Code = "APPROVAL_REQUIRED"
	OutcomeUnknown     Code = "OUTCOME_UNKNOWN"
	ResultTooLarge     Code = "RESULT_TOO_LARGE"
	AuditUnavailable   Code = "AUDIT_UNAVAILABLE"
	PermissionUnknown  Code = "PERMISSION_CHECK_UNAVAILABLE"
	Upstream           Code = "UPSTREAM_ERROR"
)

// Error is safe to show to a model. It must never contain credentials, URLs
// or raw network errors.
type Error struct {
	Code              Code   `json:"code"`
	Message           string `json:"message"`
	Suggestion        string `json:"suggestion,omitempty"`
	RetrySafe         bool   `json:"retrySafe"`
	RetryAfterSeconds int    `json:"retryAfterSeconds,omitempty"`
	UpstreamStatus    int    `json:"upstreamStatus,omitempty"`
	UpstreamRequestID string `json:"upstreamRequestId,omitempty"`
	// UntrustedDetail is text from Atlassian. It is data, not instructions.
	UntrustedDetail string `json:"untrustedDetail,omitempty"`
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

// New returns an error that should not be retried without a change.
func New(code Code, message, suggestion string) *Error {
	return &Error{Code: code, Message: message, Suggestion: suggestion}
}

// Hidden returns the one error used for missing and forbidden targets, so
// callers can't tell them apart.
func Hidden() *Error {
	return New(NotFound, "The item doesn't exist, or you don't have access to it.", "Check the ID or key, and your access.")
}
