package runtime

import (
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildEngineRegistryPreservesEnabledAndAuthSelection(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.APIKey = "fofa-key"
	cfg.Engines.Fofa.Email = "user@example.test"
	cfg.Engines.Fofa.BaseURL = "https://fofa.example.test"
	cfg.Engines.Hunter.Enabled = true
	cfg.Engines.Hunter.Cookies = []config.Cookie{{Name: "sid", Value: "cookie", Domain: ".example.test"}}
	cfg.Engines.Quake.Enabled = false
	cfg.Engines.Zoomeye.Enabled = false
	cfg.Engines.Shodan.Enabled = false

	registry := BuildEngineRegistry(cfg)
	assert.Equal(t, []string{"fofa", "hunter"}, registry.ListAdapters())

	fofa, err := registry.GetAdapter("fofa")
	require.NoError(t, err)
	assert.True(t, fofa.IsAuthenticated())
	assert.Equal(t, engine.AuthMethodAPIKey, fofa.Meta().AuthMethod)

	hunter, err := registry.GetAdapter("hunter")
	require.NoError(t, err)
	assert.True(t, hunter.IsAuthenticated())
	assert.Equal(t, engine.AuthMethodCookie, hunter.Meta().AuthMethod)
}

func TestConfiguredProxyURLHonorsEnabledGlobalProxy(t *testing.T) {
	cfg := &config.Config{}
	cfg.Proxy.HTTP = "http://proxy.example.test:8080"
	assert.Empty(t, ConfiguredProxyURL(cfg), "disabled proxy must not affect runtime construction")

	cfg.Proxy.Enabled = true
	assert.Equal(t, "http://proxy.example.test:8080", ConfiguredProxyURL(cfg))
	cfg.Proxy.HTTP = ""
	cfg.Proxy.SOCKS5 = "socks5://proxy.example.test:1080"
	assert.Equal(t, "socks5://proxy.example.test:1080", ConfiguredProxyURL(cfg))
}
