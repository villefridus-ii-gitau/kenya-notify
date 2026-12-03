package provider

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/villefridus-ii-gitau/kenya-notify/redaction"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

// ErrorCode is a stable, machine-readable classification of a provider failure.
// Callers can switch on it to decide whether to retry, fix configuration, or
// surface a user-facing message.
type ErrorCode string

const (
	ErrInvalidConfig     ErrorCode = "invalid_config"
	ErrInvalidRecipient  ErrorCode = "invalid_recipient"
	ErrAuthentication    ErrorCode = "authentication_failed"
	ErrAuthorization     ErrorCode = "authorization_failed"
	ErrRejected          ErrorCode = "rejected"
	ErrInsufficientFunds ErrorCode = "insufficient_funds"
	ErrRateLimited       ErrorCode = "rate_limited"
	ErrUpstream          ErrorCode = "upstream_error"
	ErrTimeout           ErrorCode = "timeout"
	ErrUnavailable       ErrorCode = "unavailable"
	ErrUnknown           ErrorCode = "unknown"
)

// Error is a structured provider failure. Provider and Channel identify where
// the failure occurred, Code classifies it, and Message is a redacted,
// single-line description safe to log or return to an API caller. The raw
// upstream body is never retained in full.
type Error struct {
	Provider  string
	Channel   store.Channel
	Code      ErrorCode
	Status    int
	Message   string
	Retryable bool
	Cause     error
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil provider error>"
	}
	var b strings.Builder
	if e.Provider != "" {
		fmt.Fprintf(&b, "%s", e.Provider)
	} else {
		b.WriteString("provider")
	}
	if e.Code != "" {
		fmt.Fprintf(&b, " [%s]", e.Code)
	}
	if e.Status > 0 {
		fmt.Fprintf(&b, " HTTP %d", e.Status)
	}
	if e.Message != "" {
		fmt.Fprintf(&b, ": %s", e.Message)
	}
	return b.String()
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// IsRetryable reports whether a provider failure is likely transient.
func IsRetryable(err error) bool {
	var pe *Error
	if errors.As(err, &pe) && pe != nil {
		return pe.Retryable
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	return false
}

// CodeOf returns the ErrorCode for err, or ErrUnknown for plain errors.
func CodeOf(err error) ErrorCode {
	var pe *Error
	if errors.As(err, &pe) && pe != nil && pe.Code != "" {
		return pe.Code
	}
	return ErrUnknown
}

// safeHTTPMessage redacts, flattens and truncates an upstream error body so it
// cannot leak recipient PII or credentials into logs.
func safeHTTPMessage(body []byte) string {
	msg := redaction.RedactString(string(body))
	msg = strings.Join(strings.Fields(msg), " ")
	const max = 256
	if len(msg) > max {
		msg = msg[:max] + "...(truncated)"
	}
	return msg
}

// statusErrorCode maps an HTTP status to a stable provider error code.
func statusErrorCode(status int) (ErrorCode, bool) {
	switch {
	case status == 401:
		return ErrAuthentication, false
	case status == 403:
		return ErrAuthorization, false
	case status == 408 || status == 429:
		return ErrRateLimited, true
	case status == 402:
		return ErrInsufficientFunds, false
	case status >= 500:
		return ErrUnavailable, true
	case status >= 400:
		return ErrRejected, false
	default:
		return ErrUpstream, true
	}
}

// transportError classifies network-level failures (timeouts, DNS, dial errors).
func transportError(name string, ch store.Channel, err error) *Error {
	code, retry := ErrUnavailable, true
	message := "provider connection failed"
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		code = ErrTimeout
		message = "provider connection timed out"
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		code, retry = ErrTimeout, false
		message = "provider request ended before a response was received"
	}
	return &Error{
		Provider: name, Channel: ch, Code: code, Message: message,
		Retryable: retry, Cause: err,
	}
}

// httpFailure builds a structured Error from an upstream HTTP response.
func httpFailure(name string, ch store.Channel, status int, body []byte) *Error {
	code, retry := statusErrorCode(status)
	return &Error{
		Provider: name, Channel: ch, Code: code, Status: status,
		Message: safeHTTPMessage(body), Retryable: retry,
	}
}

// rejection builds a structured Error for an API-level rejection (HTTP 2xx but
// the provider reported a failure in its JSON envelope).
func rejection(name string, ch store.Channel, message string, code ErrorCode) *Error {
	if code == "" {
		code = ErrRejected
	}
	msg := strings.Join(strings.Fields(redaction.RedactString(message)), " ")
	const max = 256
	if len(msg) > max {
		msg = msg[:max] + "...(truncated)"
	}
	return &Error{Provider: name, Channel: ch, Code: code, Message: msg, Retryable: false}
}

// configError builds a structured configuration error.
func configError(name string, ch store.Channel, message string) *Error {
	return &Error{Provider: name, Channel: ch, Code: ErrInvalidConfig, Message: message}
}
