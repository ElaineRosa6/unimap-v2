// Package credpool 让一组有序凭据槽位（下称"池子"）背后的选择、跳过与记账只有
// 一套实现。
//
// 它刻意不认识 engine.EngineAdapter：空间搜索引擎用池子包住适配器，风鸟这类
// 只返回 JSON 的轻量集成直接调同一个游标，两边因此共享同一份轮换语义——
// 只在凭据级失败时换下一把，同额度组的消耗不重复记，全部冷却时明确报
// "当前没有可用凭据"而不是随便挑一把把错误再来一遍。
package credpool

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

const (
	// DefaultMaxAttempts 是一次逻辑操作最多尝试的凭据数。它不是"池子有多大
	// 就试多少"：共享账户的限流用换 Key 是绕不过去的，未知范围的限流也只能
	// 用有限次尝试兜住，不能靠轮换把整池打完。
	DefaultMaxAttempts = 3
	// DefaultCooldown 是限流后跳过该凭据的时长。
	DefaultCooldown = 30 * time.Second
	// DefaultInvalidCooldown 是上游明确拒绝该凭据（401）后跳过的时长。
	DefaultInvalidCooldown = 10 * time.Minute
	// DefaultQuotaCooldown 是确认额度耗尽后跳过的时长。
	DefaultQuotaCooldown = 5 * time.Minute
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

// NewMemory 建一个空记忆。多个池版本共享同一个记忆是正常用法：热更新换的是
// 池对象，"哪把 Key 坏了"这件事要留下来。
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

// Snapshot 是一条仍然生效的冷却记录，带上它记的是谁。它只给诊断用：池子的
// 选择逻辑不读快照，只问 Usable。
type Snapshot struct {
	// MemberID 是被冷却的槽位 id；Group 是被冷却的额度组名。二者互斥：
	// 一条记录要么描述单个槽位，要么描述一整组共用额度。
	MemberID string
	Group    string
	State    State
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
//
// quotaGroup 为空表示这个槽位的消耗范围未知，此时只有它自己进冷却。
func (m *Memory) MarkFailure(engineName, memberID, quotaGroup string, failed *engine.CredentialError, now time.Time) {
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
	m.blocks[memberKey(engineName, memberID)] = block{until: now.Add(ttl), kind: failed.Kind, reason: failed.Message}
	if quotaGroup != "" && (failed.Kind == engine.FailureRateLimited || failed.Kind == engine.FailureQuotaExhausted) {
		// 限流和额度耗尽是同一份额度上的证据，才需要整组跳过；Key 无效说明
		// 的只是这一把 Key，同组其他成员还没被证明有问题。
		m.blocks[groupKey(engineName, quotaGroup)] = block{until: now.Add(ttl), kind: failed.Kind, reason: failed.Message}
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
	return m.stateLocked(engineName, memberID, quotaGroup, now)
}

// Snapshots 返回这个引擎当前仍然生效的全部冷却记录。调用方据此说明"哪个槽位
// 为什么没被用"，而不是把"冷却中"当成"没配置"。
func (m *Memory) Snapshots(engineName string, now time.Time) []Snapshot {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	prefix := engineName + "\x1f"
	snapshots := make([]Snapshot, 0, len(m.blocks))
	for key, entry := range m.blocks {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if !now.Before(entry.until) {
			delete(m.blocks, key)
			continue
		}
		rest := strings.TrimPrefix(key, prefix)
		state := State{Blocked: true, Kind: entry.kind, Reason: entry.reason, RetryAfter: entry.until}
		if group, ok := strings.CutPrefix(rest, "group\x1f"); ok {
			snapshots = append(snapshots, Snapshot{Group: group, State: state})
			continue
		}
		snapshots = append(snapshots, Snapshot{MemberID: rest, State: state})
	}
	sort.Slice(snapshots, func(i, j int) bool {
		if snapshots[i].MemberID != snapshots[j].MemberID {
			return snapshots[i].MemberID < snapshots[j].MemberID
		}
		return snapshots[i].Group < snapshots[j].Group
	})
	return snapshots
}

func (m *Memory) stateLocked(engineName, memberID, quotaGroup string, now time.Time) State {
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
