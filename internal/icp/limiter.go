package icp

import (
	"context"
	"sync"
	"time"
)

// 上游限流器的默认值。
//
// 为什么默认这么保守：ICP_Query 上游被限流时表现为 200 空列表，调用方拿到响应
// 后无法区分"确实没有备案"与"这次查询根本没执行"；同一份实测材料里，连续快速
// 查询会让上游的验证码接口开始返回 403（docs/GAP_ANALYSIS_20260918.md 第 47–56
// 行）。所以默认串行（并发 1）加固定间隔，宁可慢一点，也不要制造无法解释的空结果。
const (
	// DefaultMaxConcurrent 是默认的同时发往 ICP 上游的请求数。
	DefaultMaxConcurrent = 1
	// DefaultMinInterval 是默认的两次上游请求之间的最小间隔。
	//
	// 它是保守默认值，不是实测出来的安全速率：实测材料只能说清“连续快速查询会让
	// 验证码接口返回 403”，没有给出阈值。宁可慢，也不要制造无法解释的空结果——
	// 需要更快就显式调小 icp.min_interval_ms，并自己承担被限流的风险。
	DefaultMinInterval = 1 * time.Second
	// MaxBackoffInterval 是退避上限：被上游限流后间隔逐步翻倍，最多到这里。
	MaxBackoffInterval = 30 * time.Second
)

// limiter 是同一个客户端共享的上游限流器：并发上限 + 请求最小间隔 + 被限流后的
// 退避。它按客户端维度共享，因此并发的 Search 调用也排在同一个队列里，而不是
// 各自单开一条通往上游的通道。
//
// begin 用"抢占下一个发车时刻"实现最小间隔：持有者在锁内把自己的发车时刻写进
// nextAllowed，后来者看到的就是被推迟过的时刻。这样即使并发上限大于 1，多个持有
// 者也不会在同一瞬间一起发出请求。
type limiter struct {
	slots chan struct{}

	mu           sync.Mutex
	interval     time.Duration
	baseInterval time.Duration
	maxInterval  time.Duration
	nextAllowed  time.Time
}

func newLimiter(maxConcurrent int, minInterval time.Duration) *limiter {
	if maxConcurrent < 1 {
		maxConcurrent = DefaultMaxConcurrent
	}
	if minInterval <= 0 {
		minInterval = DefaultMinInterval
	}
	return &limiter{
		slots:        make(chan struct{}, maxConcurrent),
		interval:     minInterval,
		baseInterval: minInterval,
		maxInterval:  MaxBackoffInterval,
	}
}

// begin 取得一个并发槽，并等到本客户端允许的下一个发车时刻。返回的函数必须在
// 请求结束后调用以释放槽位；等待期间调用方取消或超时会立即返回，且不占用槽位。
func (l *limiter) begin(ctx context.Context) (func(), error) {
	select {
	case l.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	release := func() { <-l.slots }

	if err := l.waitTurn(ctx); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func (l *limiter) waitTurn(ctx context.Context) error {
	for {
		l.mu.Lock()
		now := time.Now()
		wait := l.nextAllowed.Sub(now)
		if wait <= 0 {
			l.nextAllowed = now.Add(l.interval)
			l.mu.Unlock()
			return nil
		}
		l.mu.Unlock()

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// penalize 在收到上游限流后把间隔翻倍（上限 maxInterval），让下一次请求更慢。
func (l *limiter) penalize() {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := l.interval * 2
	if next > l.maxInterval {
		next = l.maxInterval
	}
	l.interval = next
}

// relax 在一次成功请求后把间隔回落一档，最低回到配置的基准值。
func (l *limiter) relax() {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := l.interval / 2
	if next < l.baseInterval {
		next = l.baseInterval
	}
	l.interval = next
}

// intervalNow 返回当前生效的间隔，供测试与排查使用。
func (l *limiter) intervalNow() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.interval
}

// observeUpstream 把一次上游结果反馈给共享限流器：被限流就把间隔翻倍，成功（含
// “成功但零条，未证实”，上游的限流正是长这样）就让间隔回落。
//
// 它只调节节奏，不改变“一种类型失败不影响其他类型”的既有契约：上游限流是对调用方
// 整体的判断，但哪一种类型被跳过、哪一种类型照常返回，不应该取决于 goroutine 的
// 调度顺序。节奏由共享限流器统一控制，结果仍然逐类型如实上报。
func (c *Client) observeUpstream(outcome GroupOutcome) {
	switch outcome {
	case OutcomeRateLimited:
		c.limiter.penalize()
	case OutcomeOK, OutcomeEmptyUnverified:
		c.limiter.relax()
	}
}
