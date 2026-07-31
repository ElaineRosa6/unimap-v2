package unierror

import "fmt"

// ErrorCode is a structured error code for API responses.
type ErrorCode string

const (
	// General
	CodeInternalError  ErrorCode = "INTERNAL_ERROR"
	CodeInvalidRequest ErrorCode = "INVALID_REQUEST"
	CodeNotFound       ErrorCode = "NOT_FOUND"
	CodeRateLimited    ErrorCode = "RATE_LIMITED"

	// Auth
	CodeAuthRequired   ErrorCode = "AUTH_REQUIRED"
	CodeAuthFailed     ErrorCode = "AUTH_FAILED"
	CodeQuotaExhausted ErrorCode = "QUOTA_EXHAUSTED"

	// Engine
	CodeEngineNotFound ErrorCode = "ENGINE_NOT_FOUND"
	CodeEngineDisabled ErrorCode = "ENGINE_DISABLED"
	CodeEngineError    ErrorCode = "ENGINE_ERROR"
	CodeEngineTimeout  ErrorCode = "ENGINE_TIMEOUT"

	// Query
	CodeQueryInvalid ErrorCode = "QUERY_INVALID"
	CodeQueryTimeout ErrorCode = "QUERY_TIMEOUT"
	CodeNoResults    ErrorCode = "NO_RESULTS"

	// Tools
	CodeToolNotFound ErrorCode = "TOOL_NOT_FOUND"
	CodeToolFailed   ErrorCode = "TOOL_FAILED"
)

// APIError is a structured error for JSON API responses.
type APIError struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
	Detail  string    `json:"detail,omitempty"`
	Engine  string    `json:"engine,omitempty"`
}

func (e *APIError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("[%s] %s: %s", e.Code, e.Message, e.Detail)
	}
	return fmt.Sprintf("[%s] %s", e.Code, e.Message)
}

// NewAPIError creates a new APIError.
func NewAPIError(code ErrorCode, message string) *APIError {
	return &APIError{Code: code, Message: message}
}

// WithDetail adds detail to the error.
func (e *APIError) WithDetail(detail string) *APIError {
	e.Detail = detail
	return e
}

// WithEngine adds engine context to the error.
func (e *APIError) WithEngine(engine string) *APIError {
	e.Engine = engine
	return e
}

// HTTPStatus maps error codes to HTTP status codes.
func (e *APIError) HTTPStatus() int {
	switch e.Code {
	case CodeInvalidRequest, CodeQueryInvalid:
		return 400
	case CodeAuthRequired, CodeAuthFailed:
		return 401
	case CodeQuotaExhausted:
		return 429
	case CodeRateLimited:
		return 429
	case CodeNotFound, CodeEngineNotFound, CodeToolNotFound:
		return 404
	case CodeEngineDisabled:
		return 403
	case CodeEngineTimeout, CodeQueryTimeout:
		return 504
	default:
		return 500
	}
}
