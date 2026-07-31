package engine

import (
	"regexp"
	"strings"
)

const maxLogBodyLen = 200

// tokenPattern matches long hex or base64-like strings that could be
// API keys, tokens, or secrets embedded in response bodies.
var tokenPattern = regexp.MustCompile(`(?i)[0-9a-f]{32,}|[a-z0-9+/=_\-]{40,}`)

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
	if idx := strings.Index(rawURL, "://"); idx > 0 {
		rest := rawURL[idx+3:]
		if atIdx := strings.Index(rest, "@"); atIdx > 0 {
			return rawURL[:idx+3] + "[REDACTED]@" + rest[atIdx+1:]
		}
	}
	return rawURL
}
