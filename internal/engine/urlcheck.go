package engine

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// ValidateExternalURL checks that a URL returned by a search engine points to
// an external (non-private, non-loopback) address. This prevents SSRF when
// engine results are later used for HTTP probing or screenshots.
func ValidateExternalURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("unsupported scheme: %s", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("empty host")
	}

	// Block obvious internal hostnames
	lower := strings.ToLower(host)
	if lower == "localhost" || strings.HasSuffix(lower, ".local") || strings.HasSuffix(lower, ".internal") {
		return fmt.Errorf("internal hostname not allowed: %s", host)
	}

	// Check if it's an IP address in private/loopback/link-local range
	ip := net.ParseIP(host)
	if ip != nil {
		if ip.IsLoopback() {
			return fmt.Errorf("loopback address not allowed: %s", host)
		}
		if ip.IsPrivate() {
			return fmt.Errorf("private address not allowed: %s", host)
		}
		if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			return fmt.Errorf("link-local address not allowed: %s", host)
		}
		if ip.IsUnspecified() {
			return fmt.Errorf("unspecified address not allowed: %s", host)
		}
	}

	return nil
}

// NormalizeAssetURL validates and normalizes a URL from engine results.
// Returns empty string if the URL is invalid or points to an internal address.
func NormalizeAssetURL(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	if err := ValidateExternalURL(rawURL); err != nil {
		return ""
	}
	u, _ := url.Parse(strings.TrimSpace(rawURL))
	return u.String()
}
