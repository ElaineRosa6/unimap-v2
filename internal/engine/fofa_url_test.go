package engine

import "testing"

func TestExtractPortFromURL(t *testing.T) {
	if got := extractPortFromURL("https://example.test:8443/path"); got != 8443 {
		t.Fatalf("expected 8443, got %d", got)
	}
	if got := extractPortFromURL("https://example.test/path"); got != 0 {
		t.Fatalf("expected no explicit port, got %d", got)
	}
}
