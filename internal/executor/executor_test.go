package executor_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
)

// newTestExecutor builds an Executor backed by an empty engine registry.
// This is sufficient for exercising error paths, which never reach a real
// engine adapter.
func newTestExecutor() *executor.Executor {
	registry := engine.NewEngineRegistry()
	proc := processor.NewResultProcessor()
	return executor.NewExecutor(registry, proc)
}

func TestExecute_EmptyQueries(t *testing.T) {
	e := newTestExecutor()

	resp, err := e.Execute(context.Background(), &executor.ExecuteRequest{
		Queries: nil,
		Mode:    executor.ModePassive,
	})

	assert.Error(t, err)
	assert.Nil(t, resp)
	assert.Contains(t, err.Error(), "at least one query")
}

func TestExecute_InvalidEngine(t *testing.T) {
	e := newTestExecutor()

	// Passive mode avoids port verification / annotation so the only thing
	// that happens is the failed adapter lookup for the unknown engine.
	resp, err := e.Execute(context.Background(), &executor.ExecuteRequest{
		Queries: []executor.EngineQuery{
			{Engine: "does-not-exist", Query: "app=nginx"},
		},
		Mode:      executor.ModePassive,
		MaxAssets: 10,
	})

	// The call itself succeeds; the per-engine failure is reported in-band.
	require.NoError(t, err)
	require.NotNil(t, resp)

	assert.Empty(t, resp.Assets, "no assets should be returned for an unknown engine")
	assert.NotEmpty(t, resp.Errors, "expected an error entry for the unknown engine")
	assert.Contains(t, resp.Errors[0], "does-not-exist")

	// Engine stats should record the failed engine with an error string.
	require.Contains(t, resp.EngineStats, "does-not-exist")
	assert.NotEmpty(t, resp.EngineStats["does-not-exist"].Error)
	assert.Equal(t, 0, resp.EngineStats["does-not-exist"].TotalAssets)
}

func TestGetModeConfig(t *testing.T) {
	tests := []struct {
		name           string
		mode           executor.QueryMode
		verifyPorts    bool
		verifyStrategy string
		annotate       bool
		crossVerify    bool
		usePDTools     bool
		timeout        time.Duration
	}{
		{
			name:           "passive",
			mode:           executor.ModePassive,
			verifyPorts:    false,
			verifyStrategy: "",
			annotate:       false,
			crossVerify:    false,
			usePDTools:     false,
			timeout:        60 * time.Second,
		},
		{
			name:           "active",
			mode:           executor.ModeActive,
			verifyPorts:    true,
			verifyStrategy: "quick",
			annotate:       true,
			crossVerify:    true,
			usePDTools:     false,
			timeout:        120 * time.Second,
		},
		{
			name:           "aggressive",
			mode:           executor.ModeAggressive,
			verifyPorts:    true,
			verifyStrategy: "full",
			annotate:       true,
			crossVerify:    true,
			usePDTools:     true,
			timeout:        300 * time.Second,
		},
		{
			name:           "stealth",
			mode:           executor.ModeStealth,
			verifyPorts:    false,
			verifyStrategy: "",
			annotate:       false,
			crossVerify:    false,
			usePDTools:     false,
			timeout:        30 * time.Second,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := executor.GetModeConfig(tc.mode)

			assert.Equal(t, tc.verifyPorts, cfg.VerifyPorts, "VerifyPorts")
			assert.Equal(t, tc.verifyStrategy, cfg.VerifyStrategy, "VerifyStrategy")
			assert.Equal(t, tc.annotate, cfg.Annotate, "Annotate")
			assert.Equal(t, tc.crossVerify, cfg.CrossVerify, "CrossVerify")
			assert.Equal(t, tc.usePDTools, cfg.UsePDTools, "UsePDTools")
			assert.Equal(t, tc.timeout, cfg.Timeout, "Timeout")
			assert.NotEmpty(t, cfg.Description, "Description should be set")
		})
	}

	// An unknown mode falls back to the passive configuration.
	unknown := executor.GetModeConfig(executor.QueryMode("bogus"))
	assert.Equal(t, executor.GetModeConfig(executor.ModePassive), unknown)
}

func TestModeAliases(t *testing.T) {
	assert.Equal(t, executor.ModeActive, executor.ModeComprehensive,
		"ModeComprehensive should alias ModeActive")
	assert.Equal(t, executor.ModeStealth, executor.ModeSelective,
		"ModeSelective should alias ModeStealth")

	// Aliases must resolve to the same configuration as their canonical mode.
	assert.Equal(t, executor.GetModeConfig(executor.ModeActive), executor.GetModeConfig(executor.ModeComprehensive))
	assert.Equal(t, executor.GetModeConfig(executor.ModeStealth), executor.GetModeConfig(executor.ModeSelective))
}
