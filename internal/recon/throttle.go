package recon

import (
	"context"
	"time"
)

// throttle 是 ICP 阶段的节流与退避。internal/icp 客户端自己也有一个共享限流器
// （默认并发 1、最小间隔 1 秒），这里再叠一层是因为决议 §6 给实体扩展定的起步
// 间隔是"至少 2 秒"、且"遇限流继续退避"：口径按运行来定，不能靠改全局客户端
// 去影响别的调用方。
//
// 两个动作分开记：Wait 只负责按当前间隔排班，Penalize/Relax 只在拿到上游结局后
// 调整间隔。测试因此可以在不真的等 2 秒的前提下验证"第二次请求排到了后面"和
// "被限流后间隔翻倍"。
type throttle struct {
	base      time.Duration
	ceiling   time.Duration
	interval  time.Duration
	nextAt    time.Time
	sleep     func(ctx context.Context, d time.Duration) error
	now       func() time.Time
	waited    []time.Duration
	penalties int
}

// newThrottle 建一个节流器。base 小于等于 0 时用默认值；sleep 为 nil 时用
// 真实的 time.Timer 等待。
func newThrottle(base, ceiling time.Duration, now func() time.Time, sleep func(context.Context, time.Duration) error) *throttle {
	if now == nil {
		now = time.Now
	}
	if sleep == nil {
		sleep = sleepContext
	}
	if base <= 0 {
		base = defaultThrottleInterval
	}
	if ceiling < base {
		ceiling = base
	}
	return &throttle{base: base, ceiling: ceiling, interval: base, sleep: sleep, now: now}
}

// defaultThrottleInterval 是调用方没给间隔时的兜底值，与决议 §6 的起步值一致。
const defaultThrottleInterval = 2 * time.Second

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Wait 等到本运行允许的下一次发车时刻。第一次调用不等待。
func (t *throttle) Wait(ctx context.Context) error {
	if t == nil {
		return nil
	}
	now := t.now()
	wait := t.nextAt.Sub(now)
	if wait <= 0 {
		t.nextAt = now.Add(t.interval)
		return nil
	}
	if err := t.sleep(ctx, wait); err != nil {
		return err
	}
	t.waited = append(t.waited, wait)
	t.nextAt = t.now().Add(t.interval)
	return nil
}

// Penalize 在上游限流后把间隔翻倍，最多到 ceiling。不再继续翻倍之后，节奏由
// 调用方决定"继续等"还是"停下"——这里只保证不会越打越快。
func (t *throttle) Penalize() {
	if t == nil {
		return
	}
	t.penalties++
	next := t.interval * 2
	if t.ceiling > 0 && next > t.ceiling {
		next = t.ceiling
	}
	t.interval = next
	// 上游刚说过"太快了"，那就把已经排好的下一次也往后推：只在再下一次生效等于
	// 又打了一次上游。
	if now := t.now(); t.nextAt.Before(now.Add(next)) {
		t.nextAt = now.Add(next)
	}
}

// Relax 在一次成功请求后把间隔回落一档，最低回到基准值。
func (t *throttle) Relax() {
	if t == nil {
		return
	}
	next := t.interval / 2
	if next < t.base {
		next = t.base
	}
	t.interval = next
}

// Interval 返回当前生效的间隔。
func (t *throttle) Interval() time.Duration {
	if t == nil {
		return 0
	}
	return t.interval
}

// Waits 返回已经发生过的等待时长，供证据与测试查看。
func (t *throttle) Waits() []time.Duration {
	if t == nil {
		return nil
	}
	return append([]time.Duration(nil), t.waited...)
}
