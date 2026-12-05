package assistant

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Bank5y/keine/internal/netguard"
)

// TransportError turns an HTTP client or stream read failure into a
// categorized *Error, except when the caller cancelled ctx (ctx.Err() is
// returned as-is).
func TransportError(ctx context.Context, err error) error {
	if netguard.Blocked(err) {
		return &Error{Category: ErrBlocked, Detail: err.Error()}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &Error{Category: ErrTimeout, Detail: err.Error()}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var ne interface{ Timeout() bool }
	if errors.As(err, &ne) && ne.Timeout() {
		return &Error{Category: ErrTimeout, Detail: err.Error()}
	}
	return &Error{Category: ErrUnavailable, Detail: err.Error()}
}

// StatusError classifies a non-200 HTTP response from an upstream model
// endpoint into a categorized *Error.
func StatusError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	detail := fmt.Sprintf("%d: %s", resp.StatusCode, bytes.TrimSpace(raw))
	cat := ErrInvalidRequest
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		cat = ErrAuth
	case resp.StatusCode == http.StatusPaymentRequired || QuotaMessage(string(raw)):
		cat = ErrQuotaExhausted
	case resp.StatusCode == http.StatusNotFound:
		cat = ErrNotFound
	case resp.StatusCode == http.StatusTooManyRequests:
		cat = ErrRateLimited
	case resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusGatewayTimeout:
		cat = ErrTimeout
	case resp.StatusCode >= 500:
		cat = ErrUnavailable
	}
	return &Error{Category: cat, Detail: detail}
}

// QuotaMessage spots "out of credit" answers, which some providers send as 429.
func QuotaMessage(body string) bool {
	return strings.Contains(body, "insufficient_quota") || strings.Contains(body, "Insufficient Balance")
}

// StreamError classifies an upstream in-stream error payload into a
// categorized *Error.
func StreamError(kind string, code any, message string) error {
	detail := fmt.Sprintf("%s %v: %s", kind, code, message)
	cat := ErrUnavailable
	switch {
	case QuotaMessage(detail):
		cat = ErrQuotaExhausted
	case strings.Contains(detail, "rate_limit"):
		cat = ErrRateLimited
	case strings.Contains(detail, "invalid_request"):
		cat = ErrInvalidRequest
	case strings.Contains(detail, "authentication") || strings.Contains(detail, "invalid_api_key"):
		cat = ErrAuth
	case strings.Contains(detail, "not_found"):
		cat = ErrNotFound
	case strings.Contains(detail, "timeout"):
		cat = ErrTimeout
	}
	return &Error{Category: cat, Detail: detail}
}
