package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// ChannelStatus 是一条认证通道的可观测状态。
//
// 它要回答的是一个用 IsAuthenticated() 回答不了的问题：同一台引擎上"没配这条
// 通道"、"配了且能用"、"配了但登录态已失效"三种处境必须能分开。失效的登录态
// 最危险的表现不是报错，而是持续返回空结果——那会被直接读成"目标没有资产"。
type ChannelStatus struct {
	Source        string `json:"source"`        // api | browser
	Configured    bool   `json:"configured"`    // 配置里有这条通道的凭据
	Authenticated bool   `json:"authenticated"` // 本地判定可用（配置了且未被上游拒绝）
	// SessionExpired 只对 browser 通道有意义：上游明确拒绝过这份登录态
	// （401 或"登录失效/请重新登录"这类业务码），需要重新导出 Cookie。
	SessionExpired bool      `json:"session_expired,omitempty"`
	LastError      string    `json:"last_error,omitempty"`
	CheckedAt      time.Time `json:"checked_at,omitempty"`
	// Fallbacks 是这条回退通道被启用过多少次；LastFallbackReason 是最近一次
	// 触发它的主通道失败原文。它们让"回退真的发生过"可复核。
	Fallbacks          int       `json:"fallbacks,omitempty"`
	LastFallbackAt     time.Time `json:"last_fallback_at,omitempty"`
	LastFallbackReason string    `json:"last_fallback_reason,omitempty"`
}

// ChannelReporter 由同时持有 API 与浏览器两条通道的适配器实现，供健康检查
// 读取通道级状态。健康检查只读这份快照，不发起任何上游调用。
type ChannelReporter interface {
	Channels() []ChannelStatus
}

// FallbackAdapter 让一台引擎在 API 通道失败后改用浏览器登录态通道。
//
// 它和凭据池不是一回事，也不互相替代：
//   - 池子在同一类通道内部轮换成员，回答"换哪把 Key 来问"；
//   - 回退跨的是通道类别，回答"API 这条路走不通时，浏览器登录态还能不能问"。
//
// 典型组合顺序是：先在 API Key 池里挑一把可用的；整池都给出凭据级失败后，才
// 改用浏览器会话。触发条件限于"这次失败证明了凭据或权益不成立"——Key 无效、
// 被限流、余额耗尽、权限不足。上游故障和网络错误不触发回退：那说明服务本身
// 有问题，换通道只会把同一笔失败再花一次。
type FallbackAdapter struct {
	name     string
	primary  EngineAdapter
	fallback EngineAdapter
	now      func() time.Time

	mu                 sync.Mutex
	fallbacks          int
	lastFallbackAt     time.Time
	lastFallbackReason string
	lastPrimaryError   string
	lastFallbackError  string
}

// NewFallbackAdapter 组合两条通道。primary 为空、fallback 为空、两者相同或
// fallback 没有配置时直接返回 primary：包一层不产生回退能力的壳只会把真实
// 状态藏起来。
func NewFallbackAdapter(name string, primary, fallback EngineAdapter) EngineAdapter {
	if primary == nil {
		return fallback
	}
	if fallback == nil || fallback == primary {
		return primary
	}
	if !fallbackConfigured(fallback) {
		return primary
	}
	return &FallbackAdapter{name: name, primary: primary, fallback: fallback, now: time.Now}
}

// fallbackConfigured 判断回退通道是否真的配了凭据。用一个可选接口去问它，
// 而不是靠类型断言到具体适配器：将来新增引擎时只需要实现同一个方法。
func fallbackConfigured(adapter EngineAdapter) bool {
	if adapter == nil {
		return false
	}
	return adapter.IsAuthenticated()
}

// Name 返回引擎名。
func (f *FallbackAdapter) Name() string { return f.name }

func (f *FallbackAdapter) Meta() EngineMeta { return f.primary.Meta() }

func (f *FallbackAdapter) Capabilities() EngineCapabilities { return f.primary.Capabilities() }

// Authenticate 认证主通道。主通道失败但回退通道可用时不报错：这台引擎现在
// 确实还能查询，把"主通道认证失败"当成整机不可用会让回退形同虚设。
func (f *FallbackAdapter) Authenticate(ctx context.Context) error {
	err := f.primary.Authenticate(ctx)
	if err != nil && f.fallback.IsAuthenticated() {
		return nil
	}
	return err
}

// Search 先问主通道；只有在主通道给出凭据级失败、且回退通道配好了凭据时才
// 换通道。回退成功的条目带 Source=browser 与 Degraded/DegradedReason。
func (f *FallbackAdapter) Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	result, err := f.primary.Search(ctx, query, opts)
	if err == nil {
		f.mu.Lock()
		f.lastPrimaryError = ""
		f.mu.Unlock()
		return result, nil
	}
	f.mu.Lock()
	f.lastPrimaryError = err.Error()
	f.mu.Unlock()

	if ctx.Err() != nil || !f.fallback.IsAuthenticated() || !worthChangingChannel(err) {
		return nil, err
	}

	fallbackResult, fallbackErr := f.fallback.Search(ctx, query, opts)
	if fallbackErr != nil || fallbackResult == nil {
		f.mu.Lock()
		f.lastFallbackError = errorText(fallbackErr)
		f.mu.Unlock()
		// 两条通道的原因都要留下：回退失败不能把主通道的失败覆盖掉。
		return nil, fmt.Errorf("%s: %s channel failed (%v); %s channel fallback also failed: %w",
			f.name, SourceAPI, err, SourceBrowser, fallbackErr)
	}

	fallbackResult.Source = SourceBrowser
	fallbackResult.Degraded = true
	fallbackResult.DegradedReason = err.Error()
	f.mu.Lock()
	f.fallbacks++
	f.lastFallbackAt = f.clock().UTC()
	f.lastFallbackReason = err.Error()
	f.lastFallbackError = ""
	f.mu.Unlock()
	return fallbackResult, nil
}

// GetQuota 以主通道为准；只有主通道整体问不出来时才报回退通道的状态，并在
// 两边都失败时保留主通道的错误。
func (f *FallbackAdapter) GetQuota(ctx context.Context) (*QuotaStatus, error) {
	status, err := f.primary.GetQuota(ctx)
	if err == nil || !f.fallback.IsAuthenticated() {
		return status, err
	}
	fallbackStatus, fallbackErr := f.fallback.GetQuota(ctx)
	if fallbackErr != nil {
		return nil, err
	}
	return fallbackStatus, nil
}

// IsAuthenticated 表示这台引擎至少有一条通道能用。
func (f *FallbackAdapter) IsAuthenticated() bool {
	return f.primary.IsAuthenticated() || f.fallback.IsAuthenticated()
}

func (f *FallbackAdapter) SetProxy(proxyURL string) {
	f.primary.SetProxy(proxyURL)
	f.fallback.SetProxy(proxyURL)
}

// Channels 报两条通道各自的状态。primary 自身如果也会报通道（嵌套回退），
// 就沿用它的说法而不是替它编一份。
func (f *FallbackAdapter) Channels() []ChannelStatus {
	f.mu.Lock()
	status := ChannelStatus{
		Source:             SourceBrowser,
		Configured:         true,
		Authenticated:      f.fallback.IsAuthenticated(),
		LastError:          f.lastFallbackError,
		CheckedAt:          f.clock().UTC(),
		Fallbacks:          f.fallbacks,
		LastFallbackAt:     f.lastFallbackAt,
		LastFallbackReason: f.lastFallbackReason,
	}
	primaryError := f.lastPrimaryError
	f.mu.Unlock()

	primary := ChannelStatus{
		Source:        SourceAPI,
		Configured:    true,
		Authenticated: f.primary.IsAuthenticated(),
		LastError:     primaryError,
		CheckedAt:     f.clock().UTC(),
	}
	if reporter, ok := f.primary.(ChannelReporter); ok {
		return append(reporter.Channels(), status)
	}
	if reporter, ok := f.fallback.(ChannelReporter); ok {
		if reported := reporter.Channels(); len(reported) > 0 {
			status.SessionExpired = reported[0].SessionExpired
			if status.LastError == "" {
				status.LastError = reported[0].LastError
			}
		}
	}
	return []ChannelStatus{primary, status}
}

func (f *FallbackAdapter) clock() time.Time {
	if f.now == nil {
		return time.Now()
	}
	return f.now()
}

// worthChangingChannel 判断这次失败是否值得换通道。
//
// 判据不是 HTTP 状态码本身，而是适配器给出的凭据级结论：只有"这把凭据/这份
// 权益不成立"才是另一条通道可能绕开的。取消、超时、上游 5xx、网络错误都不算
// ——它们描述的是这次运行或上游服务，不是凭据。
func worthChangingChannel(err error) bool {
	// 池子里每把 Key 都在冷却时，池子报的是"现在没有可用凭据"。这不是上游
	// 对凭据的判断，而是本地状态，浏览器登录态完全可能还能问。
	if errors.Is(err, ErrNoUsableCredential) {
		return true
	}
	classified := ClassifyCredentialFailure("", err)
	if classified == nil {
		return false
	}
	switch classified.Kind {
	case FailureInvalidCredential, FailureRateLimited, FailureQuotaExhausted, FailureForbidden:
		return true
	default:
		return false
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// sessionState 记录浏览器登录态通道最后一次被上游拒绝的证据。
//
// 仅凭 len(cookies) > 0 只能回答"配没配"，回答不了"还有效吗"；而失效的登录态
// 不会让查询报错，只会让每次查询返回空。把这份证据留下来，才能让健康检查和
// 调用方区分"目标没有资产"和"我们的登录态过期了"。
type sessionState struct {
	mu        sync.Mutex
	expired   bool
	lastError string
	checkedAt time.Time
}

// markSuccess 清掉过期标记：上游刚刚接受过这份登录态。
func (s *sessionState) markSuccess(now time.Time) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expired = false
	s.lastError = ""
	s.checkedAt = now.UTC()
}

// markFailure 只在失败证明登录态本身不成立时记一笔。上游故障、限流、网络错误
// 都不能证明这一点，记进去会把一次抖动变成"需要重新登录"的假警报。
func (s *sessionState) markFailure(err error, now time.Time) {
	if s == nil || err == nil {
		return
	}
	classified := ClassifyCredentialFailure("", err)
	if classified == nil || classified.Kind != FailureInvalidCredential {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expired = true
	s.lastError = err.Error()
	s.checkedAt = now.UTC()
}

func (s *sessionState) expiredNow() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.expired
}

func (s *sessionState) lastErrorText() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastError
}

func (s *sessionState) checkedAtTime() time.Time {
	if s == nil {
		return time.Time{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkedAt
}

// cookieChannelStatus 给只持有浏览器会话一条通道的适配器用。configured 说明
// 配置里有没有 Cookie；state 说明这份 Cookie 有没有被上游拒绝过。
func cookieChannelStatus(configured bool, state *sessionState) []ChannelStatus {
	return []ChannelStatus{{
		Source:         SourceBrowser,
		Configured:     configured,
		Authenticated:  configured && !state.expiredNow(),
		SessionExpired: configured && state.expiredNow(),
		LastError:      state.lastErrorText(),
		CheckedAt:      state.checkedAtTime(),
	}}
}
