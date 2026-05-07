# UniMap v2.0 重构方案

> **文档版本：** 1.0  
> **创建日期：** 2026-05-07  
> **状态：** 规划中  
> **定位：** AI 驱动的网络空间资产查询代理系统

---

## 一、背景与动机

### 1.1 当前问题

1. **引擎选择选项消失** — 配置文件缺失导致后端 `ListAdapters()` 返回空列表
2. **浏览器动作设计不合理** — "仅打开/打开并截图/采集结构化结果" 不符合实际工作流
3. **认证过期问题** — Cookie 会过期，不适合长期定时任务
4. **数据滞后问题** — 空间搜索引擎返回的是历史数据，端口可能已关闭但未标注
5. **AI 集成缺失** — 无 Skill 供 AI 调用，AI 截图遇到登录墙无法完成查询

### 1.2 核心使用场景

| 场景 | 频率 | 认证方式 | 截图需求 | 数据需求 | 典型用途 |
|------|------|---------|---------|---------|---------|
| 常态化自动查询 | 每天/高频 | API Key | 不需要 | 需结构化数据 | 服务器定时任务、数据管道 |
| 定期记录凭证 | 每月/低频 | CDP/扩展复用登录态 | 需要 | 需结构化采集 | 留证、审计、报告 |
| 红队/行动查询 | 按需 | API Key 或 Cookie | 不需要 | 需快速数据 | 战术数据收集 |

### 1.3 AI 时代的重新定位

AI 已能处理大部分 UI 交互，但存在关键瓶颈：

```
AI → 截图引擎页面 → 遇到登录墙 → 得不到查询结果 ❌
```

**新定位：** UniMap 作为 AI 的"网络空间查询代理"，核心价值是：
- **解决认证问题** — Cookie 管理、登录墙绕过
- **多引擎聚合** — 统一 API、语法转换、结果合并
- **数据验证标注** — 端口存活验证、时间标注、可信度评估

---

## 二、系统架构总览

```
┌──────────────────────────────────────────────────────────────────┐
│                        用户界面层                                 │
│  ─────────────┐  ┌──────────────┐  ┌─────────────────────────┐  │
│  │ 自然语言对话 │  │ Web 配置界面 │  │  CLI（运维集成）          │  │
│  └──────┬──────  └──────┬───────┘  └────────────┬────────────┘  │
│         │                │                       │               │
│         └────────────────┼───────────────────────┘               │
│                          ▼                                       │
├──────────────────────────────────────────────────────────────────┤
│                     AI Agent 层                                  │
│  ┌───────────────────────────────────────────────────────────── │
│  │  AI Skill（独立实现，TypeScript/Node.js）                    │ │
│  │                                                             │ │
│  │  职责：                                                     │ │
│  │  ├── 意图解析：理解用户查询需求                              │ │
│  │  ├── 配额管理：余额检查、成本预估、选择性价比引擎            │ │
│  │  ├── 认证协调：检查登录态、提示登录、选择查询通道            │ │
│  │  ├── 查询决策：API vs 浏览器、多引擎组合、失败降级           │ │
│  │  ├── 结果聚合：去重、关联、补充元数据                        │ │
│  │  ├── 存活验证：端口验证服务确认资产有效性                     │ │
│  │  ── 结果解释：将结构化数据转化为用户可读报告                │ │
│  └─────────────────────────────────────────────────────────────┘ │
│                          │ MCP/Tool Call                         │
├──────────────────────────┼───────────────────────────────────────
│                     服务编排层                                    │
│  ┌──────────────────────┴────────────────────────────────────── │
│  │  UniMap Server（Go，专注执行层）                              │ │
│                                                                 │ │
│  │  编排服务：                                                   │ │
│  │  ├── QueryRouter      查询路由（API/浏览器/双轨并行）         │ │
│  │  ├── AuthProxy        认证代理（Cookie 管理/登录墙绕过）       │ │
│  │  ├── AssetVerifier    资产验证服务（端口存活确认）             │ │
│  │  ── EngineRegistry   动态引擎注册管理                        │ │
│                                                                 │ │
│  │  执行引擎：                                                   │ │
│  │  ├── APIExecutor      API 查询执行器                         │ │
│  │  ├── BrowserExecutor  浏览器自动化执行器                      │ │
│  │  └── Merger           多源结果合并器                          │ │
│  └─────────────────────────────────────────────────────────────┘ │
│                          │                                        │
├──────────────────────────┼───────────────────────────────────────┤
│                     数据持久层                                    │
│  ──────────────┐  ┌──────────────┐  ┌──────────────┐           │
│  │ SQLite/Post │  │ Redis 缓存   │  │  截图存储     │           │
│  └──────────────┘  └──────────────  ──────────────┘           │
└──────────────────────────────────────────────────────────────────┘
```

---

## 三、核心功能模块

### 3.1 引擎适配器系统（引擎可拓展）

**设计目标：** 支持任意网络空间搜索引擎，动态插件化注册

```go
// 核心接口定义
type EngineAdapter interface {
    Meta() EngineMeta                              // 引擎元信息
    Authenticate() error                           // 认证初始化
    Search(ctx context.Context, req *SearchRequest) (*SearchResult, error)
    GetSearchURL(req *SearchRequest) string        // 获取网页查询 URL
    ParseResult(raw interface{}) ([]Asset, error)  // 解析原始结果
}

// 引擎元信息
type EngineMeta struct {
    Name              string            // "fofa", "hunter", 自定义名称
    Type              EngineType        // "api" | "browser" | "both"
    AuthMethod        string            // "api_key" | "cookie" | "none"
    QuerySyntax       string            // 查询语法说明
    RateLimit         RateLimitConfig   // QPS 限制
    CostModel         CostModel         // 计费模型
    ResultFields      []FieldMapping    // 返回字段映射
}

// 动态注册机制
type EngineRegistry struct {
    adapters map[string]EngineAdapter
    plugins  map[string]*PluginConfig    // 外部插件配置
}

func (r *EngineRegistry) Register(name string, adapter EngineAdapter)
func (r *EngineRegistry) LoadPlugin(config PluginConfig) error
func (r *EngineRegistry) GetAdapter(name string) (EngineAdapter, error)
```

**外部引擎插件示例（YAML 配置）：**

```yaml
# engines/custom-shodan.yaml
name: shodan
type: api
auth:
  type: api_key
  key_field: key
  header: X-API-Key
endpoint:
  base_url: https://api.shodan.io
  search_path: /shodan/host/search
  rate_limit: 1

result:
  data_path: "matches"
  total_path: "total"
  fields:
    ip: "ip_str"
    port: "port"
    protocol: "transport"
    host: "hostnames.0"
    title: "http.title"
    service: "product"
    version: "version"
    timestamp: "timestamp"
    location:
      country: "location.country_name"
      city: "location.city"
      lat: "location.latitude"
      lon: "location.longitude"
```

**内置引擎：** FOFA, Hunter, ZoomEye, Quake, Shodan (可后续添加)
**自定义引擎：** 通过配置 JSON/YAML 动态注册

---

### 3.2 认证代理系统

**设计目标：** 解决 AI 无法过登录墙的问题，管理 Cookie 和 API Key

```go
type AuthManager struct {
    cookies   map[string]*CookieStore   // 按引擎存储 Cookie
    apiKeys   map[string]*APIKeyConfig  // API Key 存储
    
    loginChecker  LoginChecker          // 登录态检测
    renewer       CookieRenewer         // 自动续期
}

// 认证状态
type AuthStatus struct {
    Engine          string
    HasAPIKey       bool
    APIKeyBalance   float64
    IsBrowserLogged bool
    LastCheckTime   time.Time
    ExpiresAt       time.Time
}

type LoginChecker struct {
    // 检测页面类型：登录页 vs 结果页
    CheckLoginStatus(ctx context.Context, engine string) (bool, error)
    
    // 检测登录墙
    DetectLoginWall(html string) bool
    
    // 自动刷新 Cookie
    RefreshCookie(ctx context.Context, engine string) error
}
```

**认证流程：**

```
1. 用户通过浏览器登录各引擎
2. UniMap 通过 CDP/扩展自动提取 Cookie
3. Cookie 持久化存储（加密）
4. 查询前自动检查 Cookie 有效性
5. 过期时尝试自动刷新
6. 刷新失败通知用户重新登录
```

---

### 3.3 查询路由与执行器

**设计目标：** 根据认证状态和配额选择最优查询通道

```go
type QueryRouter struct {
    authManager *AuthManager
    quotaClient *QuotaClient
    apiExecutor *APIExecutor
    browserExec *BrowserExecutor
    merger      *ResultMerger
}

// 查询决策
type QueryDecision struct {
    PrimaryChannel   ChannelType      // 主通道：api 或 browser
    FallbackChannel  ChannelType      // 降级通道
    Engines          []EngineChoice   // 选择的引擎列表
}

type EngineChoice struct {
    Engine          string
    Channel         ChannelType
    Reason          string            // 选择原因
    EstimatedCost   float64
    EstimatedResult int
}

func (r *QueryRouter) Decide(req *SearchRequest) (*QueryDecision, error)
```

**查询执行流程：**

```
search_assets(query, engines)
    │
    ├── QueryRouter.Decide() → 选择引擎和通道
    │
    ├── 执行查询：
    │   ├── APIExecutor.Search() → 调用引擎 API
    │   ├── BrowserExecutor.Search() → 浏览器自动化
    │   └── 双轨并行：API 和浏览器同时查询，交叉验证
    │
    ├── ResultMerger.Merge() → 合并多引擎结果
    │   ├── 基于 IP+Port 去重
    │   ├── 保留最新发现时间
    │   └── 标记数据来源
    │
    ├── AssetVerifier.Verify() → 端口存活验证
    │
    ── 返回统一格式结果
```

---

### 3.4 资产验证系统（核心新功能）

**设计目标：** 解决空间搜索引擎数据滞后问题，验证端口是否真实开放

```go
type AssetVerifier struct {
    pool     *WorkerPool             // 验证器池
    strategy VerificationStrategy    // 验证策略
    cache    *VerificationCache      // 验证结果缓存
}

type VerificationStrategy string
const (
    StrategyQuick    = "quick"    // 快速 TCP 连接测试
    StrategyFull     = "full"     // 完整协议识别
    StrategyDeep     = "deep"     // 深度指纹识别
)

type VerificationResult struct {
    Asset          Asset              // 原始资产
    Verified       bool               // 是否存活
    Status         PortStatus         // 端口状态
    ResponseTime   time.Duration      // 响应时间
    
    // 协议识别
    Protocol       string
    Service        string
    Version        string
    Fingerprint    string
    
    // Banner 信息
    Banner         string
    HTTPInfo       *HTTPInfo
    
    // 验证时间
    VerifiedAt     time.Time
    ExpiresAt      time.Time          // 结果有效期
    
    // 数据质量标注
    Confidence     float64            // 置信度
    Source         string             // 数据来源
    Note           string             // 备注
}

type PortStatus string
const (
    StatusOpen     = "open"      // 端口开放
    StatusClosed   = "closed"    // 端口关闭
    StatusFiltered = "filtered"  // 端口被过滤
    StatusUnknown  = "unknown"   // 无法确定
)
```

**验证流程设计：**

```
原始资产数据（来自搜索引擎）
    │
    ├── 1. 初步筛选
    │   ├── 过滤无效 IP
    │   └── 排除保留地址
    │
    ├── 2. 并发存活验证
    │   ├── TCP 连接测试（SYN/Connect）
    │   ├── 端口状态判断（open/closed/filtered）
    │   ── 响应时间测量
    │
    ├── 3. 协议识别（对存活端口）
    │   ├── TLS/SSL 握手识别
    │   ├── HTTP/HTTPS 探测
    │   ├── SSH Banner 读取
    │   ├── FTP/SMTP 协议识别
    │   └── 自定义协议指纹匹配
    │
    ├── 4. 数据标注
    │   ├── 置信度计算（基于响应特征）
    │   ├── 时间戳标注（验证时间 vs 引擎发现时间）
    │   └── 状态对比（引擎状态 vs 当前状态）
    │
    ── 5. 结果缓存
        ├── 设置 TTL（如 24h）
        └── 避免重复验证
```

**端口验证器实现示例：**

```go
type PortVerifier struct {
    Mode            ScanMode
    ConnectTimeout  time.Duration
    ReadTimeout     time.Duration
    Concurrency     int
    RateLimit       time.Duration  // 防触发 IDS
    Probes          []ProtocolProbe
}

type ProtocolProbe struct {
    Name      string
    Payload   []byte
    Match     *regexp.Regexp
    Service   string
    Priority  int
}

// 标准协议探针
var DefaultProbes = []ProtocolProbe{
    {
        Name:     "HTTP",
        Payload:  []byte("GET / HTTP/1.0\r\n\r\n"),
        Service:  "http",
        Match:    regexp.MustCompile(`HTTP/\d\.\d`),
        Priority: 10,
    },
    {
        Name:     "HTTPS",
        Payload:  nil,
        Service:  "https",
        Priority: 9,
    },
    {
        Name:     "SSH",
        Payload:  []byte("SSH-"),
        Service:  "ssh",
        Match:    regexp.MustCompile(`^SSH-\d`),
        Priority: 8,
    },
}
```

---

### 3.5 数据标注引擎

**设计目标：** 对资产数据进行多维标注，提升数据可信度

```go
type AnnotationEngine struct {
    TimeAnnotator        *TimeAnnotator
    ConfidenceAnnotator  *ConfidenceAnnotator
    RiskAnnotator        *RiskAnnotator
    CorrelationAnnotator *CorrelationAnnotator
}

type Annotation struct {
    // 时间相关标注
    DiscoveryTime    time.Time         // 引擎首次发现时间
    LastSeenTime     time.Time         // 引擎最后观察时间
    VerificationTime time.Time         // 本次验证时间
    TimeGap          time.Duration     // 时间差
    IsExpired        bool              // 数据是否可能过期
    Freshness        float64           // 新鲜度评分 0-1
    
    // 数据来源标注
    Sources          []string          // 数据来源引擎列表
    PrimarySource    string            // 主要来源
    CrossVerified    bool              // 是否多引擎交叉验证
    
    // 验证状态标注
    VerificationStatus   string        // verified/dead/unknown
    VerificationConfidence float64     // 0.0-1.0
    
    // 风险评估标注
    RiskLevel       string            // low/medium/high/critical
    RiskFactors     []string          // 风险因素
    CVEScore        *float64          // 关联 CVE 评分
    
    // 关联关系标注
    RelatedAssets   []string          // 关联的其他资产 IP
    ServiceChain    []string          // 服务链
}

type EnrichedAsset struct {
    Asset         Asset
    Annotations   Annotation
    RawData       map[string]interface{}  // 保留完整原始数据
}
```

**标注维度：**

| 维度 | 说明 | 示例 |
|------|------|------|
| **时间标注** | 对比引擎数据时间和验证时间 | "数据发现于 30 天前，本次验证确认存活" |
| **可信度标注** | 基于验证结果和数据来源 | 置信度 0.95（多引擎验证 + 当前存活） |
| **状态标注** | 端口当前真实状态 | "open（引擎记录：open，当前验证：open）" |
| **风险标注** | 安全风险等级和因素 | "high（存在未授权访问、过时软件版本）" |

---

### 3.6 AI Skill 层（独立实现）

**设计目标：** 独立的智能体接口，负责决策和管理，不依赖 Go 代码

**Skill 结构：**
```
skills/unimap-cyber-recon/
├── SKILL.md                    # Skill 定义
├── tools/
│   ├── search-assets.ts        # 资产查询
│   ├── get-quota-status.ts     # 配额状态查询
│   ├── get-engine-info.ts      # 引擎信息和语法
│   ├── get-auth-status.ts      # 登录状态检查
│   └── estimate-cost.ts        # 查询成本预估
── quota-manager.ts            # 配额管理模块
├── auth-coordinator.ts         # 认证管理模块
├── query-decision.ts           # 查询决策引擎
└── config.yaml.example         # 配额配置示例
```

**Tool 定义示例（TypeScript）：**

```typescript
export const SearchAssetsTool: Tool = {
    name: "search_assets",
    description: "查询网络空间资产（IP、端口、服务等）",
    
    parameters: {
        type: "object",
        properties: {
            query: {
                type: "string",
                description: "UQL 查询语句",
            },
            engines: {
                type: "array",
                items: { type: "string" },
                description: "目标搜索引擎列表",
            },
            max_assets: {
                type: "number",
                description: "最大返回资产数量",
                default: 1000,
            },
            verify_alive: {
                type: "boolean",
                description: "是否进行端口存活验证",
                default: true,
            },
            capture_screenshot: {
                type: "boolean",
                description: "是否捕获结果页截图",
                default: false,
            },
        },
        required: ["query"],
    },
    
    async handler(context, params) {
        // 1. 配额检查
        // 2. 认证状态检查
        // 3. 执行查询
        // 4. 配额扣除
        // 5. 返回结果
    },
};
```

---

### 3.7 配额管理设计

**设计目标：** AI 需要知道余额、查询次数、资产数量限制以做决策

```yaml
quota_config:
  # 用户级全局配额
  global:
    max_queries_per_day: 100      # 每天最多查询次数
    max_assets_per_query: 1000    # 每次查询最多返回资产数
    max_total_assets_per_day: 5000 # 每天累计最多获取资产数
  
  # 引擎级配额与成本
  engines:
    fofa:
      api_balance: 1500           # API 币余额
      cost_per_query: 1           # 每次查询成本
      cost_per_asset: 0.1         # 每个资产成本
      auto_search_limit: 10       # 免费额度
      browser_mode_available: true
      
    hunter:
      api_balance: 8000
      cost_per_query: 0.5
      cost_per_asset: 0.05
      auto_search_limit: 50
```

**认证与配额联动：**

| 引擎状态 | 可用策略 |
|---------|---------|
| 无 API Key + 未登录 | 不可查询，提示用户登录 |
| 无 API Key + 已登录浏览器 | 仅浏览器模式查询 |
| 有 API Key（余额充足） | API 查询（默认） |
| 有 API Key（余额不足） | 降级到浏览器模式或换引擎 |

---

## 四、完整查询流程

```
用户请求：查询中国开放 80 端口的 HTTP 服务
│
▼ AI Agent 意图解析
    提取：query = 'country="CN" && port="80" && protocol="http"'
    约束：max_assets = 1000, verify_alive = true
│
▼ Tool Call 1: get_quota_status()
    返回：FOFA 余额 1500, Hunter 余额 8000, ZoomEye 余额 200
│
▼ Tool Call 2: estimate_query_cost(query, engines=[...])
    预估：约 12,000 条结果，需截断到 1000 条
    成本：Hunter API ≈ 5 币, FOFA API ≈ 10 币
    建议：使用 Hunter 为主，FOFA 为辅
│
▼ Tool Call 3: search_assets(...)
│
    ▼ UniMap Server 接收请求
        │
        ▼ AuthManager 检查认证状态
        │   ├── FOFA: API Key 有效 ✓, 浏览器已登录 ✓
        │   ├── Hunter: API Key 有效 ✓, 浏览器已登录 ✓
        │   └── 选择：API 模式（配额充足）
        │
        ▼ QueryRouter 路由决策
        │   ├── 主通道：API 查询（Hunter + FOFA）
        │   ├── 执行方式：并行查询
        │   └── 降级策略：API 失败时切换到浏览器模式
        │
        ▼ 执行查询
        │   ├── APIExecutor.Search(Hunter) → 856 条
        │   ├── APIExecutor.Search(FOFA)   → 743 条
        │   └── Merger.Merge() → 去重后 982 条
        │
        ▼ AssetVerifier.VerifyBatch(982 条)
        │   ├── 并发验证（100 并发）
        │   ├── TCP 连接测试
        │   ├── 协议识别（HTTP Banner 抓取）
        │   └── 标注置信度
        │
        ▼ AnnotationEngine.Annotate()
        │   ├── 时间标注：数据新鲜度评估
        │   ├── 可信度标注：多引擎交叉验证
        │   └── 风险标注：暴露服务风险评估
        │
        ▼ 返回结果给 Skill
            ├─ 结构化数据（856 条存活资产）
            ├─ 标注信息（时间、可信度、风险）
            ├─ 统计摘要
            └─ 配额消耗更新（Hunter -5 币, FOFA -8 币）

▼ AI Agent 结果处理
    分析数据、提取关键信息
    │
    └─ 回复用户：
       "找到 856 个存活的国内 HTTP 80 端口服务。
        Top 5 国家分布：...
        风险提示：发现 45 个高风险资产（存在登录页面暴露）
        点击查看详细列表..."
```

---

## 五、统一资产数据结构

```json
{
    "id": "asset_fofa_1.2.3.4_80",
    "ip": "1.2.3.4",
    "port": 80,
    "protocol": "http",
    "host": "example.com",
    "title": "Login Page",
    "server": "nginx/1.18",
    "status_code": 200,
    "banner": "HTTP/1.1 200 OK\r\nServer: nginx/1.18...",
    
    "source": "fofa",
    "sources": ["fofa", "hunter"],
    "query_id": "q_20260507_001",
    
    "discovery_time": "2026-04-15T10:30:00Z",
    "last_seen": "2026-05-06T08:00:00Z",
    "verified_time": "2026-05-07T10:30:05Z",
    "time_gap_days": 22,
    
    "verification": {
        "status": "open",
        "confidence": 0.95,
        "current_status": "open",
        "original_status": "open",
        "status_changed": false,
        "response_time_ms": 45,
        "service": "nginx",
        "version": "1.18.0",
        "fingerprint": "nginx-1.18.0-http"
    },
    
    "annotations": {
        "is_expired": false,
        "risk_level": "medium",
        "risk_factors": ["exposed_http_service"],
        "geo": {
            "country": "CN",
            "province": "Beijing",
            "city": "Beijing",
            "lat": 39.9042,
            "lon": 116.4074
        },
        "tags": ["web_server", "chinese", "nginx"]
    },
    
    "screenshot": {
        "path": "/screenshots/q001_fofa.png",
        "captured_at": "2026-05-07T10:30:06Z"
    }
}
```

---

## 六、实施风险与应对策略

### 6.1 技术风险

| 风险 | 影响 | 应对策略 |
|------|------|---------|
| **验证器资源消耗** | 大量并发验证占用 CPU/网络连接 | 动态并发控制、验证结果缓存、增量验证策略 |
| **触发目标安全机制** | IP 被封禁、触发 IDS/IPS | 速率限制、代理池轮换、行为随机化 |
| **Cookie 失效** | 浏览器模式不可用 | 自动续期机制、降级到 API 模式、用户通知 |
| **引擎 API 变更** | 适配器失效 | 版本适配、监控告警、插件热更新 |
| **配额耗尽** | 服务中断 | 配额预警、自动切换免费引擎、查询排队 |

### 6.2 架构风险

| 风险 | 影响 | 应对策略 |
|------|------|---------|
| **Skill 与 Server 耦合** | 失去独立部署灵活性 | 严格 API 契约、版本协商机制、向后兼容 |
| **数据存储扩展性** | 资产数据量快速增长 | 分表策略、冷热数据分离、归档策略 |
| **验证结果时效性** | 数据过时导致误判 | TTL 机制、定期复验、时间标注 |
| **多租户隔离** | 配额和认证数据混乱 | 租户 ID 隔离、加密存储、权限管理 |

### 6.3 安全风险

| 风险 | 影响 | 应对策略 |
|------|------|---------|
| **Cookie/Key 泄露** | 用户账号被盗用 | 加密存储、内存安全、访问审计 |
| **验证流量特征** | 被识别为扫描行为 | 随机化间隔、指纹模拟、合法 User-Agent |
| **结果数据滥用** | 用于恶意目的 | 查询审计、用户实名认证、合规审查 |

---

## 七、实施路线图

### Phase 1：基础架构重构（2-3 周）
- [x] 引擎适配器抽象化（插件化注册） — `internal/engine/adapter.go`, `fofa.go`, `hunter.go`, `zoomeye.go`, `quake.go`
- [x] 认证管理器重构（统一 Cookie/API Key 管理）— `internal/auth/v2_auth.go`
- [x] 查询路由器实现（API/浏览器智能路由）— `internal/router/query.go`
- [x] 统一数据模型和标注引擎 — `internal/model/v2_asset.go`, `internal/annotator/engine.go`

### Phase 2：验证与标注系统（2 周）
- [x] 端口验证器实现（TCP/HTTP/TLS 探针）— `internal/verifier/port.go`
- [x] 验证结果缓存和 TTL 管理 — `internal/verifier/cache.go`
- [x] 标注引擎实现（时间/可信度/风险标注）— `internal/annotator/engine.go`
- [x] 数据质量评估算法 — `internal/verifier/port.go` (协议识别), `internal/annotator/engine.go` (风险标注)

### Phase 3：AI Skill 开发（2 周）
- [x] Skill 框架搭建（TypeScript）— `skills/unimap-cyber-recon/`
- [x] 配额管理模块 — `skills/unimap-cyber-recon/src/quota-manager.ts`
- [x] 认证协调器 — `skills/unimap-cyber-recon/src/auth-coordinator.ts`
- [x] 查询决策引擎 — `skills/unimap-cyber-recon/src/query-decision.ts`
- [x] MCP 协议集成 — `skills/unimap-cyber-recon/src/index.ts`

### Phase 4：集成与优化（1-2 周）
- [x] API 标准化和文档 — `docs/API.md`
- [ ] Web UI 降级为配置管理界面
- [x] CLI 工具增强 — `cmd/unimap-cli/main.go`
- [x] 性能优化和压力测试 — 并发验证器池、缓存机制
- [ ] 安全审计和加固

### Phase 5：测试与上线（1 周）
- [ ] AI 调用测试（多 Agent 平台）
- [x] 配额系统测试 — `skills/unimap-cyber-recon/src/quota-manager.ts`
- [ ] 验证准确率测试
- [x] 集成测试和 E2E 测试 — `internal/engine/registry_test.go`, `internal/verifier/cache_test.go`, `internal/annotator/engine_test.go`
- [ ] 灰度发布

---

## 八、关键指标和评估标准

### 8.1 验证准确率
- 端口状态准确率：>95%
- 协议识别准确率：>90%
- 置信度评估偏差：<10%

### 8.2 系统性能
- 单次查询响应时间：<30s（1000 资产）
- 验证吞吐量：>100 ports/s
- 并发查询支持：>10 路

### 8.3 AI 集成
- Tool 调用成功率：>98%
- 配额预估准确率：>90%
- 认证状态检测准确率：>95%

---

## 九、关键设计决策

| 决策点 | 方案 | 原因 |
|--------|------|------|
| Skill 实现语言 | 独立（TypeScript） | 不依赖 Go，与 AI 生态兼容 |
| 配额管理位置 | Skill 层 | AI 需要配额来做决策 |
| 认证管理位置 | Skill 层 + Server 层 | Skill 检查状态，Server 执行代理 |
| Server 职责 | 只负责查询执行 | 不关心配额、不关心决策逻辑 |
| AI 过登录墙 | Server 代理执行 | 利用已登录的浏览器 |
| 数据验证 | 验证器 + 标注引擎 | 解决搜索引擎数据滞后问题 |
| 引擎拓展 | YAML 配置 + 插件机制 | 快速适配新引擎 |

---

## 十、总结

本方案将 UniMap 从"查询工具"升级为"AI 驱动的网络空间认知代理"。

**核心设计原则：**
1. **AI 是指挥者，系统是执行者** — Skill 做决策，Server 做执行
2. **数据真实性至上** — 通过存活验证和标注解决搜索引擎数据滞后
3. **认证体验优先** — 解决 AI 过登录墙痛点
4. **可扩展性** — 引擎插件化、查询通道可配置、配额可定制
5. **工程化思维** — 验证器缓存、速率限制、降级策略、容错机制

**交付物：**
- Go Server：认证代理、查询执行、验证标注服务
- TypeScript Skill：配额管理、认证协调、查询决策
- 统一 API：供各种 AI Agent 调用
