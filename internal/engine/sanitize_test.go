package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestSanitizeBody(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"short plain", "hello world", "hello world"},
		{"long truncated", string(make([]byte, 300)), ""},
		{"hex token masked", "key=abcdef0123456789abcdef0123456789abcdef01", "[REDACTED]"},
		{"base64 token masked", "auth=dGhpcyBpcyBhIHZlcnkgbG9uZyB0b2tlbiB2YWx1ZQ==", "[REDACTED]"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SanitizeBody(tt.input)
			if tt.name == "long truncated" {
				if len(got) > maxLogBodyLen+20 {
					t.Errorf("SanitizeBody() too long: %d", len(got))
				}
				return
			}
			if tt.want != "" && got != tt.want {
				t.Errorf("SanitizeBody(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestSanitizeURL(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"https://user:pass@example.com/api", "https://[REDACTED]@example.com/api"},
		{"https://example.com/api", "https://example.com/api"},
		{"http://token:secret@1.2.3.4:8080", "http://[REDACTED]@1.2.3.4:8080"},
		{"https://example.com/search?api_key=super-secret&query=test", "https://example.com/search?api_key=[REDACTED]&query=test"},
		{"Get \"https://example.com/search?key=super-secret\": timeout", "Get \"https://example.com/search?key=[REDACTED]\": timeout"},
	}
	for _, tt := range tests {
		got := SanitizeURL(tt.input)
		if got != tt.want {
			t.Errorf("SanitizeURL(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestRedactedRequestErrorPreservesChain(t *testing.T) {
	original := fmt.Errorf("Get \"https://example.com?api_key=super-secret\": %w", context.DeadlineExceeded)
	err := RedactedRequestError("engine request failed", original)
	if strings.Contains(err.Error(), "super-secret") {
		t.Fatalf("credential leaked in error: %s", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error chain lost: %v", err)
	}
}
