package credentials

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/engine/pool"
)

// Config 汇总 Manager 装配所需的信息。
type Config struct {
	ProxyURL string
	// HTTPOptions 是 system.user_agent / system.retry_attempts 下发给引擎的
	// 那份选项。池成员在这里重建，所以要在这里补装一次，否则轮换凭据之后的
	// 引擎会换回默认 UA。
	HTTPOptions engine.HTTPOptions
	// EngineHTTPOptions 是每台引擎自己的 HTTP 选项（当前是 timeout），按引擎名
	// 索引。它与上面那份进程级选项分开：超时是每引擎一个值，重建池成员时要按
	// 这台引擎的名字取，取不到就保留适配器内置的默认超时。
	EngineHTTPOptions map[string]engine.HTTPOptions
	// EngineQPS 是每台引擎发往上游的每秒请求上限，按引擎名索引。取不到或 <=0
	// 表示这台引擎不限速。
	EngineQPS map[string]int
	// MaxAttempts 是一次逻辑操作最多尝试的凭据数，与 space 引擎池共用
	// system.credential_pool.max_attempts。<=0 用内置默认值。
	MaxAttempts int
	// MemoryOptions 是新建一份凭据记忆时用的冷却时长。已经注册过池的引擎沿用
	// 池上那份记忆（runtime 装配时按同一份配置建的）；只有注册表里还没有池时才
	// 在这里新建——那时也必须用配置值，退回内置默认等于这个旋钮时灵时不灵。
	MemoryOptions pool.MemoryOptions
	BaseURLs      map[string]string
	// BaseRecords 是配置文件给出的有序槽位（含 legacy 槽位）。加密存储里的同 id
	// 记录覆盖对应槽位，存储里多出来的槽位追加在后面。两边因此可以同时作用：
	// 旧接口只替换自己那个槽位，不会把配置里的其他成员挤掉。
	BaseRecords map[string][]Record
}

// Manager 把加密存储里的槽位合并到配置文件给出的槽位上，并把结果注册成池。
//
// 它管的只有"覆盖槽位"：存储里存的不是全量凭据副本，而是运行期改过的那几个
// 槽位。这样一个引擎的成员列表可以同时来自配置文件（有序、声明式）和接口调用
// （即时生效），谁也没被另一个悄悄顶掉。
type Manager struct {
	store       *Store
	registry    *engine.EngineRegistry
	proxyURL    string
	httpOptions engine.HTTPOptions
	// engineOptions 与 engineQPS 按引擎名存这一台引擎自己的 HTTP 选项与速率上限。
	// 键在建 Manager 时统一小写，查询处不再做大小写判断。
	engineOptions map[string]engine.HTTPOptions
	engineQPS     map[string]int
	maxAttempts   int
	memoryOptions pool.MemoryOptions
	baseURLs      map[string]string
	base          map[string][]Record

	mu        sync.Mutex
	overrides map[string][]Record
	memories  map[string]*pool.Memory

	stopOnce sync.Once
	stop     chan struct{}
	done     chan struct{}
}

type validationError struct{ message string }

func (e validationError) Error() string    { return e.message }
func (e validationError) BadRequest() bool { return true }

func invalid(format string, args ...interface{}) error {
	return validationError{message: fmt.Sprintf(format, args...)}
}

func NewManager(store *Store, registry *engine.EngineRegistry, cfg Config) (*Manager, error) {
	overrides, err := store.Load()
	if err != nil {
		return nil, err
	}
	baseURLs := make(map[string]string, len(cfg.BaseURLs))
	for name, baseURL := range cfg.BaseURLs {
		baseURLs[normalizeEngine(name)] = strings.TrimSpace(baseURL)
	}
	engineOptions := make(map[string]engine.HTTPOptions, len(cfg.EngineHTTPOptions))
	for name, opts := range cfg.EngineHTTPOptions {
		engineOptions[normalizeEngine(name)] = opts
	}
	engineQPS := make(map[string]int, len(cfg.EngineQPS))
	for name, qps := range cfg.EngineQPS {
		engineQPS[normalizeEngine(name)] = qps
	}
	m := &Manager{
		store:         store,
		registry:      registry,
		proxyURL:      cfg.ProxyURL,
		httpOptions:   cfg.HTTPOptions,
		engineOptions: engineOptions,
		engineQPS:     engineQPS,
		maxAttempts:   cfg.MaxAttempts,
		memoryOptions: cfg.MemoryOptions,
		baseURLs:      baseURLs,
		base:          cfg.BaseRecords,
		overrides:     overrides,
		memories:      make(map[string]*pool.Memory),
		stop:          make(chan struct{}),
		done:          make(chan struct{}),
	}

	changed := false
	for name, slots := range m.overrides {
		kept := make([]Record, 0, len(slots))
		for _, slot := range slots {
			if slot.Expired(time.Now()) {
				changed = true
				continue
			}
			kept = append(kept, slot)
		}
		if len(kept) == 0 {
			delete(m.overrides, name)
			continue
		}
		m.overrides[name] = kept
	}
	for name := range m.overrides {
		if !registry.HasAdapter(name) {
			continue
		}
		if err := m.registerPool(name); err != nil {
			return nil, fmt.Errorf("restore %s credentials: %w", name, err)
		}
	}
	if changed {
		if err := store.Save(m.overrides); err != nil {
			return nil, err
		}
	}
	go m.expiryLoop()
	return m, nil
}

func (m *Manager) Close() {
	m.stopOnce.Do(func() {
		close(m.stop)
		<-m.done
	})
}

// SetAPIKey 更新 legacy 槽位。池里的其他成员保持不变：这个接口过去替换整个
// 引擎的凭据，现在只替换它约定的那一个槽位。
func (m *Manager) SetAPIKey(_ context.Context, engineName, apiKey, email string) error {
	name := normalizeEngine(engineName)
	record := Record{
		ID:        LegacyCredentialID(name),
		Engine:    name,
		Method:    "api_key",
		APIKey:    strings.TrimSpace(apiKey),
		Email:     strings.TrimSpace(email),
		UpdatedAt: time.Now().UTC(),
	}
	if record.APIKey == "" {
		return invalid("api_key is required")
	}
	if name == "fofa" && engine.FofaRequiresEmail(m.baseURLs["fofa"]) && record.Email == "" {
		return invalid("email is required for official fofa API authentication")
	}
	return m.set(record)
}

func (m *Manager) set(record Record) error {
	// 先建适配器再落盘：一份存得进去却建不起来的凭据，会在下次启动时把服务
	// 卡在恢复阶段。
	if _, err := m.buildAdapter(record); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := make(map[string][]Record, len(m.overrides)+1)
	for name, slots := range m.overrides {
		next[name] = slots
	}
	next[record.Engine] = upsertSlot(next[record.Engine], record)
	if err := m.store.Save(next); err != nil {
		return err
	}
	m.overrides = next
	if !m.registry.HasAdapter(record.Engine) {
		return nil
	}
	return m.registerPool(record.Engine)
}

// upsertSlot 按 id 替换槽位，保留它原来的位置；新槽位插在最前面，因为接口约定
// 的那个 legacy 槽位就是主槽位。
func upsertSlot(slots []Record, record Record) []Record {
	for index, slot := range slots {
		if slot.ID == record.ID {
			updated := make([]Record, len(slots))
			copy(updated, slots)
			updated[index] = record
			return updated
		}
	}
	return append([]Record{record}, slots...)
}

// slotsFor 合并配置槽位与存储覆盖槽位：legacy 槽位永远排在最前，配置槽位保持
// 顺序并被同 id 的覆盖替换，存储里多出来的槽位按存储顺序追加。
func (m *Manager) slotsFor(engineName string) []Record {
	base := m.base[engineName]
	overrides := m.overrides[engineName]
	legacyID := LegacyCredentialID(engineName)
	overridden := make(map[string]Record, len(overrides))
	for _, record := range overrides {
		overridden[record.ID] = record
	}
	appended := make(map[string]bool, len(base)+len(overrides))
	merged := make([]Record, 0, len(base)+len(overrides))
	appendSlot := func(record Record) {
		if appended[record.ID] {
			return
		}
		if override, ok := overridden[record.ID]; ok {
			record = override
		}
		appended[record.ID] = true
		if !recordHasCredential(record) {
			return
		}
		merged = append(merged, record)
	}
	for _, record := range base {
		if record.ID == legacyID {
			appendSlot(record)
		}
	}
	appendSlot(Record{ID: legacyID, Engine: engineName})
	for _, record := range base {
		if record.ID != legacyID {
			appendSlot(record)
		}
	}
	for _, record := range overrides {
		appendSlot(record)
	}
	return merged
}

// recordHasCredential 判断槽位里是否真的有一份凭据。空槽位不进池子：让一个没有
// Key 的成员参与选择，只会把"配置缺了一项"伪装成"这台引擎认证失败"。
func recordHasCredential(record Record) bool {
	return strings.TrimSpace(record.APIKey) != ""
}

// memoryFor 返回该引擎跨池版本共用的记忆：热更新换的是池对象，不该连"哪把 Key
// 刚被拒绝"一起忘掉。
func (m *Manager) memoryFor(engineName string) *pool.Memory {
	if memory, ok := m.memories[engineName]; ok {
		return memory
	}
	// 启动时先由 runtime 按配置文件建了一个池；第一次热更新要接着用它的记忆，
	// 而不是从头开始，否则刚被证明失效的 Key 会被重新试一遍。
	if adapter, err := m.registry.GetAdapter(engineName); err == nil {
		if existing, ok := adapter.(*pool.Pool); ok {
			m.memories[engineName] = existing.Memory()
			return existing.Memory()
		}
	}
	// 注册表里还没有池（例如这台引擎启动时没配凭据，凭据是后来通过接口加上的）。
	// 这时新建的记忆也要用配置里的冷却时长，否则 system.credential_pool 的三个
	// cooldown 在这种引擎上静默失效。
	memory := pool.NewMemory(m.memoryOptions)
	m.memories[engineName] = memory
	return memory
}

// registerPool 用当前槽位重建该引擎的池并注册。调用方必须持有 m.mu。
func (m *Manager) registerPool(engineName string) error {
	slots := m.slotsFor(engineName)
	httpOpts := m.engineOptions[normalizeEngine(engineName)]
	if len(slots) == 0 {
		m.registry.Register(engineName, EmptyAdapter(engineName, m.baseURLs, httpOpts))
		return nil
	}
	members := make([]pool.Member, 0, len(slots))
	for _, slot := range slots {
		adapter, err := m.buildAdapter(slot)
		if err != nil {
			return err
		}
		adapter.SetProxy(m.proxyURL)
		// 与 SetProxy 同一个位置、同一个理由：这两件事都是"逐个适配器生效"的
		// 进程级设置，重建池子就是重建适配器，不补装就丢了。
		engine.ApplyHTTPOptions(adapter, m.httpOptions)
		members = append(members, pool.Member{ID: slot.ID, Adapter: adapter, QuotaGroup: slot.QuotaGroup})
	}
	p, err := pool.New(engineName, members, pool.Options{
		Memory:      m.memoryFor(engineName),
		QPS:         m.engineQPS[normalizeEngine(engineName)],
		MaxAttempts: m.maxAttempts,
	})
	if err != nil {
		return err
	}
	m.registry.Register(engineName, p)
	return nil
}

func (m *Manager) expiryLoop() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	defer close(m.done)
	for {
		select {
		case <-ticker.C:
			m.removeExpired(time.Now())
		case <-m.stop:
			return
		}
	}
}

// removeExpired 只清理过期的覆盖槽位。一个槽位到期后，引擎会用剩下的成员继续
// 工作；其他成员不会因为一个槽位到期而一起失效。
func (m *Manager) removeExpired(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := make(map[string][]Record, len(m.overrides))
	affected := make([]string, 0)
	changed := false
	for name, slots := range m.overrides {
		kept := make([]Record, 0, len(slots))
		removed := false
		for _, slot := range slots {
			if slot.Expired(now) {
				removed = true
				continue
			}
			kept = append(kept, slot)
		}
		if !removed {
			next[name] = slots
			continue
		}
		changed = true
		affected = append(affected, name)
		if len(kept) > 0 {
			next[name] = kept
		}
	}
	if !changed {
		return
	}
	_ = m.store.Save(next)
	m.overrides = next
	for _, name := range affected {
		if !m.registry.HasAdapter(name) {
			continue
		}
		_ = m.registerPool(name)
	}
}

func normalizeEngine(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// buildAdapter 用本进程配置的 base URL 与这一台引擎自己的 HTTP 选项建适配器。
// 适配器本身的构造规则放在 BuildAdapter 里，和 runtime 从配置文件装配时共用同
// 一份实现。
func (m *Manager) buildAdapter(record Record) (engine.EngineAdapter, error) {
	return BuildAdapter(record, m.baseURLs, m.engineOptions[normalizeEngine(record.Engine)])
}
