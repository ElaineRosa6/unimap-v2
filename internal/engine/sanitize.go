package engine

import (
	"fmt"
	"regexp"
	"strings"
)

const maxLogBodyLen = 200

// tokenPattern matches long hex or base64-like strings that could be
// API keys, tokens, or secrets embedded in response bodies.
var tokenPattern = regexp.MustCompile(`(?i)[0-9a-f]{32,}|[a-z0-9+/=_\-]{40,}`)

// secretQueryPattern matches credentials carried in URL query parameters. HTTP
// client errors commonly include the complete request URL, so sanitizing only
// response bodies is insufficient.
var secretQueryPattern = regexp.MustCompile(`(?i)([?&](?:api[_-]?key|key|token|secret|access_token)=)[^&\s"]+`)

// SanitizeBody truncates a response body for safe logging and masks any
// substring that looks like a token or secret. Use this whenever an HTTP
// response body must appear in a log line or error message.
func SanitizeBody(body string) string {
	if len(body) > maxLogBodyLen {
		body = body[:maxLogBodyLen] + "...(truncated)"
	}
	return tokenPattern.ReplaceAllString(body, "[REDACTED]")
}

// SanitizeURL masks credentials embedded in URLs (e.g., user:pass@host).
func SanitizeURL(rawURL string) string {
	rawURL = secretQueryPattern.ReplaceAllString(rawURL, `${1}[REDACTED]`)
	if idx := strings.Index(rawURL, "://"); idx > 0 {
		rest := rawURL[idx+3:]
		if atIdx := strings.Index(rest, "@"); atIdx > 0 {
			return rawURL[:idx+3] + "[REDACTED]@" + rest[atIdx+1:]
		}
	}
	return rawURL
}

type redactedError struct {
	err error
}

func (e *redactedError) Error() string {
	return SanitizeURL(e.err.Error())
}

func (e *redactedError) Unwrap() error {
	return e.err
}

// RedactError preserves the original error chain while masking credentials in
// request URLs included by net/http and Resty.
func RedactError(err error) error {
	if err == nil {
		return nil
	}
	return &redactedError{err: err}
}

// RedactedRequestError adds operation context without exposing request
// credentials and still supports errors.Is/errors.As through Unwrap.
func RedactedRequestError(operation string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", operation, RedactError(err))
}
