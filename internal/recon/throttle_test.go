package recon

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 节流器不真的等待：sleep 由调用方注入，等待时长因此可以被断言。
func TestThrottlePacesRequestsAndBacksOff(t *testing.T) {
	clock := newFakeClock()
	rhythm := newThrottle(2*time.Second, 30*time.Second, clock.Now, clock.Sleep)

	require.NoError(t, rhythm.Wait(context.Background()))
	assert.Empty(t, clock.sleeps, "第一次请求不等待")

	require.NoError(t, rhythm.Wait(context.Background()))
	require.NoError(t, rhythm.Wait(context.Background()))
	assert.Equal(t, []time.Duration{2 * time.Second, 2 * time.Second}, clock.sleeps)

	// 被上游限流后间隔翻倍；再等一次就是 4 秒。
	rhythm.Penalize()
	require.NoError(t, rhythm.Wait(context.Background()))
	assert.Equal(t, 4*time.Second, clock.sleeps[len(clock.sleeps)-1])

	// 连续被限流不会无限翻倍，封顶在 30 秒。
	for i := 0; i < 6; i++ {
		rhythm.Penalize()
	}
	assert.Equal(t, 30*time.Second, rhythm.Interval())

	// 成功之后回落一档，最低回到基准值。
	rhythm.Relax()
	assert.Equal(t, 15*time.Second, rhythm.Interval())
}

// 调用方取消时立刻返回，不把等待做完。
func TestThrottleHonoursCancellation(t *testing.T) {
	clock := newFakeClock()
	sleep := func(context.Context, time.Duration) error { return context.Canceled }
	rhythm := newThrottle(2*time.Second, 30*time.Second, clock.Now, sleep)

	require.NoError(t, rhythm.Wait(context.Background()))
	require.ErrorIs(t, rhythm.Wait(context.Background()), context.Canceled)
}
