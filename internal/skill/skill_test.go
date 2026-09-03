package skill_test

import (
	"context"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEngineSkillReturnsTypedAdapterMetadata(t *testing.T) {
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("key", "user@example.test"))

	result, err := skill.NewEngineSkill(registry).Execute(context.Background(), map[string]interface{}{"engine": "fofa"})
	require.NoError(t, err)
	info, ok := result.(map[string]interface{})
	require.True(t, ok)

	assert.Equal(t, "fofa", info["name"])
	assert.Equal(t, engine.EngineTypeBoth, info["type"])
	assert.Equal(t, engine.AuthMethodAPIKey, info["auth_method"])
	assert.NotEmpty(t, info["query_syntax"])
	assert.Equal(t, true, info["enabled"])
	rateLimit, ok := info["rate_limit"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, 5, rateLimit["qps"])
}
