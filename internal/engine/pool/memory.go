package pool

import (
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/credpool"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

// 记忆与状态词汇只有一份，在 credpool 里；这里转发类型名，调用方不需要为了
// 读一个冷却状态而认识两个包。
type (
	// Memory 记录每个凭据已经证明了什么，以及哪个凭据最近可用。
	Memory = credpool.Memory
	// MemoryOptions 覆盖记忆的冷却时长，零值使用默认值。
	MemoryOptions = credpool.MemoryOptions
	// State 是某个凭据当前的可信状态，供测试与诊断读取。
	State = credpool.State
	// Snapshot 是一条仍然生效的冷却记录，带上它记的是谁。
	Snapshot = credpool.Snapshot
)

// NewMemory 建一个空记忆。
func NewMemory(opts MemoryOptions) *Memory { return credpool.NewMemory(opts) }

// CredentialState 是"engines / quota 显示每把凭据状态"的数据形状。
type CredentialState struct {
	Engine     string
	ID         string
	QuotaGroup string
	// Usable 表示这个槽位现在可以被尝试；Blocked 是它的反义，单独列出是因为
	// 调用方的判断写法不同（一个是"能不能用"，一个是"为什么不能用"）。
	Usable     bool
	Blocked    bool
	Kind       engine.CredentialFailureKind
	Reason     string
	RetryAfter time.Time
}
