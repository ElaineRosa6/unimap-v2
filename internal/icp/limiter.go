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
// 查询会让上游的验证码接口开始返回 403（docs/archive/GAP_ANALYSIS_20260918.md 第 47–56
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
	// MaxBackoffInterval 是退避上限的内置默认值：被上游限流后间隔逐步翻倍，
	// 最多到这里。可被 icp.max_backoff_ms 覆盖；比最小间隔还小的配置值会被
	// 抬到最小间隔，见 newLimiter。
	MaxBackoffInterval = 30 * time.Second
	// DefaultMaxPerMinute 是一个滑动窗口内允许发往上游的请求数上限。
	//
	// 最小间隔管的是"两次请求之间有多久"，管不住"一分钟里一共发了多少次"：间隔
	// 1 秒时一分钟能打 60 次。上游的限流表现为无法与"确实没有备案"区分的空结果，
	// 所以这里再加一道与间隔无关的硬上限，默认 20 次/分钟。
	DefaultMaxPerMinute = 20
	// RateWindow 是速率上限的统计窗口。滑动窗口，不是按整分钟对齐的计数器。
	RateWindow = time.Minute
	// rateWindowGuard 让窗口边界严格外推一丁点：没有它，"第 21 次正好落在 60 秒
	// 边界上"会让一个长度 60 秒的闭区间里出现 21 次请求。
	rateWindowGuard = time.Millisecond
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
	// maxPerMinute 与 window 组成滑动窗口上限；window 取默认值，测试可以调小。
	maxPerMinute int
	window       time.Duration
	// departures 是窗口内已经发车过的时刻，按时间升序，最多保留 maxPerMinute 条。
	departures []time.Time
}

func newLimiter(maxConcurrent int, minInterval time.Duration, maxPerMinute int, maxBackoff time.Duration) *limiter {
	if maxConcurrent < 1 {
		maxConcurrent = DefaultMaxConcurrent
	}
	if minInterval <= 0 {
		minInterval = DefaultMinInterval
	}
	if maxPerMinute < 1 {
		maxPerMinute = DefaultMaxPerMinute
	}
	// 0 与没配一样表示"用内置默认值"，不能落到下面那道抬升里：那会让默认的
	// 30 秒天花板变成最小间隔，退避从此不再翻倍。
	if maxBackoff <= 0 {
		maxBackoff = MaxBackoffInterval
	}
	// 退避天花板必须至少等于最小间隔：比它还小的封顶会让"被限流后多等一会"
	// 退化成"照原速继续打"，正好是限流想避免的那件事。
	if maxBackoff < minInterval {
		maxBackoff = minInterval
	}
	return &limiter{
		slots:        make(chan struct{}, maxConcurrent),
		interval:     minInterval,
		baseInterval: minInterval,
		maxInterval:  maxBackoff,
		maxPerMinute: maxPerMinute,
		window:       RateWindow,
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
		// 滑动窗口：窗口内已经排满 maxPerMinute 次时，最早那一趟必须滑出窗口，
		// 这一趟才允许发车。两个下界取较晚的那个，间隔与速率都不会被绕过。
		if len(l.departures) >= l.maxPerMinute {
			if until := l.departures[0].Add(l.window + rateWindowGuard).Sub(now); until > wait {
				wait = until
			}
		}
		if wait <= 0 {
			l.nextAllowed = now.Add(l.interval)
			l.recordDeparture(now)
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

// recordDeparture 记下一次发车，只保留最近 maxPerMinute 条：更早的记录不可能再约束
// 下一次请求，留着只会让内存随运行时间线性增长。调用方必须持有锁。
func (l *limiter) recordDeparture(at time.Time) {
	l.departures = append(l.departures, at)
	if len(l.departures) > l.maxPerMinute {
		l.departures = append(l.departures[:0], l.departures[len(l.departures)-l.maxPerMinute:]...)
	}
}

// departuresInWindow 返回当前窗口内的发车次数，供测试与排查使用。
func (l *limiter) departuresInWindow() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := time.Now().Add(-l.window)
	count := 0
	for _, at := range l.departures {
		if at.After(cutoff) {
			count++
		}
	}
	return count
}

// rateLimitNow 返回生效的速率上限（每分钟请求数），供测试与排查使用。
func (l *limiter) rateLimitNow() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.maxPerMinute
}

// departuresSnapshot 返回账本里保留的发车时刻（最多速率上限那么多条，按时间升序）。
func (l *limiter) departuresSnapshot() []time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]time.Time(nil), l.departures...)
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
