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

func TestValidateExternalURL(t *testing.T) {
	tests := []struct {
		url     string
		wantErr bool
	}{
		{"https://1.1.1.1:443", false},
		{"http://example.com:8080/path", false},
		{"https://93.184.216.34", false},
		{"http://127.0.0.1:8080", true},   // loopback
		{"http://10.0.0.1:80", true},      // private
		{"http://192.168.1.1:80", true},   // private
		{"http://172.16.0.1:80", true},    // private
		{"http://localhost:8080", true},   // localhost
		{"http://[::1]:8080", true},       // IPv6 loopback
		{"http://0.0.0.0:80", true},       // unspecified
		{"http://169.254.1.1:80", true},   // link-local
		{"ftp://example.com", true},       // bad scheme
		{"", true},                        // empty
		{"http://myhost.local/api", true}, // .local
		{"http://db.internal:5432", true}, // .internal
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			err := ValidateExternalURL(tt.url)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateExternalURL(%q) error = %v, wantErr %v", tt.url, err, tt.wantErr)
			}
		})
	}
}

func TestNormalizeAssetURL(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"https://1.1.1.1:443", "https://1.1.1.1:443"},
		{"http://127.0.0.1:8080", ""}, // filtered
		{"http://10.0.0.1", ""},       // filtered
		{"", ""},                      // empty
		{"not-a-url", ""},             // invalid
	}
	for _, tt := range tests {
		got := NormalizeAssetURL(tt.input)
		if got != tt.want {
			t.Errorf("NormalizeAssetURL(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}
