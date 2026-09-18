package pool

import (
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

// Memory 记录每个凭据已经证明了什么，以及哪个凭据最近可用。
//
// 它故意只活在进程内、故意很小：目的只是不再重复使用刚被拒绝的凭据，并记住
// 最近成功的那一个，而不是做调度器。进程重启后什么都不记得，这是诚实的初始
// 状态——这个进程里还没有任何凭据被验证过。
type Memory struct {
	mu        sync.Mutex
	blocks    map[string]block
	preferred map[string]string

	cooldown        time.Duration
	invalidCooldown time.Duration
	quotaCooldown   time.Duration
}

// MemoryOptions 覆盖记忆的冷却时长，零值使用默认值。
type MemoryOptions struct {
	// Cooldown 是限流（rate_limited）后跳过该凭据的时长。
	Cooldown time.Duration
	// InvalidCooldown 是上游明确拒绝该凭据后跳过的时长。它不是永久拉黑：
	// 上游可能改回状态，进程也可能换了一份配置。
	InvalidCooldown time.Duration
	// QuotaCooldown 是确认额度耗尽后跳过的时长。
	QuotaCooldown time.Duration
}

func normalizeMemoryOptions(opts MemoryOptions) MemoryOptions {
	if opts.Cooldown <= 0 {
		opts.Cooldown = DefaultCooldown
	}
	if opts.InvalidCooldown <= 0 {
		opts.InvalidCooldown = DefaultInvalidCooldown
	}
	if opts.QuotaCooldown <= 0 {
		opts.QuotaCooldown = DefaultQuotaCooldown
	}
	return opts
}

func NewMemory(opts MemoryOptions) *Memory {
	opts = normalizeMemoryOptions(opts)
	return &Memory{
		blocks:          make(map[string]block),
		preferred:       make(map[string]string),
		cooldown:        opts.Cooldown,
		invalidCooldown: opts.InvalidCooldown,
		quotaCooldown:   opts.QuotaCooldown,
	}
}

type block struct {
	until  time.Time
	kind   engine.CredentialFailureKind
	reason string
}

// State 是某个凭据当前的可信状态，供测试与诊断读取（比如某个运维接口要说明
// 为什么某个槽位没有被使用）。Blocked 只表示"这个进程现在不想再用它"。
type State struct {
	Blocked    bool
	Kind       engine.CredentialFailureKind
	Reason     string
	RetryAfter time.Time
}

func memberKey(engineName, memberID string) string { return engineName + "\x1f" + memberID }

func groupKey(engineName, group string) string { return engineName + "\x1fgroup\x1f" + group }

// Usable 报告这个成员现在是否还允许被使用。同组的共享额度被限流或耗尽时，整组
// 一起跳过：那是同一份额度，换一把同组织的 Key 只是重复消耗同一笔账。
func (m *Memory) Usable(engineName, memberID, quotaGroup string, now time.Time) bool {
	if m == nil {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, blocked := m.active(memberKey(engineName, memberID), now); blocked {
		return false
	}
	if quotaGroup != "" {
		if _, blocked := m.active(groupKey(engineName, quotaGroup), now); blocked {
			return false
		}
	}
	return true
}

func (m *Memory) active(key string, now time.Time) (block, bool) {
	entry, ok := m.blocks[key]
	if !ok {
		return block{}, false
	}
	if !now.Before(entry.until) {
		delete(m.blocks, key)
		return block{}, false
	}
	return entry, true
}

// MarkFailure 记录一次带凭据结论的失败。只有可以换 Key 的失败会被记下来：
// 权限（403）、上游故障和网络错误说明不了别的 Key 行不行，池子不会因此换人，
// 这里的记忆也就没有意义。
func (m *Memory) MarkFailure(engineName string, member Member, failed *engine.CredentialError, now time.Time) {
	if m == nil || failed == nil {
		return
	}
	var ttl time.Duration
	switch failed.Kind {
	case engine.FailureInvalidCredential:
		ttl = m.invalidCooldown
	case engine.FailureRateLimited:
		ttl = m.cooldown
	case engine.FailureQuotaExhausted:
		ttl = m.quotaCooldown
	default:
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.blocks[memberKey(engineName, member.ID)] = block{until: now.Add(ttl), kind: failed.Kind, reason: failed.Message}
	if member.QuotaGroup != "" && (failed.Kind == engine.FailureRateLimited || failed.Kind == engine.FailureQuotaExhausted) {
		// 限流和额度耗尽是同一份额度上的证据，才需要整组跳过；Key 无效说明
		// 的只是这一把 Key，同组其他成员还没被证明有问题。
		m.blocks[groupKey(engineName, member.QuotaGroup)] = block{until: now.Add(ttl), kind: failed.Kind, reason: failed.Message}
	}
}

// MarkSuccess 清掉这个成员的黑历史，并把它记为当前可用项：下一次请求从它开始，
// 而不是从配置里第一把（可能已知失效的）Key 开始。
func (m *Memory) MarkSuccess(engineName, memberID string, now time.Time) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.blocks, memberKey(engineName, memberID))
	m.preferred[engineName] = memberID
}

// Preferred 返回当前首选成员 id，没有则返回空串。
func (m *Memory) Preferred(engineName string) string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.preferred[engineName]
}

// State 读取某个成员当下的状态，只用于测试与诊断。
func (m *Memory) State(engineName, memberID, quotaGroup string, now time.Time) State {
	if m == nil {
		return State{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry, blocked := m.active(memberKey(engineName, memberID), now); blocked {
		return State{Blocked: true, Kind: entry.kind, Reason: entry.reason, RetryAfter: entry.until}
	}
	if quotaGroup != "" {
		if entry, blocked := m.active(groupKey(engineName, quotaGroup), now); blocked {
			return State{Blocked: true, Kind: entry.kind, Reason: entry.reason, RetryAfter: entry.until}
		}
	}
	return State{}
}
