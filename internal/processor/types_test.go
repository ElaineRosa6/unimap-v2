package processor

import (
	"encoding/json"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestReliabilityLevelSerializesAsDocumentedLabel pins the field the Skill and
// MCP surfaces hand to an LLM: it must read "L2", not 2, to match the HTTP API.
func TestReliabilityLevelSerializesAsDocumentedLabel(t *testing.T) {
	for level, label := range map[ReliabilityLevel]string{
		ReliabilityL0: "L0",
		ReliabilityL1: "L1",
		ReliabilityL2: "L2",
		ReliabilityL3: "L3",
	} {
		asset := &ProcessedAsset{
			UnifiedAsset: &model.UnifiedAsset{IP: "192.0.2.10", Port: 443},
			Reliability:  level,
			Sources:      []string{"fofa"},
		}

		encoded, err := json.Marshal(asset)
		require.NoError(t, err)
		assert.Contains(t, string(encoded), `"reliability":"`+label+`"`)

		var decoded ProcessedAsset
		require.NoError(t, json.Unmarshal(encoded, &decoded))
		assert.Equal(t, level, decoded.Reliability)
	}
}

// TestReliabilityLevelAcceptsLegacyNumericSnapshot keeps snapshots written
// before the label form loadable.
func TestReliabilityLevelAcceptsLegacyNumericSnapshot(t *testing.T) {
	var level ReliabilityLevel
	require.NoError(t, json.Unmarshal([]byte(`2`), &level))
	assert.Equal(t, ReliabilityL2, level)

	assert.Error(t, json.Unmarshal([]byte(`"L9"`), &level))
	assert.Error(t, json.Unmarshal([]byte(`5`), &level))
}
