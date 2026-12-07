// Package fengniao 查询风鸟（Riskbird）企业数据接口。
//
// 上游是一套 HTTP 接口，凭据走 URL 参数 apikey（不是请求头），响应统一是
// {"code":..,"msg":"..","data":..,"success":bool}：
//
//	GET {base_url}/skills/searchHint?apikey=<key>&key=<关键词>
//	    → 企业模糊搜索，返回候选企业的 entid
//	GET {base_url}/skills/dataDimension?apikey=<key>&entid=<entid>&version=<维度>
//	    → 一个维度的数据（B1 基本信息、B2 股东、C2 被执行……）
//
// 所有维度查询只认 entid，不认企业名称或统一社会信用代码：先 searchHint 拿 entid，
// 再 dataDimension。本包把这两步合成 Query——一次调用要么返回维度数据，要么返回
// 需要调用方决策的候选列表（ambiguity 是结果，不是失败）。
//
// 凭据可以有多把：主槽位被上游拒绝（code 9999 apikey 不合法）或额度耗尽
// （code 9999 访问已达上限）时换下一把，其余失败（8888、超时、网络错误）不换——
// 那几类失败说明不了凭据有没有问题，换 Key 只是把同一笔账再花一遍。
//
// apikey 在 URL 里，所以本包不把请求 URL 写进错误信息或日志，只回显响应片段。
package fengniao

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/credpool"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/health"
)

const (
	// DefaultBaseURL 是风鸟生产环境地址（skill 包里的 FN_API_BASE_URL 默认值）。
	DefaultBaseURL = "https://m.riskbird.com/prod-qbb-api"
	// DefaultTimeout 是单次上游请求的总预算。
	DefaultTimeout = 30 * time.Second
	// errorSnippetLimit 限制错误信息里回显的上游响应长度。
	errorSnippetLimit = 300
	// maxResponseBytes 是单次响应体的读取上限，防止一个坏响应把内存吃光。
	maxResponseBytes = 8 << 20
)

// ErrNotConfigured 表示企业查询没有配置，调用方应据此提示配置而不是重试。
var ErrNotConfigured = errors.New("fengniao company query is not configured: set fengniao.enabled=true, fengniao.base_url and at least one api key")

// InvalidInputError 表示参数本身有问题（维度号不存在、关键词为空、entid 解析失败）。
// 它与上游故障是两回事：前者调用方改一下就能成功，后者要等上游恢复。
type InvalidInputError struct {
	Reason string
}

func (e *InvalidInputError) Error() string { return e.Reason }

func invalidInput(format string, args ...interface{}) error {
	return &InvalidInputError{Reason: fmt.Sprintf(format, args...)}
}

// Outcome 是这次调用的判定。它把"上游说没有"（empty）、"没匹配到主体"
// （no_match）和"我们没问成"（auth_error / quota_exhausted / timeout …）分开：
// 把后一类压成"查不到"是错的。
type Outcome string

const (
	// OutcomeOK 拿到了数据。
	OutcomeOK Outcome = "ok"
	// OutcomeEmpty 上游明确回了成功但该维度没有记录。
	OutcomeEmpty Outcome = "empty"
	// OutcomeNoMatch 模糊搜索没有匹配到任何企业。
	OutcomeNoMatch Outcome = "no_match"
	// OutcomeAmbiguous 模糊搜索命中多家，需要调用方指定 entid 才能继续。
	OutcomeAmbiguous Outcome = "ambiguous"
	// OutcomeAuthError 上游拒绝了凭据（code 9999 apikey 不合法）。
	OutcomeAuthError Outcome = "auth_error"
	// OutcomeQuotaExhausted 账号当日额度用尽（code 9999 访问已达上限）。
	OutcomeQuotaExhausted Outcome = "quota_exhausted"
	// OutcomeRateLimited 上游限流（HTTP 429）。
	OutcomeRateLimited Outcome = "rate_limited"
	// OutcomeTimeout 超过单次请求预算。
	OutcomeTimeout Outcome = "timeout"
	// OutcomeCanceled 调用方取消。
	OutcomeCanceled Outcome = "canceled"
	// OutcomeUpstreamError 其它上游或传输失败。
	OutcomeUpstreamError Outcome = "upstream_error"
)

// Key 是一把上游 API Key 和它的稳定槽位标识。ID 只用于报告"这次用的是哪个槽位"，
// 不参与请求；Account 是给人看的归属说明。
type Key struct {
	ID      string
	APIKey  string
	Account string
}

// Config 是查询所需的全部外部信息。Keys 按顺序尝试：第一个是主槽位。
type Config struct {
	Enabled bool
	BaseURL string
	Keys    []Key
	Timeout time.Duration
	// MaxAttempts 是一次逻辑操作最多尝试的 Key 数，<=0 用内置默认值。它与空间
	// 搜索引擎的凭据池共用同一个旋钮（system.credential_pool.max_attempts）。
	MaxAttempts int
	// Memory 是跨客户端版本共享的凭据记忆（冷却与首选槽位）。装配方留空时
	// 本客户端自建一个；热更新替换客户端时把旧的传进来，才知道"哪把 Key
	// 刚被上游拒绝过"。记忆按槽位 id 认人，因此重建配置不会把它记到别人头上。
	Memory *credpool.Memory
}

// Client 查询风鸟接口。它是并发安全的：只读配置加一个 http.Client，槽位选择与
// 冷却记忆交给 credpool.Cursor（与空间搜索引擎同一套轮换语义）。
type Client struct {
	config     Config
	httpClient *http.Client
	// cursor 为 nil 表示没有可用槽位（未配置、或全部 Key 为空）。此时
	// IsEnabled 为 false，调用方不该走到发请求那一步。
	cursor *credpool.Cursor
}

// NewClient 建一个客户端。配置问题不在这里报错——它们由 Status 说明，调用方再
// 据此返回 503 或跳过注册，这样启动流程不会因为一个可选能力没配好就失败。
func NewClient(config Config) *Client {
	if config.BaseURL = strings.TrimSpace(config.BaseURL); config.BaseURL == "" {
		config.BaseURL = DefaultBaseURL
	}
	config.BaseURL = strings.TrimRight(config.BaseURL, "/")
	if config.Timeout <= 0 {
		config.Timeout = DefaultTimeout
	}
	client := &Client{config: config, httpClient: &http.Client{Timeout: config.Timeout}}
	// 这里的错误只有"没有引擎名"和"没有槽位"两种；两者都由上面的默认值和
	// slots() 一起排除，所以错误可以安全忽略成"没有游标 = 不可用"。
	if slots, _ := client.normalizedKeys(); len(slots) > 0 {
		client.cursor, _ = credpool.New("fengniao", slots, credpool.Options{
			MaxAttempts:       config.MaxAttempts,
			Memory:            config.Memory,
			RotateOnRateLimit: rotateOnRateLimit(),
		})
	}
	return client
}

// IsEnabled 报告这个客户端现在能不能发查询。
func (c *Client) IsEnabled() bool {
	if c == nil || !c.config.Enabled || c.config.BaseURL == "" {
		return false
	}
	return c.cursor != nil
}

// CandidateState 是一把 Key 的本地状态：现在能不能用、不能用是为什么。
type CandidateState struct {
	ID         string
	Account    string
	Usable     bool
	Blocked    bool
	Kind       engine.CredentialFailureKind
	Reason     string
	RetryAfter time.Time
}

// normalizedKeys 返回配了 Key 的槽位，跳过空槽位：配置文件里留一个空 api_key
// 再靠 credentials 提供凭据是允许的写法，空槽位不该被当成"第一把 Key"。id 留空
// 时按槽位序号补一个——冷却记忆按 id 认人，没有 id 会让同一把 Key 每次都被认成
// 新的。返回的 slots 与 keys 下标一一对应。
func (c *Client) normalizedKeys() ([]credpool.Member, []Key) {
	if c == nil {
		return nil, nil
	}
	slots := make([]credpool.Member, 0, len(c.config.Keys))
	keys := make([]Key, 0, len(c.config.Keys))
	for index, key := range c.config.Keys {
		if strings.TrimSpace(key.APIKey) == "" {
			continue
		}
		id := strings.TrimSpace(key.ID)
		if id == "" {
			id = fmt.Sprintf("fengniao#%d", index)
		}
		key.ID = id
		slots = append(slots, credpool.Member{ID: id})
		keys = append(keys, key)
	}
	return slots, keys
}

// CredentialStates 报告每把 Key 现在的状态（可用/冷却中及原因）。它不发上游
// 请求，只读本地记忆，因此可以随便调；`unimap-cli engines` 用它把"哪把 Key 正在
// 冷却"说清楚，而不是只回一个"未认证"。
func (c *Client) CredentialStates() []CandidateState {
	if c == nil || c.cursor == nil {
		return nil
	}
	_, keys := c.normalizedKeys()
	states := make([]CandidateState, 0, len(keys))
	for _, key := range keys {
		state := c.cursor.State(key.ID)
		states = append(states, CandidateState{
			ID:         key.ID,
			Account:    key.Account,
			Usable:     !state.Blocked,
			Blocked:    state.Blocked,
			Kind:       state.Kind,
			Reason:     state.Reason,
			RetryAfter: state.RetryAfter,
		})
	}
	return states
}

// Status 报告本地就绪情况。它不发上游请求：探一次真实查询会花掉额度，那不是
// 健康检查该干的事，所以配好之后的状态是 unverified 而不是 ready。
func (c *Client) Status() health.Component {
	if c == nil || !c.config.Enabled {
		return health.Component{State: health.StateDisabled}
	}
	slots, _ := c.normalizedKeys()
	if len(slots) == 0 || c.config.BaseURL == "" {
		return health.Component{State: health.StateMissingDependency, Detail: "fengniao.enabled is true but no api key is configured"}
	}
	return health.Component{
		State:  health.StateUnverified,
		Detail: fmt.Sprintf("configured for %s with %d key slot(s); upstream not probed (a probe would spend real quota)", c.config.BaseURL, len(slots)),
	}
}

// MaxRecordsPerDimension 是上游一个维度单次返回的记录上限：分页参数无效，超过
// 这个数的记录要顺着 totalCount 去 Web 端看。判断"有没有风险"看 totalCount，
// 不看记录条数。
const MaxRecordsPerDimension = 5

// Dimension 是一个可查询的数据维度。Version 是上游 version 参数的取值，ID 和 Label
// 是上游工具表里的标识与中文名；Notes 只写上游工具说明里已经写明的字段，
// 字段名的实测证据见 docs/API.md 的"企业查询"小节。
type Dimension struct {
	Version string
	ID      string
	Label   string
	Group   string
	Notes   string
	// Aliases 是上游工具关键词表里用户会说的说法（股权结构、老赖、限高）。它让
	// dimension 参数能直接吃自然语言，而不必先读维度表。
	Aliases []string
	// Caveats 是读这个维度时必须知道的上游怪癖（单位、字段拼写、数据路径）。
	// 只写实测或上游文档写明的事实，没把握的不写。
	Caveats []string
}

// 维度表按上游工具表（tools.json）与字段定义（references/field_definitions_*.md）
// 整理。B 组是工商信息，C/D 组是风险信息。
var dimensions = []Dimension{
	{
		Version: "B1", ID: "biz_basic_info", Label: "企业基本信息", Group: "basic",
		Notes:   "注册资本、法定代表人、成立日期、注册地址、经营范围、经营状态、行业分类、统一社会信用代码",
		Aliases: []string{"基本信息", "工商信息", "工商基本信息", "工商登记", "注册信息", "企业信用", "工商注册号", "信用代码", "统一社会信用代码", "法人", "法定代表人", "注册地址", "经营范围", "注册资本", "官网", "电话", "邮箱", "查法人"},
		Caveats: []string{"apiData 是对象而不是数组，totalCount 固定为 0：这是上游定义，不代表没查到", "regCap 是不带单位的万元数字，regConcat 才带货币单位"},
	},
	{
		Version: "B2", ID: "biz_shareholders", Label: "企业股东信息", Group: "basic",
		Notes:   "股东名单、持股比例、认缴出资额、股东类型、认缴日期、出资方式",
		Aliases: []string{"股东", "股东信息", "股权结构", "股东结构", "持股比例", "出资比例", "认缴出资", "股东名单", "投资人", "股权比例", "认缴金额"},
		Caveats: []string{"持股比例字段是 fundedRatio（含 %），认缴出资额是 subConAm"},
	},
	{
		Version: "B3", ID: "biz_executives", Label: "企业高级职员", Group: "basic",
		Notes:   "董事、监事、高管及法定代表人的姓名、职务、持股比例",
		Aliases: []string{"主要人员", "高管", "董监高", "董事", "监事", "高级职员", "管理层", "核心人员", "管理人员", "查老板", "老板"},
		Caveats: []string{"position 可能含多个职务，以 ; 分隔；无持股时 fundedRatio 是 -"},
	},
	{
		Version: "B4", ID: "biz_investments", Label: "企业对外投资", Group: "basic",
		Notes:   "被投公司列表、持股比例、被投企业经营状态、成立日期、注册资本、法定代表人",
		Aliases: []string{"对外投资", "投资关系", "被投企业", "参股公司", "投资版图", "对外参股", "投资公司", "被投公司"},
		Caveats: []string{"持股比例字段是 funderRatio，与 B2 的 fundedRatio 拼写不同"},
	},
	{
		Version: "B5", ID: "biz_changes", Label: "企业工商变更", Group: "basic",
		Notes:   "变更日期、变更事项、变更前后内容",
		Aliases: []string{"工商变更", "变更记录", "变更历史", "法人变更", "地址变更", "注册资本变更", "变更事项", "变更前后"},
		Caveats: []string{"altAf/altBe 是纯文本，altAfClean/altBeClean 含高亮 HTML 标签、只可用于展示"},
	},
	{
		Version: "C2", ID: "risk_executed", Label: "被执行人", Group: "risk",
		Notes:   "案号、执行法院、立案时间、执行标的金额（单位：万元）、案件状态",
		Aliases: []string{"被执行", "被执行人", "执行记录", "强制执行", "执行标的", "执行法院", "案号"},
		Caveats: []string{"execMoney 单位是万元，与 D11 的 penaltyAm（元）不同"},
	},
	{
		Version: "C3", ID: "risk_dishonest", Label: "失信被执行人", Group: "risk",
		Notes:   "失信行为类型、履行情况、列入日期、执行法院、是否已下架",
		Aliases: []string{"失信", "失信被执行人", "老赖", "失信记录", "失信名单", "履行情况"},
		Caveats: []string{"status 为未下架表示这条记录仍在失信名单上"},
	},
	{
		Version: "C4", ID: "risk_limit_consumption", Label: "限制高消费", Group: "risk",
		Notes:   "案号、作出限制的法院、立案日期、申请人列表、关联法定代表人",
		Aliases: []string{"限高", "限制高消费", "高消费限制", "限消", "限制消费", "限高记录"},
		Caveats: []string{"applicationList 是申请人列表，relatedList 通常是关联法定代表人"},
	},
	{
		Version: "D1", ID: "risk_abnormal_operation", Label: "经营异常", Group: "risk",
		Notes:   "列入原因、列入日期、列入机关、移出原因、移出日期",
		Aliases: []string{"经营异常", "异常经营", "异常名录", "列入异常", "移出异常"},
		Caveats: []string{"outState 的语义与字段名相反：false 表示仍在名单，true 表示已移出", "totalCount 含已移出记录，要统计仍在名单的条数得按 outState=false 过滤"},
	},
	{
		Version: "D2", ID: "risk_serious_illegal", Label: "严重违法", Group: "risk",
		Notes:   "列入原因、列入日期、移出情况",
		Aliases: []string{"严重违法", "严重违法失信", "违法失信", "黑名单", "严重失信"},
		Caveats: []string{"数据在 data.SERILLEGAL 而不是 data.apiData，字段名是全小写（indate/inreason）"},
	},
	{
		Version: "D11", ID: "risk_admin_penalty", Label: "行政处罚", Group: "risk",
		Notes:   "处罚机关、处罚日期、违法事实、处罚金额（单位：元，展示时除一万得万元）、处罚依据",
		Aliases: []string{"行政处罚", "处罚记录", "罚款", "处罚机关", "处罚文号", "处罚决定书"},
		Caveats: []string{"penaltyAm 单位是元：除以一万才是万元；无罚款时为 null"},
	},
}

// AllDimensions 按上游工具表顺序返回全部维度。
func AllDimensions() []Dimension {
	out := make([]Dimension, len(dimensions))
	copy(out, dimensions)
	return out
}

// DimensionVersions 返回全部 version 取值，供 schema 枚举用。
func DimensionVersions() []string {
	versions := make([]string, 0, len(dimensions))
	for _, dimension := range dimensions {
		versions = append(versions, dimension.Version)
	}
	return versions
}

// ParseDimension 接受 version（B1）、工具 id（biz_basic_info）、中文名（企业基本信息）
// 或上游工具关键词里的说法（股东、老赖、限高），大小写与首尾空白不敏感。未知维度在
// 这里就报错，不必等上游回 8888 数据维度不存在。
func ParseDimension(raw string) (Dimension, error) {
	if dimension, ok := matchDimension(raw); ok {
		return dimension, nil
	}
	if strings.TrimSpace(raw) == "" {
		return Dimension{}, invalidInput("dimension is required: one of %s", strings.Join(DimensionVersions(), ", "))
	}
	return Dimension{}, invalidInput("unknown fengniao dimension %q: valid values are %s (tool ids: %s; Chinese aliases like 股东、老赖、限高 are also accepted)", raw, strings.Join(DimensionVersions(), ", "), dimensionIDs())
}

// matchDimension 按维度表顺序找第一个匹配的维度：先比 version、工具 id 和中文名，
// 再比别名。顺序固定意味着像"查法人"这种同时挂在多个维度下的说法只会命中最靠前的
// 那一个（企业基本信息），不会随调用方传入的形状变化。
func matchDimension(raw string) (Dimension, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return Dimension{}, false
	}
	value := strings.ToLower(trimmed)
	for _, dimension := range dimensions {
		if value == strings.ToLower(dimension.Version) || value == strings.ToLower(dimension.ID) || trimmed == dimension.Label {
			return dimension, true
		}
		for _, alias := range dimension.Aliases {
			if trimmed == alias || value == strings.ToLower(alias) {
				return dimension, true
			}
		}
	}
	return Dimension{}, false
}

// ProfileDueDiligence 是企业尽调方案：一次定主体，再按上游指南的顺序查完所有维度。
const ProfileDueDiligence = "due_diligence"

// dueDiligenceDimensions 是尽调方案覆盖的维度，顺序取自上游尽调报告指南与工具关键词
// 表里的"企业尽调"条目：先工商（B 组），再风险（D 组经营异常/严重违法/行政处罚，
// C 组法律诉讼）。这里写死而不是取整张维度表：新增维度不该悄悄提高一次方案查询的
// 额度消耗。
var dueDiligenceDimensions = []string{"B1", "B2", "B3", "B4", "B5", "D1", "D2", "D11", "C2", "C3", "C4"}

// Profile 是一次查询里按顺序执行的多个维度。
type Profile struct {
	ID         string
	Label      string
	Dimensions []Dimension
}

// ParseProfile 接受方案 id（due_diligence）或中文说法（尽调、企业尽调、尽调报告）。
// 它不是维度：调用方按"一个维度"解析失败后，再按方案解析一次。
func ParseProfile(raw string) (Profile, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ProfileDueDiligence, "due_diligence_report", "dd", "尽调", "企业尽调", "尽调报告", "企业尽调报告", "全维度":
	default:
		return Profile{}, false
	}
	profile := Profile{ID: ProfileDueDiligence, Label: "企业尽调（先工商后风险的 11 个维度）"}
	for _, version := range dueDiligenceDimensions {
		if dimension, ok := matchDimension(version); ok {
			profile.Dimensions = append(profile.Dimensions, dimension)
		}
	}
	return profile, true
}

func dimensionIDs() string {
	ids := make([]string, 0, len(dimensions))
	for _, dimension := range dimensions {
		ids = append(ids, dimension.ID)
	}
	return strings.Join(ids, ", ")
}

// 上游的业务码。20000 是成功（data 为空表示该维度没有记录），3000000 是"暂时没有
// 找到相关数据"——它和 20000 一样属于"问到了，上游说没有"，不是故障；8888 是请求或
// entid 有问题，9999 是凭据或额度问题（实测：apikey 不合法 / 访问已达上限）。
const (
	codeSuccess    = 20000
	codeNoData     = 3000000
	codeBadRequest = 8888
	codeKeyProblem = 9999
)

// envelope 是上游的统一响应信封。Data 原样保留：不同维度的形状不一样
// （B1 是对象、B2 是数组），解析交给各自的调用方。
type envelope struct {
	Code    int             `json:"code"`
	Msg     string          `json:"msg"`
	Data    json.RawMessage `json:"data"`
	Success bool            `json:"success"`
}

// UpstreamError 带一个机器可读的 Outcome，调用方据此决定是提示配置、提示额度，
// 还是当成上游故障重试。
type UpstreamError struct {
	Outcome Outcome
	Reason  string
}

func (e *UpstreamError) Error() string { return e.Reason }

func newUpstreamError(outcome Outcome, format string, args ...interface{}) error {
	return &UpstreamError{Outcome: outcome, Reason: fmt.Sprintf(format, args...)}
}

// OutcomeOf 取一个错误的判定；不是 UpstreamError 时返回空串。
func OutcomeOf(err error) Outcome {
	var upstream *UpstreamError
	if errors.As(err, &upstream) {
		return upstream.Outcome
	}
	return ""
}

// call 按顺序尝试凭据槽位。选谁试、跳过谁、尝试几次由 credpool 游标决定——和
// 空间搜索引擎同一套语义：只在凭据级失败（被上游拒绝、额度耗尽）时换下一把，
// 超时/网络错误/参数错误说明不了凭据的问题，不换。
func (c *Client) call(ctx context.Context, path string, params url.Values) (envelope, Key, error) {
	if !c.IsEnabled() {
		return envelope{}, Key{}, ErrNotConfigured
	}
	slots, keys := c.normalizedKeys()
	byID := make(map[string]Key, len(keys))
	for index, slot := range slots {
		byID[slot.ID] = keys[index]
	}
	order := c.cursor.Order()
	budget := c.cursor.AttemptBudget(len(order))
	var lastErr error
	var lastKey Key
	tried := 0
	for _, slot := range order {
		if tried >= budget {
			break
		}
		key := byID[slot.ID]
		lastKey = key
		tried++
		env, err := c.callOnce(ctx, key, path, params)
		if err == nil {
			c.cursor.MarkSuccess(slot.ID)
			return env, key, nil
		}
		lastErr = err
		failed := credentialFailure("fengniao", err)
		if failed == nil {
			// 调用方取消/超时：上游没有对凭据做出任何判断，不换 Key，也不记账。
			return envelope{}, key, err
		}
		// 先记账再决定要不要换：限流这类"换 Key 没用"的失败照样要退避，
		// 否则同一把 Key 会被下一个请求立刻再撞一遍。
		c.cursor.MarkFailure(slot.ID, failed)
		if !c.cursor.ShouldRotate(failed) {
			// 参数错误、权限、上游故障：换 Key 只会把同一个故障再撞一遍。
			return envelope{}, key, err
		}
	}
	if tried == 0 {
		return envelope{}, Key{}, fmt.Errorf("%w: every configured key slot is cooling down", credpool.ErrNoUsableCredential)
	}
	if lastErr == nil {
		return envelope{}, lastKey, fmt.Errorf("every one of the %d configured key slot(s) failed", len(slots))
	}
	failed := credentialFailure("fengniao", lastErr)
	var cause error = lastErr
	if failed != nil && failed.CredentialID == "" {
		cause = failed.Attribute(lastKey.ID)
	}
	if len(slots) > 1 {
		return envelope{}, lastKey, fmt.Errorf("%w (every one of the %d configured key slot(s) failed)", cause, len(slots))
	}
	return envelope{}, lastKey, cause
}

func (c *Client) callOnce(ctx context.Context, key Key, path string, params url.Values) (envelope, error) {
	endpoint, err := url.Parse(c.config.BaseURL + path)
	if err != nil {
		return envelope{}, newUpstreamError(OutcomeUpstreamError, "invalid fengniao base_url %q: %v", c.config.BaseURL, err)
	}
	query := endpoint.Query()
	for name, values := range params {
		for _, value := range values {
			query.Add(name, value)
		}
	}
	query.Set("apikey", key.APIKey)
	endpoint.RawQuery = query.Encode()

	// 这里刻意不把 endpoint 带进错误信息：apikey 就在 URL 里；同时对 err 做脱敏，
	// 防止 *url.Error.Error() 把带 ?apikey=... 的完整请求地址带进日志和返回体。
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return envelope{}, newUpstreamError(OutcomeUpstreamError, "build fengniao request failed: %s", redactFengniaoError(err, key.APIKey))
	}
	request.Header.Set("Accept", "application/json")

	response, err := c.httpClient.Do(request)
	if err != nil {
		return envelope{}, newUpstreamError(classifyTransportError(ctx, err), "fengniao request failed: %s", redactFengniaoError(err, key.APIKey))
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return envelope{}, newUpstreamError(OutcomeUpstreamError, "read fengniao response failed: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		return envelope{}, newUpstreamError(classifyStatus(response.StatusCode), "fengniao API returned HTTP %d: %s", response.StatusCode, errorSnippet(string(body)))
	}

	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return envelope{}, newUpstreamError(OutcomeUpstreamError, "decode fengniao response failed: %v", err)
	}
	if err := classifyEnvelope(env); err != nil {
		return envelope{}, err
	}
	return env, nil
}

// redactFengniaoError strips apikey query parameters and raw API keys from
// transport errors (especially *url.Error, whose Error() embeds the full URL).
func redactFengniaoError(err error, apiKey string) string {
	if err == nil {
		return ""
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr != nil {
		sanitized := *urlErr
		if parsed, parseErr := url.Parse(sanitized.URL); parseErr == nil {
			q := parsed.Query()
			if q.Has("apikey") {
				q.Set("apikey", "REDACTED")
				parsed.RawQuery = q.Encode()
				sanitized.URL = parsed.String()
			}
		} else if apiKey != "" {
			sanitized.URL = strings.ReplaceAll(sanitized.URL, apiKey, "REDACTED")
		}
		text := sanitized.Error()
		if apiKey != "" {
			text = strings.ReplaceAll(text, apiKey, "REDACTED")
		}
		return text
	}
	text := err.Error()
	if apiKey != "" {
		text = strings.ReplaceAll(text, apiKey, "REDACTED")
	}
	return text
}

func classifyEnvelope(env envelope) error {
	// 3000000 也放行：调用方看到 data 为空就会给出 no_match / empty，与 20000 的
	// 空结果没有区别。把它当错误会让"这家公司没查到"变成"接口挂了"。
	if env.Code == codeSuccess || env.Code == codeNoData {
		return nil
	}
	message := errorSnippet(env.Msg)
	switch env.Code {
	case codeBadRequest:
		return invalidInput("fengniao rejected the request (code %d): %s", env.Code, message)
	case codeKeyProblem:
		if isQuotaMessage(env.Msg) {
			return newUpstreamError(OutcomeQuotaExhausted, "fengniao daily quota is exhausted (code %d): %s", env.Code, message)
		}
		return newUpstreamError(OutcomeAuthError, "fengniao rejected the api key (code %d): %s", env.Code, message)
	default:
		return newUpstreamError(OutcomeUpstreamError, "fengniao API error (code %d): %s", env.Code, message)
	}
}

// isQuotaMessage 区分 9999 的两种含义：Key 无效要换一把，额度用尽换 Key 也没用
// （同一账号的多把 Key 共用一份日额度）。
func isQuotaMessage(message string) bool {
	for _, marker := range []string{"上限", "额度", "quota"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func classifyStatus(status int) Outcome {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return OutcomeAuthError
	case status == http.StatusTooManyRequests:
		return OutcomeRateLimited
	default:
		return OutcomeUpstreamError
	}
}

func classifyTransportError(ctx context.Context, err error) Outcome {
	if ctx != nil && ctx.Err() == context.Canceled {
		return OutcomeCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) || (ctx != nil && ctx.Err() == context.DeadlineExceeded) {
		return OutcomeTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return OutcomeTimeout
	}
	return OutcomeUpstreamError
}

// errorSnippet 把上游文案压成单行并截断，避免错误信息里塞进整个响应。
func errorSnippet(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "(empty message)"
	}
	if len(s) > errorSnippetLimit {
		s = s[:errorSnippetLimit] + "…"
	}
	return s
}

// Candidate 是模糊搜索命中的一家企业。EntID 是后续维度查询唯一认的标识。
type Candidate struct {
	EntID    string `json:"entid"`
	Name     string `json:"name"`
	Status   string `json:"status,omitempty"`
	DataType string `json:"data_type,omitempty"`
	Logo     string `json:"logo,omitempty"`
	// MatchType 是上游命中的字段（公司名称 / 股东 / 企业别名 / 统一社会信用代码）。
	// 只有"公司名称"表示命中的就是这家企业本身；"股东"之类说明关键词落在关联字段上，
	// 候选是那家企业的股东，不是同名企业。调用方据此判断要不要再确认主体。
	MatchType string `json:"match_type,omitempty"`
}

// SearchResult 是一次模糊搜索。候选为空时 Outcome 是 no_match——那是上游明确
// 回了"没有匹配"，不是我们没能问成（那类情况走 error）。
type SearchResult struct {
	Outcome    Outcome     `json:"outcome"`
	Keyword    string      `json:"keyword"`
	Candidates []Candidate `json:"candidates"`
	KeyID      string      `json:"key_id,omitempty"`
}

// Search 用中文企业简称或全称做模糊搜索。英文关键词无效（上游只索引中文名）。
func (c *Client) Search(ctx context.Context, keyword string) (*SearchResult, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, invalidInput("keyword is required: a company short or full name in Chinese")
	}
	params := url.Values{}
	params.Set("key", keyword)
	env, key, err := c.call(ctx, "/skills/searchHint", params)
	if err != nil {
		return nil, err
	}

	result := &SearchResult{Outcome: OutcomeNoMatch, Keyword: keyword, Candidates: []Candidate{}, KeyID: key.ID}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return result, nil
	}
	var rows []struct {
		EntID     string `json:"entid"`
		Name      string `json:"entName"`
		NameUpper string `json:"ENTNAME"`
		Status    string `json:"entStatus"`
		DataType  string `json:"dataType"`
		Logo      string `json:"entPic"`
		// MatchType 取 highlightNameType。响应里的 ENTNAME_SEARCH 带 <span> 高亮
		// 标签，只可用于展示，本包刻意不解析它。
		MatchType string `json:"highlightNameType"`
	}
	if err := json.Unmarshal(env.Data, &rows); err != nil {
		return nil, newUpstreamError(OutcomeUpstreamError, "decode fengniao search results failed: %v", err)
	}
	for _, row := range rows {
		if strings.TrimSpace(row.EntID) == "" {
			continue
		}
		name := row.Name
		if strings.TrimSpace(name) == "" {
			name = row.NameUpper
		}
		result.Candidates = append(result.Candidates, Candidate{
			EntID: row.EntID, Name: name, Status: row.Status, DataType: row.DataType, Logo: row.Logo,
			MatchType: row.MatchType,
		})
	}
	if len(result.Candidates) > 0 {
		result.Outcome = OutcomeOK
	}
	return result, nil
}

// DimensionResult 是一个维度的查询结果。Records 的字段名沿用上游：不同维度
// 的字段不一样，本包不替上游改名，也不把没观察到的字段补成空值。
// 上游把 apiData 返回成对象时（实测 B1 如此），这里包成一条记录，这样调用方
// 只需要处理一种形状；此时 record_count 是 1 而上游的 total_count 可能是 0。
type DimensionResult struct {
	Outcome        Outcome                  `json:"outcome"`
	Dimension      string                   `json:"dimension"`
	DimensionLabel string                   `json:"dimension_label"`
	Group          string                   `json:"group"`
	EntID          string                   `json:"entid"`
	CompanyName    string                   `json:"company_name,omitempty"`
	Records        []map[string]interface{} `json:"records"`
	RecordCount    int                      `json:"record_count"`
	UpstreamTotal  int                      `json:"upstream_total"`
	// RecordsTruncated 为 true 表示上游还有更多记录：一个维度单次最多回
	// MaxRecordsPerDimension 条，分页参数无效，要看全得去 Web 端。
	RecordsTruncated bool   `json:"records_truncated,omitempty"`
	KeyID            string `json:"key_id,omitempty"`
}

// Fetch 查一个维度。entid 只能来自模糊搜索（或上一次返回），企业名称和统一社会
// 信用代码都不行：上游会回 8888 企业ID解析失败。
func (c *Client) Fetch(ctx context.Context, entid string, dimension Dimension) (*DimensionResult, error) {
	entid = strings.TrimSpace(entid)
	if entid == "" {
		return nil, invalidInput("entid is required: resolve it with a company name search first")
	}
	params := url.Values{}
	params.Set("entid", entid)
	params.Set("version", dimension.Version)
	env, key, err := c.call(ctx, "/skills/dataDimension", params)
	if err != nil {
		return nil, err
	}

	result := &DimensionResult{
		Outcome: OutcomeEmpty, Dimension: dimension.Version, DimensionLabel: dimension.Label,
		Group: dimension.Group, EntID: entid, Records: []map[string]interface{}{}, KeyID: key.ID,
	}
	var payload struct {
		ApiData json.RawMessage `json:"apiData"`
		// SeriousIllegal 是 D2（严重违法）的数据位置：它不在 apiData 里。
		SeriousIllegal json.RawMessage `json:"SERILLEGAL"`
		TotalCount     int             `json:"totalCount"`
	}
	if len(env.Data) > 0 && string(env.Data) != "null" {
		if decodeErr := json.Unmarshal(env.Data, &payload); decodeErr != nil {
			return nil, newUpstreamError(OutcomeUpstreamError, "decode fengniao dimension payload failed: %v", decodeErr)
		}
	}
	result.UpstreamTotal = payload.TotalCount

	records, err := decodeRecords(payload.ApiData)
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		// 只有 apiData 空的时候才看 SERILLEGAL，避免把两个字段的内容混在一起。
		if records, err = decodeRecords(payload.SeriousIllegal); err != nil {
			return nil, err
		}
	}
	result.Records = records
	result.RecordCount = len(records)
	result.RecordsTruncated = result.UpstreamTotal > result.RecordCount
	if len(records) > 0 {
		result.Outcome = OutcomeOK
		result.CompanyName = companyNameFromRecords(records)
	}
	return result, nil
}

// decodeRecords 把 apiData 归一成记录列表：数组就是多行，对象就是一行，空或
// null 就是没有记录。
func decodeRecords(raw json.RawMessage) ([]map[string]interface{}, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return []map[string]interface{}{}, nil
	}
	var rows []map[string]interface{}
	if err := json.Unmarshal(raw, &rows); err == nil {
		if rows == nil {
			rows = []map[string]interface{}{}
		}
		return rows, nil
	}
	var single map[string]interface{}
	if err := json.Unmarshal(raw, &single); err != nil {
		return nil, newUpstreamError(OutcomeUpstreamError, "decode fengniao records failed: %v", err)
	}
	if single == nil {
		return []map[string]interface{}{}, nil
	}
	return []map[string]interface{}{single}, nil
}

// companyNameFromRecords 取企业全称。上游各维度的字段名不同，这里只认实测见过的
// 两个：基本信息用 entName，股东行用 shaName（股东不一定是企业，取不到就留空）。
func companyNameFromRecords(records []map[string]interface{}) string {
	for _, record := range records {
		if name, ok := record["entName"].(string); ok && strings.TrimSpace(name) != "" {
			return name
		}
	}
	return ""
}

// QueryRequest 是"查一家企业的一个维度"。给 entid 就跳过主体消歧，只给关键词
// 就先做模糊搜索。
type QueryRequest struct {
	Keyword   string
	EntID     string
	Dimension Dimension
}

// QueryResult 是一次企业维度查询的完整判定：主体、维度、记录，以及需要调用方
// 决策时的候选列表。失败（凭据、额度、上游）走 error，不在这里——Outcome 里
// 只有 ok、empty、no_match 和 ambiguous 四种"问到过上游"的结论。
type QueryResult struct {
	Outcome        Outcome                  `json:"outcome"`
	Dimension      string                   `json:"dimension"`
	DimensionLabel string                   `json:"dimension_label"`
	Group          string                   `json:"group"`
	Keyword        string                   `json:"keyword,omitempty"`
	EntID          string                   `json:"entid,omitempty"`
	CompanyName    string                   `json:"company_name,omitempty"`
	Records        []map[string]interface{} `json:"records"`
	RecordCount    int                      `json:"record_count"`
	UpstreamTotal  int                      `json:"upstream_total"`
	// RecordsTruncated 为 true 时上游还有更多记录：单次最多回
	// MaxRecordsPerDimension 条，分页参数无效。
	RecordsTruncated bool `json:"records_truncated,omitempty"`
	// Dimensions 只在方案查询（QueryProfile）里出现：逐维度的结果，顺序就是方案
	// 定义的顺序。单维度查询里它是空的。
	Dimensions []DimensionResult `json:"dimensions,omitempty"`
	// Failures 只在方案查询里出现：失败的维度逐条记账，其它维度照常返回。
	Failures   []DimensionFailure `json:"failures,omitempty"`
	Candidates []Candidate        `json:"candidates,omitempty"`
	KeyID      string             `json:"key_id,omitempty"`
}

// resolvedSubject 是一次主体消歧的结果。Outcome 为空表示主体已定；非空表示没定下来
// （no_match / ambiguous），此时 Candidates 带着上游候选，调用方要先确认主体。
type resolvedSubject struct {
	EntID       string
	CompanyName string
	KeyID       string
	Outcome     Outcome
	Candidates  []Candidate
}

// resolveSubject 给了 entid 就用 entid，否则模糊搜索一次。只有在候选唯一、或有一个
// 与关键词一字不差时才替调用方定主体——按简称猜主体是这家上游最容易查错的地方。
func (c *Client) resolveSubject(ctx context.Context, keyword, entid string) (resolvedSubject, error) {
	subject := resolvedSubject{EntID: strings.TrimSpace(entid)}
	if subject.EntID != "" {
		return subject, nil
	}
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return resolvedSubject{}, invalidInput("keyword is required when entid is absent: pass a company name (Chinese names match; English names do not)")
	}
	search, err := c.Search(ctx, keyword)
	if err != nil {
		return resolvedSubject{}, err
	}
	subject.KeyID = search.KeyID
	if search.Outcome == OutcomeNoMatch {
		subject.Outcome = OutcomeNoMatch
		subject.Candidates = search.Candidates
		return subject, nil
	}
	chosen := ChooseCandidate(search.Candidates, keyword)
	if chosen == nil {
		subject.Outcome = OutcomeAmbiguous
		subject.Candidates = search.Candidates
		return subject, nil
	}
	subject.EntID = chosen.EntID
	subject.CompanyName = chosen.Name
	return subject, nil
}

// Query 一步完成"模糊搜索 → 维度查询"。候选唯一（或与关键词完全同名）时自动
// 选定；命中多家又不完全同名时返回 ambiguous 和候选列表，由调用方确认是哪一家
// ——按简称猜主体是这家上游最容易查错的地方。
func (c *Client) Query(ctx context.Context, request QueryRequest) (*QueryResult, error) {
	if strings.TrimSpace(request.Dimension.Version) == "" {
		return nil, invalidInput("dimension is required")
	}
	result := &QueryResult{
		Dimension: request.Dimension.Version, DimensionLabel: request.Dimension.Label,
		Group: request.Dimension.Group, Keyword: strings.TrimSpace(request.Keyword),
		Records: []map[string]interface{}{},
	}
	subject, err := c.resolveSubject(ctx, request.Keyword, request.EntID)
	if err != nil {
		return nil, err
	}
	result.EntID = subject.EntID
	result.CompanyName = subject.CompanyName
	result.KeyID = subject.KeyID
	result.Candidates = subject.Candidates
	if subject.Outcome != "" {
		result.Outcome = subject.Outcome
		return result, nil
	}

	fetched, err := c.Fetch(ctx, result.EntID, request.Dimension)
	if err != nil {
		return nil, err
	}
	result.Outcome = fetched.Outcome
	result.Records = fetched.Records
	result.RecordCount = fetched.RecordCount
	result.UpstreamTotal = fetched.UpstreamTotal
	result.RecordsTruncated = fetched.RecordsTruncated
	if result.KeyID == "" {
		result.KeyID = fetched.KeyID
	}
	if fetched.CompanyName != "" {
		result.CompanyName = fetched.CompanyName
	}
	return result, nil
}

// DimensionFailure 是方案查询里失败的单个维度：其它维度照常返回，失败逐条记账。
type DimensionFailure struct {
	Dimension      string  `json:"dimension"`
	DimensionLabel string  `json:"dimension_label"`
	Outcome        Outcome `json:"outcome,omitempty"`
	Reason         string  `json:"reason"`
}

// ProfileRequest 是"一次定主体、按方案查完多个维度"。
type ProfileRequest struct {
	Keyword string
	EntID   string
	Profile Profile
}

// QueryProfile 按方案顺序查完所有维度，只做一次主体消歧。单个维度失败不丢其它维度
// 的结果——额度已经花掉了，把十个维度的成功结果换成一句报错没有意义；失败逐条记在
// Failures 里。凭据被拒或额度耗尽时不再继续问（同一笔账，再问一遍还是失败）。
// 返回 error 只有两种情况：主体没定下来（那类结果走 Outcome + Candidates），
// 或者一个维度都没成功。
func (c *Client) QueryProfile(ctx context.Context, request ProfileRequest) (*QueryResult, error) {
	profile := request.Profile
	if len(profile.Dimensions) == 0 {
		return nil, invalidInput("profile is empty: nothing to query")
	}
	result := &QueryResult{
		Dimension: profile.ID, DimensionLabel: profile.Label, Group: "profile",
		Keyword: strings.TrimSpace(request.Keyword), Records: []map[string]interface{}{},
		Dimensions: []DimensionResult{},
	}
	subject, err := c.resolveSubject(ctx, request.Keyword, request.EntID)
	if err != nil {
		return nil, err
	}
	result.EntID = subject.EntID
	result.CompanyName = subject.CompanyName
	result.KeyID = subject.KeyID
	result.Candidates = subject.Candidates
	if subject.Outcome != "" {
		result.Outcome = subject.Outcome
		return result, nil
	}

	succeeded := 0
	var firstErr error
	var firstErrLabel string
	for _, dimension := range profile.Dimensions {
		fetched, err := c.Fetch(ctx, result.EntID, dimension)
		if err != nil {
			outcome := OutcomeOf(err)
			result.Failures = append(result.Failures, DimensionFailure{
				Dimension: dimension.Version, DimensionLabel: dimension.Label,
				Outcome: outcome, Reason: err.Error(),
			})
			if firstErr == nil {
				firstErr, firstErrLabel = err, dimension.Label
			}
			if outcome == OutcomeAuthError || outcome == OutcomeQuotaExhausted || outcome == OutcomeCanceled {
				// 这三种失败对后面每个维度都一样，继续问只是重复消耗。
				break
			}
			continue
		}
		succeeded++
		result.Dimensions = append(result.Dimensions, *fetched)
	}
	if succeeded == 0 {
		// 每个维度要么成功、要么记了一条失败，所以走到这里一定有失败可报；包一层
		// 说明是哪个维度，同时用 %w 保住上游判定（额度耗尽、超时都要能被上文识别）。
		return nil, fmt.Errorf("%s 维度查询失败：%w", firstErrLabel, firstErr)
	}
	result.Outcome = OutcomeOK
	return result, nil
}

// ChooseCandidate 只在没有歧义时替调用方做决定：候选唯一，或者有一个的名字与
// 关键词一字不差。其余情况返回 nil，让调用方去确认。导出是为了让实体扩展
// 工作流（internal/recon）用同一份规则，而不是各写一套。
func ChooseCandidate(candidates []Candidate, keyword string) *Candidate {
	if len(candidates) == 1 {
		return &candidates[0]
	}
	keyword = strings.TrimSpace(keyword)
	for index := range candidates {
		if strings.TrimSpace(candidates[index].Name) == keyword {
			return &candidates[index]
		}
	}
	return nil
}
