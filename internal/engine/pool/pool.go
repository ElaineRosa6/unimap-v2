// Package pool 让一台引擎跑在一组有序凭据后面。
//
// 池子存在的原因很具体：一把 API Key 同时是单点故障和单笔记账。它被拒绝、被限流
// 或余额为空时，引擎不该整体看起来坏掉。池子**不**做按权重或按余额的智能调度：
// 选择顺序就是配置顺序，跳过已经证明不可用的成员，并记住最近可用的那一个。
package pool

import (
	"context"
	"errors"
	"fmt"
	"strings"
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

// ErrNoUsableCredential 表示池里没有任何成员现在可以被使用：要么全部被
// 上游拒绝过、正在冷却，要么池子本身是空的。
//
// 它就是 engine.ErrNoUsableCredential：定义为别名而不是另起一个，是为了让
// 不认识 pool 包的调用方（例如跨通道回退）也能用 errors.Is 判断这个处境。
var ErrNoUsableCredential = engine.ErrNoUsableCredential

// Member 是一个凭据槽位：稳定 id、用它建出来的适配器，以及（可选的）它所属的
// 账号或组织。
//
// QuotaGroup 参与正确性判断，不只是备注：同一个组织下的两把 Key 共用一份额度，
// 其中一个被限流或被判额度耗尽，是对另一个成员的证据。QuotaGroup 为空表示范围
// 未知，此时池子退回"有限次尝试"，而不是假设成员之间互不影响。
type Member struct {
	ID         string
	Adapter    engine.EngineAdapter
	QuotaGroup string
}

// Options 配置池子的固定部分。
type Options struct {
	// MaxAttempts 覆盖 DefaultMaxAttempts；<=0 表示使用默认值。
	MaxAttempts int
	// Memory 是跨池版本共享的记忆；nil 时新建一个只属于这个池的记忆。
	// 热更新会替换整个池对象，但记忆要留下，否则换配置就把"哪把 Key 坏了"
	// 一起忘掉。
	Memory *Memory
	// Now 是测试用时钟；nil 时使用 time.Now。
	Now func() time.Time
}

// Pool 把多个凭据适配器包成一台引擎。它本身是不可变的：更新凭据的方式是构造
// 新池并注册进 registry，正在执行的请求继续用自己拿到的那一版（完整状态快照），
// 不会出现"换 Key 换到一半，认证和计费记录归到另一把 Key"。
type Pool struct {
	engineName  string
	members     []Member
	byID        map[string]Member
	memory      *Memory
	maxAttempts int
	now         func() time.Time
}

// New 按给定顺序构造池。顺序即选择顺序，这里不排序、不去重。
func New(engineName string, members []Member, opts Options) (*Pool, error) {
	name := strings.TrimSpace(engineName)
	if name == "" {
		return nil, errors.New("pool: engine name is required")
	}
	if len(members) == 0 {
		return nil, fmt.Errorf("pool: engine %s: at least one member is required", name)
	}
	byID := make(map[string]Member, len(members))
	for index, member := range members {
		id := strings.TrimSpace(member.ID)
		if id == "" {
			return nil, fmt.Errorf("pool: engine %s: member %d has no credential id", name, index)
		}
		if member.Adapter == nil {
			return nil, fmt.Errorf("pool: engine %s: credential %s has no adapter", name, id)
		}
		if _, duplicate := byID[id]; duplicate {
			return nil, fmt.Errorf("pool: engine %s: duplicate credential id %q", name, id)
		}
		member.ID = id
		byID[id] = member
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
	return &Pool{
		engineName:  name,
		members:     members,
		byID:        byID,
		memory:      memory,
		maxAttempts: maxAttempts,
		now:         clock,
	}, nil
}

// EngineName 返回池所属的引擎名。
func (p *Pool) EngineName() string { return p.engineName }

// Memory 返回池共享的记忆，供装配方把它传给下一个池版本。
func (p *Pool) Memory() *Memory { return p.memory }

// IDs 按配置顺序返回凭据 id，用于诊断与测试。
func (p *Pool) IDs() []string {
	ids := make([]string, 0, len(p.members))
	for _, member := range p.members {
		ids = append(ids, member.ID)
	}
	return ids
}

// attemptOrder 返回本次可以尝试的成员顺序：先最近可用的那个，再按配置顺序补齐，
// 跳过已知失效与冷却中的成员。
func (p *Pool) attemptOrder(now time.Time) []Member {
	order := make([]Member, 0, len(p.members))
	if preferred, ok := p.byID[p.memory.Preferred(p.engineName)]; ok &&
		p.memory.Usable(p.engineName, preferred.ID, preferred.QuotaGroup, now) {
		order = append(order, preferred)
	}
	for _, member := range p.members {
		if len(order) > 0 && order[0].ID == member.ID {
			continue
		}
		if !p.memory.Usable(p.engineName, member.ID, member.QuotaGroup, now) {
			continue
		}
		order = append(order, member)
	}
	return order
}

func (p *Pool) budget(candidates int) int {
	if candidates > p.maxAttempts {
		return p.maxAttempts
	}
	return candidates
}

// representative 选出代表整个池对外呈现元数据的成员：当前首选、否则第一个可用、
// 否则第一个成员。它只影响 Meta/Capabilities 这类说明性字段。
func (p *Pool) representative() Member {
	now := p.now()
	if preferred, ok := p.byID[p.memory.Preferred(p.engineName)]; ok &&
		p.memory.Usable(p.engineName, preferred.ID, preferred.QuotaGroup, now) {
		return preferred
	}
	for _, member := range p.members {
		if p.memory.Usable(p.engineName, member.ID, member.QuotaGroup, now) {
			return member
		}
	}
	return p.members[0]
}

// Meta 返回代表成员的引擎元数据。
func (p *Pool) Meta() engine.EngineMeta { return p.representative().Adapter.Meta() }

// Capabilities 返回代表成员的能力说明。
func (p *Pool) Capabilities() engine.EngineCapabilities {
	return p.representative().Adapter.Capabilities()
}

// IsAuthenticated 只要还有成员带着可用凭据，这台引擎就算已认证：一把 Key 失效
// 不等于引擎失效。
func (p *Pool) IsAuthenticated() bool {
	for _, member := range p.members {
		if member.Adapter.IsAuthenticated() {
			return true
		}
	}
	return false
}

// SetProxy 把代理应用到所有成员的客户端。空串由各适配器当作无操作。
func (p *Pool) SetProxy(proxyURL string) {
	for _, member := range p.members {
		member.Adapter.SetProxy(proxyURL)
	}
}

// Authenticate 依次尝试成员的认证，成功即返回，失败在尝试预算内换下一个成员。
func (p *Pool) Authenticate(ctx context.Context) error {
	order := p.attemptOrder(p.now())
	if len(order) == 0 {
		return fmt.Errorf("engine %s: %w", p.engineName, ErrNoUsableCredential)
	}
	budget := p.budget(len(order))
	var last *engine.CredentialError
	attempts := 0
	for index := 0; index < len(order) && attempts < budget; index++ {
		member := order[index]
		// 顺序是循环开始前算的；上一次失败可能刚把整组额度标记成冷却，跳过
		// 这类已经不成立的候选，也算不成本次尝试。
		if !p.memory.Usable(p.engineName, member.ID, member.QuotaGroup, p.now()) {
			continue
		}
		attempts++
		err := member.Adapter.Authenticate(ctx)
		if err == nil {
			p.memory.MarkSuccess(p.engineName, member.ID, p.now())
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
		failed := engine.ClassifyCredentialFailure(p.engineName, err)
		if failed == nil {
			return err
		}
		if !failed.AnotherMemberMayHelp() {
			return failed.Attribute(member.ID)
		}
		p.memory.MarkFailure(p.engineName, member, failed, p.now())
		last = failed.Attribute(member.ID)
	}
	return exhaustedError(p.engineName, attempts, len(p.members), last)
}

// Search 用池里的凭据执行一次查询。
//
// 换 Key 的条件只有一个：错误分类说明这次失败是这把凭据的问题（无效、限流、
// 额度耗尽）。403 权限、5xx 上游故障和网络错误都说明不了别的 Key 行不行，因此
// 不换。一次逻辑操作最多尝试 budget 个成员——重试与换 Key 共用一个预算，而不是
// 每个成员各有一份重试额度。
func (p *Pool) Search(ctx context.Context, query string, opts engine.SearchOptions) (*engine.SearchResult, error) {
	order := p.attemptOrder(p.now())
	if len(order) == 0 {
		return nil, fmt.Errorf("engine %s: %w", p.engineName, ErrNoUsableCredential)
	}
	budget := p.budget(len(order))
	var last *engine.CredentialError
	attempts := 0
	for index := 0; index < len(order) && attempts < budget; index++ {
		member := order[index]
		if !p.memory.Usable(p.engineName, member.ID, member.QuotaGroup, p.now()) {
			continue
		}
		attempts++
		result, err := member.Adapter.Search(ctx, query, opts)
		if err == nil {
			p.memory.MarkSuccess(p.engineName, member.ID, p.now())
			if result != nil {
				// 这次消耗与这批结果属于这一把凭据；记录下来，换 Key 的
				// 过程不会把它算到别人头上。
				result.CredentialID = member.ID
			}
			return result, nil
		}
		if ctx.Err() != nil {
			// 运行被取消或超时：上游没有对凭据做出任何判断，不换 Key。
			return nil, err
		}
		failed := engine.ClassifyCredentialFailure(p.engineName, err)
		if failed == nil {
			return nil, err
		}
		if !failed.AnotherMemberMayHelp() {
			return nil, failed.Attribute(member.ID)
		}
		p.memory.MarkFailure(p.engineName, member, failed, p.now())
		last = failed.Attribute(member.ID)
	}
	return nil, exhaustedError(p.engineName, attempts, len(p.members), last)
}

// GetQuota 汇总可用成员的余额。
//
// 只有全部可用成员的余额都确认已知时才报 BalanceKnown=true：少查一个成员就把
// 已知的那几个之和当成全池余额，等于把"还有别的 Key 没问"说成"余额就这么多"，
// 上游可能正是靠它们把请求做完。任何成员余额未知，整个池就是未知。
func (p *Pool) GetQuota(ctx context.Context) (*engine.QuotaStatus, error) {
	now := p.now()
	order := p.attemptOrder(now)
	if len(order) == 0 {
		return nil, fmt.Errorf("engine %s: %w", p.engineName, ErrNoUsableCredential)
	}
	status := &engine.QuotaStatus{Engine: p.engineName, LastCheckTime: now}
	problems := make([]string, 0)
	knownSum := 0.0
	knownCount := 0
	browserLogged := 0
	unknown := false
	for _, member := range order {
		quota, err := member.Adapter.GetQuota(ctx)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", member.ID, err))
			unknown = true
			continue
		}
		if quota == nil {
			problems = append(problems, member.ID+": engine returned nil quota status")
			unknown = true
			continue
		}
		if quota.HasAPIKey {
			status.HasAPIKey = true
		}
		if quota.IsBrowserLogged {
			browserLogged++
		}
		if quota.BalanceKnown {
			knownSum += quota.APIKeyBalance
			knownCount++
		} else {
			unknown = true
		}
	}
	status.IsBrowserLogged = browserLogged == len(order)
	if knownCount > 0 && !unknown {
		status.BalanceKnown = true
		status.APIKeyBalance = knownSum
	}
	if len(problems) > 0 {
		status.Error = strings.Join(problems, "; ")
	}
	return status, nil
}

func exhaustedError(engineName string, tried, total int, last *engine.CredentialError) error {
	reason := "no credential succeeded"
	if last != nil {
		reason = fmt.Sprintf("last failure: %v", last)
	}
	message := fmt.Sprintf("engine %s: %d of %d credentials tried, none could serve the request (%s)",
		engineName, tried, total, reason)
	if last == nil {
		return errors.New(message)
	}
	// 包住最后一次失败：调用方需要能接着判断这次失败是哪一类凭据问题，
	// 否则"全部试完"会退化成一个没有原因的字符串。
	return fmt.Errorf("%s: %w", message, last)
}
