package credpool

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

// ErrNoUsableCredential 表示池里没有任何成员现在可以被使用：要么全部被
// 上游拒绝过、正在冷却，要么池子本身是空的。
var ErrNoUsableCredential = errors.New("no usable credential")

// Member 是一个凭据槽位：稳定的 id 和（可选的）它所属的账号或组织。
//
// 它不带适配器，因为游标只回答"该试谁、要不要跳过、消耗记在谁头上"。需要一个
// 具体客户端才能发请求的调用方（比如引擎池）自己把适配器挂在外面，键是这里的 ID。
//
// QuotaGroup 参与正确性判断，不只是备注：同一个组织下的两把 Key 共用一份额度，
// 其中一个被限流或被判额度耗尽，是对另一个成员的证据。QuotaGroup 为空表示范围
// 未知，此时池子退回"有限次尝试"，而不是假设成员之间互不影响。
type Member struct {
	ID         string
	QuotaGroup string
}

// Options 配置游标的固定部分。
type Options struct {
	// MaxAttempts 覆盖 DefaultMaxAttempts；<=0 表示使用默认值。
	MaxAttempts int
	// Memory 是跨池版本共享的记忆；nil 时新建一个只属于这个游标的记忆。
	// 热更新会替换整个池对象，但记忆要留下，否则换配置就把"哪把 Key 坏了"
	// 一起忘掉。
	Memory *Memory
	// Now 是测试用时钟；nil 时使用 time.Now。
	Now func() time.Time
	// RotateOnRateLimit 决定限流（429）要不要换下一把凭据。默认 true，适用于
	// "每把凭据各有额度"的上游；风鸟这类"限流按账号算、同账号多把 Key 共用一份"
	// 的集成要显式关掉：那种情况下换 Key 只是把同一笔账再撞一遍。
	//
	// 关掉只影响"要不要换"，退避照记：这段时间不会再撞它。
	RotateOnRateLimit *bool
}

// Cursor 在固定的一组有序槽位上做选择与记账。它本身是不可变的：更新凭据的方式
// 是构造新游标，正在执行的请求继续用自己拿到的那一版（完整状态快照），不会
// 出现"换 Key 换到一半，认证和计费记录归到另一把 Key"。
type Cursor struct {
	engineName  string
	members     []Member
	memory      *Memory
	maxAttempts int
	now         func() time.Time
	rotateOn429 bool
}

// New 按给定顺序构造游标。顺序即选择顺序，这里不排序、不去重。
func New(engineName string, members []Member, opts Options) (*Cursor, error) {
	name := strings.TrimSpace(engineName)
	if name == "" {
		return nil, errors.New("credpool: engine name is required")
	}
	if len(members) == 0 {
		return nil, fmt.Errorf("credpool: engine %s: at least one member is required", name)
	}
	normalized := make([]Member, 0, len(members))
	seen := make(map[string]bool, len(members))
	for index, member := range members {
		id := strings.TrimSpace(member.ID)
		if id == "" {
			return nil, fmt.Errorf("credpool: engine %s: member %d has no credential id", name, index)
		}
		if seen[id] {
			return nil, fmt.Errorf("credpool: engine %s: duplicate credential id %q", name, id)
		}
		seen[id] = true
		normalized = append(normalized, Member{ID: id, QuotaGroup: strings.TrimSpace(member.QuotaGroup)})
	}
	memory := opts.Memory
	if memory == nil {
		memory = NewMemory(MemoryOptions{})
	}
	maxAttempts := opts.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = DefaultMaxAttempts
	}
	clock := opts.Now
	if clock == nil {
		clock = time.Now
	}
	rotateOn429 := true
	if opts.RotateOnRateLimit != nil {
		rotateOn429 = *opts.RotateOnRateLimit
	}
	return &Cursor{
		engineName:  name,
		members:     normalized,
		memory:      memory,
		maxAttempts: maxAttempts,
		now:         clock,
		rotateOn429: rotateOn429,
	}, nil
}

// EngineName 返回游标所属的引擎名。
func (c *Cursor) EngineName() string { return c.engineName }

// Memory 返回游标共享的记忆，供装配方把它传给下一个游标版本。
func (c *Cursor) Memory() *Memory { return c.memory }

// Members 按配置顺序返回槽位，用于诊断与测试。
func (c *Cursor) Members() []Member {
	return append([]Member(nil), c.members...)
}

// IDs 按配置顺序返回凭据 id。
func (c *Cursor) IDs() []string {
	ids := make([]string, 0, len(c.members))
	for _, member := range c.members {
		ids = append(ids, member.ID)
	}
	return ids
}

// Order 返回本次可以尝试的成员顺序：先最近可用的那个，再按配置顺序补齐，跳过
// 已知失效与冷却中的成员。没被跳过的成员不等于会被尝试——尝试次数另受
// AttemptBudget 限制。
func (c *Cursor) Order() []Member {
	now := c.now()
	order := make([]Member, 0, len(c.members))
	if preferred, ok := c.lookup(c.memory.Preferred(c.engineName)); ok &&
		c.memory.Usable(c.engineName, preferred.ID, preferred.QuotaGroup, now) {
		order = append(order, preferred)
	}
	for _, member := range c.members {
		if len(order) > 0 && order[0].ID == member.ID {
			continue
		}
		if !c.memory.Usable(c.engineName, member.ID, member.QuotaGroup, now) {
			continue
		}
		order = append(order, member)
	}
	return order
}

// Usable 报告一个槽位现在是否允许被使用。
func (c *Cursor) Usable(memberID string) bool {
	member, ok := c.lookup(memberID)
	if !ok {
		return false
	}
	return c.memory.Usable(c.engineName, member.ID, member.QuotaGroup, c.now())
}

// AttemptBudget 返回本次逻辑操作最多还能尝试几个成员：预算和候选数取小。
// 重试与换 Key 共用这一份预算，不各记一份。
func (c *Cursor) AttemptBudget(candidates int) int {
	if candidates > c.maxAttempts {
		return c.maxAttempts
	}
	return candidates
}

// ShouldRotate 决定这次失败之后要不要换下一把凭据：先看这把凭据的失败是否
// 意味着"别人可能行"，再看本集成的限流策略。
//
// 它是轮换语义的唯一出口，池子和轻量集成因此不会各自实现一遍判断，也就不会
// 在某天出现"同一个 429 在两处结论不同"。
func (c *Cursor) ShouldRotate(failed *engine.CredentialError) bool {
	if failed == nil {
		return false
	}
	if failed.Kind == engine.FailureRateLimited && !c.rotateOn429 {
		return false
	}
	return failed.AnotherMemberMayHelp()
}

// MarkSuccess 把这次成功的消耗记在这个槽位上，并让它成为下次的首选。
func (c *Cursor) MarkSuccess(memberID string) {
	c.memory.MarkSuccess(c.engineName, memberID, c.now())
}

// MarkFailure 把一次带凭据结论的失败记在这个槽位上（含额度组）。
func (c *Cursor) MarkFailure(memberID string, failed *engine.CredentialError) {
	member, ok := c.lookup(memberID)
	if !ok {
		return
	}
	c.memory.MarkFailure(c.engineName, member.ID, member.QuotaGroup, failed, c.now())
}

// State 返回一个槽位当下的状态，供诊断。
func (c *Cursor) State(memberID string) State {
	member, ok := c.lookup(memberID)
	if !ok {
		return State{}
	}
	return c.memory.State(c.engineName, member.ID, member.QuotaGroup, c.now())
}

// Exhausted 说明一次逻辑操作为什么没能拿到结果。reason 为空时只报尝试次数；
// 有根据时带上最后一次失败的判定，调用方不必再猜。
func (c *Cursor) Exhausted(tried int, reason string) error {
	if strings.TrimSpace(reason) == "" {
		reason = "no credential succeeded"
	} else {
		reason = fmt.Sprintf("last failure: %s", reason)
	}
	return fmt.Errorf("engine %s: %d of %d credentials tried, none could serve the request (%s)",
		c.engineName, tried, len(c.members), reason)
}

// NoUsableCredential 报告池里现在没有可用凭据，并保留可识别的哨兵错误。
func (c *Cursor) NoUsableCredential() error {
	return fmt.Errorf("engine %s: %w", c.engineName, ErrNoUsableCredential)
}

// FailureReason 把最后一次凭据级失败摊平成一句人话。调用方拿它填 Exhausted，
// 这样"全部冷却"和"全部被上游拒绝"在错误里分得开。
func FailureReason(failed *engine.CredentialError) string {
	if failed == nil {
		return ""
	}
	return failed.Error()
}

func (c *Cursor) lookup(memberID string) (Member, bool) {
	id := strings.TrimSpace(memberID)
	for _, member := range c.members {
		if member.ID == id {
			return member, true
		}
	}
	return Member{}, false
}
