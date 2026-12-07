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

// blockedModeExecutor 造一台挂在"放行开关"上的执行器：查询不放行就一直停在引擎里，
// 于是整轮超时是唯一能让它收场的东西。
func blockedModeExecutor(t *testing.T, mode executor.QueryMode) (*executor.Executor, []executor.EngineQuery, chan struct{}) {
	t.Helper()
	counter := &flightCounter{}
	release := make(chan struct{})
	registry := engine.NewEngineRegistry()
	registry.Register("stub", blockingStubAdapter{counter: counter, release: release})
	return executor.NewExecutor(registry, processor.NewResultProcessor()),
		[]executor.EngineQuery{{Engine: "stub", Query: "app=nginx"}}, release
}

// runModeQuery 按指定模式跑一次查询，返回执行结果通道。
func runModeQuery(t *testing.T, e *executor.Executor, ctx context.Context, mode executor.QueryMode, queries []executor.EngineQuery) <-chan *executor.ExecuteResponse {
	t.Helper()
	done := make(chan *executor.ExecuteResponse, 1)
	go func() {
		defer close(done)
		resp, _ := e.Execute(ctx, &executor.ExecuteRequest{
			Queries:   queries,
			Mode:      mode,
			MaxAssets: 10,
		})
		done <- resp
	}()
	return done
}

// TestConfiguredModeTimeoutEndsTheRun 证明 system.mode_timeouts 真的管到了执行器：
// 覆盖成 50 毫秒之后，一台永远不放行的引擎必须在 50 毫秒左右收场，报 timed_out
// 而不是挂到进程结束。
func TestConfiguredModeTimeoutEndsTheRun(t *testing.T) {
	// Arrange
	e, queries, release := blockedModeExecutor(t, executor.ModePassive)
	defer close(release)
	e.SetModeTimeouts(map[executor.QueryMode]time.Duration{executor.ModePassive: 50 * time.Millisecond})

	// Act
	start := time.Now()
	done := runModeQuery(t, e, context.Background(), executor.ModePassive, queries)
	var resp *executor.ExecuteResponse
	select {
	case resp = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("查询没有在覆盖后的 50 毫秒超时内收场，mode_timeouts 没有生效")
	}
	elapsed := time.Since(start)

	// Assert
	require.NotNil(t, resp)
	assert.Equal(t, executor.OutcomeTimedOut, resp.Outcome)
	assert.Less(t, elapsed, 2*time.Second, "实际用了 %v", elapsed)
	assert.Empty(t, resp.Assets, "超时前没有任何引擎回答，不该凭空多出资产")
}

// TestModeTimeoutOverrideLeavesOtherModesAlone 守住"只覆盖了一种模式"的边界：
// 给 stealth 配了超时不改 passive 的内置默认。少了这一条，四模式共享一份可变状态，
// 调一个模式会顺带改掉另外三种。
func TestModeTimeoutOverrideLeavesOtherModesAlone(t *testing.T) {
	// Arrange
	e, queries, release := blockedModeExecutor(t, executor.ModePassive)
	e.SetModeTimeouts(map[executor.QueryMode]time.Duration{executor.ModeStealth: 10 * time.Millisecond})

	// Act：passive 用内置默认 60 秒，所以 200 毫秒后放行应当正常完成。
	done := runModeQuery(t, e, context.Background(), executor.ModePassive, queries)
	time.Sleep(200 * time.Millisecond)
	close(release)

	// Assert
	select {
	case resp := <-done:
		require.NotNil(t, resp)
		assert.Equal(t, executor.OutcomeSucceeded, resp.Outcome)
	case <-time.After(5 * time.Second):
		t.Fatal("passive 查询没有完成：给 stealth 配的超时不该影响 passive")
	}
}

// TestModeTimeoutsIgnoreZeroAndEmptyValues 说明零值的含义：0 与空表都表示"用内置
// 默认"，不是"立刻超时"。配置层 0 表示用默认值，执行器必须同一条规则，否则
// 只想调一种模式的人会让另外三种瞬间超时。
func TestModeTimeoutsIgnoreZeroAndEmptyValues(t *testing.T) {
	// Arrange
	e, queries, release := blockedModeExecutor(t, executor.ModePassive)
	e.SetModeTimeouts(map[executor.QueryMode]time.Duration{executor.ModePassive: 0})
	e.SetModeTimeouts(nil)

	// Act：两次都清回默认，passive 的内置 60 秒足够这次 200 毫秒的查询跑完。
	done := runModeQuery(t, e, context.Background(), executor.ModePassive, queries)
	time.Sleep(200 * time.Millisecond)
	close(release)

	// Assert
	select {
	case resp := <-done:
		require.NotNil(t, resp)
		assert.Equal(t, executor.OutcomeSucceeded, resp.Outcome)
	case <-time.After(5 * time.Second):
		t.Fatal("零值与空表应当回落内置默认，查询却没能完成")
	}
}
