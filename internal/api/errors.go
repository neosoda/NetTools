package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"gorm.io/gorm"
)

// Error is the normalized API error. It is serialized as
// {"error":{"code":"...","message":"...","details":...,"request_id":"..."}}.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code" doc:"Stable machine-readable error code."`
	Message string `json:"message" doc:"Human-readable explanation."`
	Details any    `json:"details,omitempty" doc:"Optional structured context (validation problems, preview...)."`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Errorf builds an API error.
func Errorf(status int, code, format string, args ...any) *Error {
	return &Error{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

// Common errors returned by handlers.
func BadRequest(format string, args ...any) *Error {
	return Errorf(http.StatusBadRequest, "invalid_request", format, args...)
}
func NotFound(format string, args ...any) *Error {
	return Errorf(http.StatusNotFound, "not_found", format, args...)
}
func Forbidden(format string, args ...any) *Error {
	return Errorf(http.StatusForbidden, "forbidden", format, args...)
}
func Conflict(format string, args ...any) *Error {
	return Errorf(http.StatusConflict, "conflict", format, args...)
}

// asAPIError maps any handler error to a normalized error.
func asAPIError(err error) *Error {
	var apiErr *Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &apiErr):
		return apiErr
	case errors.Is(err, gorm.ErrRecordNotFound):
		return NotFound("resource not found")
	case errors.Is(err, context.DeadlineExceeded):
		return Errorf(http.StatusGatewayTimeout, "timeout", "operation timed out")
	case errors.Is(err, context.Canceled):
		return Errorf(499, "cancelled", "operation cancelled")
	default:
		// Business rule violations reported by the shared engine.
		return Errorf(http.StatusUnprocessableEntity, "operation_failed", "%s", err.Error())
	}
}

// errorCatalog documents error codes for humans and agents.
var errorCatalog = []map[string]any{
	{"code": "unauthorized", "status": 401, "meaning": "Missing, invalid, expired or revoked API key."},
	{"code": "insufficient_scope", "status": 403, "meaning": "The key lacks the scope required by the operation."},
	{"code": "forbidden", "status": 403, "meaning": "Access denied (group restriction, source address...)."},
	{"code": "not_found", "status": 404, "meaning": "Unknown resource or route."},
	{"code": "invalid_request", "status": 400, "meaning": "Malformed JSON, unknown field or invalid parameter."},
	{"code": "dry_run_unsupported", "status": 400, "meaning": "The operation has no simulation mode."},
	{"code": "conflict", "status": 409, "meaning": "A job of the same kind is already running, or idempotency key reuse with another payload."},
	{"code": "payload_too_large", "status": 413, "meaning": "Request body exceeds the configured limit."},
	{"code": "operation_failed", "status": 422, "meaning": "The NetTools engine rejected or failed the operation; see message."},
	{"code": "confirmation_required", "status": 428, "meaning": "Destructive operation: repeat with confirm=true (details may include a preview)."},
	{"code": "rate_limited", "status": 429, "meaning": "Too many requests or concurrent jobs; retry after Retry-After seconds."},
	{"code": "cancelled", "status": 499, "meaning": "The operation was cancelled."},
	{"code": "internal_error", "status": 500, "meaning": "Unexpected server error."},
	{"code": "timeout", "status": 504, "meaning": "The operation exceeded its time limit."},
}
