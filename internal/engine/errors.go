package engine

import "errors"

var (
	ErrAdapterNotFound      = errors.New("engine adapter not found")
	ErrAuthenticationFailed = errors.New("authentication failed")
	ErrQuotaExceeded        = errors.New("quota exceeded")
	ErrSearchFailed         = errors.New("search execution failed")
	ErrInvalidQuery         = errors.New("invalid query syntax")
)
