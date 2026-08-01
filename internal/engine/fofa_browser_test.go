package engine

import (
	"context"
	"net/url"
	"testing"
)

func TestFofaBrowserCookieAuthentication(t *testing.T) {
	adapter := NewFofaAdapterWithBrowserCookies([]CookieConfig{{Name: "fofa_token", Value: "secret", Domain: ".fofa.info"}})
	if adapter.GetAuthMode() != AuthModeBrowser {
		t.Fatalf("expected browser auth mode, got %s", adapter.GetAuthMode())
	}
	if err := adapter.Authenticate(context.Background()); err != nil {
		t.Fatalf("authenticate browser cookies: %v", err)
	}
	requestURL, _ := url.Parse("https://fofa.info/api/v1/search/all")
	cookies := adapter.client.GetClient().Jar.Cookies(requestURL)
	if len(cookies) != 1 || cookies[0].Name != "fofa_token" || cookies[0].Value != "secret" {
		t.Fatalf("browser cookies are not attached to FOFA requests: %+v", cookies)
	}
}

func TestFofaBrowserAuthenticationRequiresCookies(t *testing.T) {
	adapter := NewFofaAdapterWithBrowserCookies(nil)
	if err := adapter.Authenticate(context.Background()); err == nil {
		t.Fatal("expected browser authentication without cookies to fail")
	}
}

func TestExtractPortFromURL(t *testing.T) {
	if got := extractPortFromURL("https://example.test:8443/path"); got != 8443 {
		t.Fatalf("expected 8443, got %d", got)
	}
	if got := extractPortFromURL("https://example.test/path"); got != 0 {
		t.Fatalf("expected no explicit port, got %d", got)
	}
}
