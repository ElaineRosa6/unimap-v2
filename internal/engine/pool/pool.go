// Package pool 让一台引擎跑在一组有序凭据后面。
//
// 选择、跳过、记账与尝试预算的实现都在 internal/credpool：那是全项目唯一一份
// 轮换语义（风鸟这类不返回资产结果集的轻量集成也用同一份）。本包只做一件事——
// 把 engine.EngineAdapter 挂到那些槽位上，并让池子满足 EngineAdapter 接口，
// 于是查询执行层不需要知道凭据有几个。
package pool

import (
	"context"
	"fmt"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/ElaineRosa6/unimap-v2/internal/credpool"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

// 与 credpool 同名的常量转发，保持既有调用点（含测试）不变。
const (
	// DefaultMaxAttempts 是一次逻辑操作最多尝试的凭据数。
	DefaultMaxAttempts = credpool.DefaultMaxAttempts
	// DefaultCooldown 是限流后跳过该凭据的时长。
	DefaultCooldown = credpool.DefaultCooldown
	// DefaultInvalidCooldown 是上游明确拒绝该凭据后跳过的时长。
	DefaultInvalidCooldown = credpool.DefaultInvalidCooldown
	// DefaultQuotaCooldown 是确认额度耗尽后跳过的时长。
	DefaultQuotaCooldown = credpool.DefaultQuotaCooldown
)

// ErrNoUsableCredential 表示池里没有任何成员现在可以被使用。
var ErrNoUsableCredential = credpool.ErrNoUsableCredential

// Member 是一个凭据槽位：稳定 id、用它建出来的适配器，以及（可选的）它所属的
// 账号或组织。字段刻意和 credpool.Member 同名同义，装配方因此不必认识第二个
// 类型就能写出 "id + 适配器 + 额度组" 这三件事。
type Member struct {
	ID         string
	Adapter    engine.EngineAdapter
	QuotaGroup string
}

// credentialIDSetter 是适配器的可选能力：池子建成员时把槽位 id 告知适配器。
// 只有按槽位记忆上游结论的适配器需要实现它，所以它是可选的，不进
// engine.EngineAdapter 接口——为了一个适配器让所有适配器都写一个空方法不划算。
type credentialIDSetter interface {
	SetCredentialID(string)
}

// Options 配置池子的固定部分。
type Options struct {
	// MaxAttempts 覆盖 DefaultMaxAttempts；<=0 表示使用默认值。
	MaxAttempts int
	// QPS 是这台引擎发往上游的每秒请求上限，<=0 表示不限速。
	//
	// 限速按池子算，不按凭据算：配置里一台引擎一个 qps，而换一把 Key 并不必然
	// 抬高上游对这个来源的整体节奏（有的上游按 IP 限流）。桶容量取 1，所以
	// "qps 次/秒"是硬上限而不是平均值，第一次请求立即放行，之后按间隔排队。
	QPS int
	// Memory 是跨池版本共享的记忆；nil 时新建一个只属于这个池的记忆。
	Memory *Memory
	// Now 是测试用时钟；nil 时使用 time.Now。
	Now func() time.Time
}

// Pool 把多个凭据适配器包成一台引擎。它本身是不可变的：更新凭据的方式是构造
// 新池并注册进 registry，正在执行的请求继续用自己拿到的那一版。
type Pool struct {
	cursor   *credpool.Cursor
	byID     map[string]Member
	members  []Member
	memory   *Memory
	proxyAll []engine.EngineAdapter
	// throttle 为 nil 时表示不限速。rate.Limiter 自身是并发安全的，池子又是
	// 不可变的，所以多个查询同时打这一台引擎时排的是同一个队列。
	throttle *rate.Limiter
}

// New 按给定顺序构造池。顺序即选择顺序，这里不排序、不去重。
func New(engineName string, members []Member, opts Options) (*Pool, error) {
	slots := make([]credpool.Member, 0, len(members))
	byID := make(map[string]Member, len(members))
	adapters := make([]engine.EngineAdapter, 0, len(members))
	normalized := make([]Member, 0, len(members))
	for index, member := range members {
		if member.Adapter == nil {
			return nil, fmt.Errorf("pool: engine %s: credential %d has no adapter", engineName, index)
		}
		id := strings.TrimSpace(member.ID)
		if id == "" {
			return nil, fmt.Errorf("pool: engine %s: member %d has no credential id", engineName, index)
		}
		if _, duplicate := byID[id]; duplicate {
			return nil, fmt.Errorf("pool: engine %s: duplicate credential id %q", engineName, id)
		}
		member.ID = id
		// 有的适配器按槽位记忆上游结论（Censys 的档位探测就是按凭据记的：换一把
		// Starter 档的 Key 必须重新探测）。池子是唯一知道"这个适配器对应哪个槽位"
		// 的地方，所以在这里告诉它，而不是让适配器自己猜一个 id。
		if aware, ok := member.Adapter.(credentialIDSetter); ok {
			aware.SetCredentialID(id)
		}
		slots = append(slots, credpool.Member{ID: id, QuotaGroup: strings.TrimSpace(member.QuotaGroup)})
		normalized = append(normalized, member)
		byID[id] = member
		adapters = append(adapters, member.Adapter)
	}
	cursorOptions := credpool.Options{MaxAttempts: opts.MaxAttempts, Memory: opts.Memory, Now: opts.Now}
	cursor, err := credpool.New(engineName, slots, cursorOptions)
	if err != nil {
		return nil, err
	}
	var throttle *rate.Limiter
	if opts.QPS > 0 {
		throttle = rate.NewLimiter(rate.Limit(opts.QPS), 1)
	}
	return &Pool{
		cursor:   cursor,
		byID:     byID,
		members:  normalized,
		memory:   cursor.Memory(),
		proxyAll: adapters,
		throttle: throttle,
	}, nil
}

// waitTurn 等一个发送配额。不限速时立即返回；等待期间调用方取消或超时也立即
// 返回错误——上游一次都没被调用，凭据没有做出任何判断，所以调用方不该把它当成
// 一次失败去换 Key 或记一笔账。错误信息里点明这是在等限速配额：rate 包原话是
// "would exceed context deadline"，读起来像查询本身超时，其实是还没发出去。
func (p *Pool) waitTurn(ctx context.Context) error {
	if p.throttle == nil {
		return nil
	}
	if err := p.throttle.Wait(ctx); err != nil {
		return fmt.Errorf("engine %s: waiting for the configured qps send quota: %w", p.cursor.EngineName(), err)
	}
	return nil
}

// EngineName 返回池所属的引擎名。
func (p *Pool) EngineName() string { return p.cursor.EngineName() }

// Memory 返回池共享的记忆，供装配方把它传给下一个池版本。
func (p *Pool) Memory() *Memory { return p.memory }

// IDs 按配置顺序返回凭据 id，用于诊断与测试。
func (p *Pool) IDs() []string { return p.cursor.IDs() }

// CredentialStates 报告每把凭据现在的状态：当前是否可用、为什么被跳过、什么时候
// 再给机会。它是"engines / quota 能不能显示每把凭据状态"的落点，也让诊断不必
// 靠日志里的一句"全部失败"去猜是哪一把。
func (p *Pool) CredentialStates() []CredentialState {
	states := make([]CredentialState, 0, len(p.members))
	for _, member := range p.members {
		state := p.cursor.State(member.ID)
		states = append(states, CredentialState{
			Engine:     p.cursor.EngineName(),
			ID:         member.ID,
			QuotaGroup: member.QuotaGroup,
			Usable:     !state.Blocked,
			Blocked:    state.Blocked,
			Kind:       state.Kind,
			Reason:     state.Reason,
			RetryAfter: state.RetryAfter,
		})
	}
	return states
}

// attemptOrder 返回本次可以尝试的成员顺序，按 id 还原成带适配器的成员。
func (p *Pool) attemptOrder() []Member {
	ordered := p.cursor.Order()
	members := make([]Member, 0, len(ordered))
	for _, slot := range ordered {
		if member, ok := p.byID[slot.ID]; ok {
			members = append(members, member)
		}
	}
	return members
}

// usable 复检候选：顺序是循环开始前算的，上一次失败可能刚把整组额度标记成
// 冷却，这类已经不成立的候选不算一次尝试。
func (p *Pool) usable(member Member) bool {
	return p.cursor.Usable(member.ID)
}

// representative 选出代表整个池对外呈现元数据的成员：当前首选、否则第一个可用、
// 否则第一个成员。它只影响 Meta/Capabilities 这类说明性字段。
func (p *Pool) representative() Member {
	if order := p.attemptOrder(); len(order) > 0 {
		return order[0]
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
	for _, adapter := range p.proxyAll {
		adapter.SetProxy(proxyURL)
	}
}

// SetHTTPOptions 把进程级 HTTP 选项下发到所有成员的客户端。池子对外就是一台
// 引擎，装配方只认识注册表，所以这一层必须转发，否则"配了 user_agent"在池子
// 化的引擎上会静默不生效。
func (p *Pool) SetHTTPOptions(opts engine.HTTPOptions) {
	for _, adapter := range p.proxyAll {
		engine.ApplyHTTPOptions(adapter, opts)
	}
}

// Authenticate 依次尝试成员的认证，成功即返回，失败在尝试预算内换下一个成员。
func (p *Pool) Authenticate(ctx context.Context) error {
	order := p.attemptOrder()
	if len(order) == 0 {
		return p.cursor.NoUsableCredential()
	}
	budget := p.cursor.AttemptBudget(len(order))
	var last *engine.CredentialError
	attempts := 0
	for index := 0; index < len(order) && attempts < budget; index++ {
		member := order[index]
		if !p.usable(member) {
			continue
		}
		attempts++
		err := member.Adapter.Authenticate(ctx)
		if err == nil {
			p.cursor.MarkSuccess(member.ID)
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
		failed := engine.ClassifyCredentialFailure(p.cursor.EngineName(), err)
		if failed == nil {
			return err
		}
		// 先记账再决定要不要换：限流这类"换 Key 没用"的失败照样要退避。
		p.cursor.MarkFailure(member.ID, failed)
		if !p.cursor.ShouldRotate(failed) {
			return failed.Attribute(member.ID)
		}
		last = failed.Attribute(member.ID)
	}
	return p.cursor.Exhausted(attempts, credpool.FailureReason(last))
}

// Search 用池里的凭据执行一次查询。
//
// 换 Key 的条件只有一个：错误分类说明这次失败是这把凭据的问题（无效、限流、
// 额度耗尽）。403 权限、5xx 上游故障和网络错误都说明不了别的 Key 行不行，因此
// 不换。一次逻辑操作最多尝试 budget 个成员——重试与换 Key 共用一个预算，而不是
// 每个成员各有一份重试额度。
//
// 每次尝试前先等发送配额（见 Options.QPS）。Authenticate 不排这个队：池里的成员
// 都带着凭据，IsAuthenticated 已经为真，执行层不会走到 Authenticate，给它限速只是
// 给一条到不了的路径添复杂度。
func (p *Pool) Search(ctx context.Context, query string, opts engine.SearchOptions) (*engine.SearchResult, error) {
	order := p.attemptOrder()
	if len(order) == 0 {
		return nil, p.cursor.NoUsableCredential()
	}
	budget := p.cursor.AttemptBudget(len(order))
	var last *engine.CredentialError
	attempts := 0
	for index := 0; index < len(order) && attempts < budget; index++ {
		member := order[index]
		if !p.usable(member) {
			continue
		}
		if err := p.waitTurn(ctx); err != nil {
			return nil, err
		}
		attempts++
		result, err := member.Adapter.Search(ctx, query, opts)
		if err == nil {
			p.cursor.MarkSuccess(member.ID)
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
		failed := engine.ClassifyCredentialFailure(p.cursor.EngineName(), err)
		if failed == nil {
			return nil, err
		}
		p.cursor.MarkFailure(member.ID, failed)
		if !p.cursor.ShouldRotate(failed) {
			return nil, failed.Attribute(member.ID)
		}
		last = failed.Attribute(member.ID)
	}
	return nil, p.cursor.Exhausted(attempts, credpool.FailureReason(last))
}

// GetQuota 汇总可用成员的余额。
//
// 只有全部可用成员的余额都确认已知时才报 BalanceKnown=true：少查一个成员就把
// 已知的那几个之和当成全池余额，等于把"还有别的 Key 没问"说成"余额就这么多"，
// 上游可能正是靠它们把请求做完。任何成员余额未知，整个池就是未知。
func (p *Pool) GetQuota(ctx context.Context) (*engine.QuotaStatus, error) {
	order := p.attemptOrder()
	if len(order) == 0 {
		return nil, p.cursor.NoUsableCredential()
	}
	status := &engine.QuotaStatus{Engine: p.cursor.EngineName(), LastCheckTime: time.Now()}
	problems := make([]string, 0)
	knownSum := 0.0
	knownCount := 0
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
		if quota.BalanceKnown {
			knownSum += quota.APIKeyBalance
			knownCount++
		} else {
			unknown = true
		}
	}
	if knownCount > 0 && !unknown {
		status.BalanceKnown = true
		status.APIKeyBalance = knownSum
	}
	if len(problems) > 0 {
		status.Error = strings.Join(problems, "; ")
	}
	return status, nil
}
