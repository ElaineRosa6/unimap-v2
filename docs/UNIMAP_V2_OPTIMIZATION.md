# UniMap v2.0 架构优化与实施计划

> **历史规划文档**：用于保留设计决策背景；当前实现状态以 `README.md` 与 `memory/MEMORY.md` 为准。

> **版本**: 3.0
> **日期**: 2026-05-09
> **状态**: 规划中
> **定位**: 供 LLM Agent 调用的网络空间资产查询技能（Skill）
> **核心原则**: UniMap 不做智能，LLM 做智能。UniMap 是执行层，不是决策层。

---

## 一、项目定位

### 1.1 UniMap 是什么

UniMap v2.0 是一个**技能（Skill）**，不是模型。

```
用户: "帮我查一下 example.com 开放了哪些端口"
  │
  ▼
LLM (Claude / mimo / qwen)  ← 智能层：理解意图，决定策略
  │
  ├─ 调用 get_capabilities()   → 获取引擎能力
  ├─ 调用 get_quota()          → 检查配额
  ├─ 决定: 用 FOFA + Hunter, comprehensive 模式
  ├─ 调用 search_assets(...)   → 执行查询
  │
  ▼
UniMap Server (Go)             ← 执行层：调引擎，验端口，标数据
  │
  ▼
返回结构化结果 + 可靠性评分
  │
  ▼
LLM 解读结果，回复用户
```

**智能在 LLM 侧**：自然语言理解、查询策略、引擎选择、结果解读——这些都是 LLM 的能力（mimo-v2.5、qwen3.5、Claude 等），不是 UniMap 的功能。

**价值在 UniMap 侧**：解决认证墙、多引擎聚合、端口验证、数据标注、结果去重——这些是 LLM 自己做不到的。

### 1.2 与 unimap-icp-hunter 的区别

| 维度 | unimap-icp-hunter | unimap-v2 |
|------|-------------------|-----------|
| 使用方式 | 人工操作 Web UI | LLM Agent 通过 Skill 调用 |
| 查询构建 | 用户手动输入 | LLM 生成引擎原生语法 |
| 引擎选择 | 用户手动勾选 | LLM 根据 capabilities 决策 |
| 结果处理 | 直接展示原始数据 | 验证 + 标注 + 可靠性评分 |
| 智能所在 | 无 | LLM（外部） |

### 1.3 当前问题

项目已完成基础框架，但存在架构分裂和定位偏差：

#### 架构问题

| ID | 问题 | 严重度 |
|----|------|--------|
| A-01 | v1/v2 引擎接口分裂，`model.EngineAdapter` 与 `engine.EngineAdapter` 不兼容 | Critical |
| A-02 | `EngineOrchestrator`(v1) 与 `QueryRouter`(v2) 各自独立，核心流程未打通 | Critical |
| A-03 | 存在 UQL AST 数据结构但无实现——这个方向本身就不对，LLM 直接生成引擎语法 | Critical |
| A-04 | Gray Release 孤立运行，未接入实际路由 | High |
| A-05 | `go.mod` 声明 `go 1.26`，版本不存在 | Critical |
| A-06 | 缺少 Skill 层（MCP tool / Claude Code skill），LLM 无法调用 | Critical |

#### 安全问题

| ID | 问题 | 严重度 |
|----|------|--------|
| S-01 | 默认凭据 `admin/admin` 自动创建并打印到 stdout | Critical |
| S-02 | Admin Token 明文输出到 stdout | Critical |
| S-03 | WebSocket 认证：adminToken 为空时跳过认证 | Critical |
| S-04 | API Key 通过 URL 查询参数传递 | High |
| S-05 | 认证信息存入 HTTP Header 而非 context | High |
| S-06 | 热更新配置替换指针无锁保护 | High |
| S-07 | 敏感端点使用 OptionalAPIKey，无强制认证 | High |
| S-08 | 配置验证失败 fallback 到默认值而非终止 | High |
| S-09 | 配置文件权限 0644 | Medium |
| S-10 | CSP 包含 `unsafe-hashes` | High |

#### 并发与性能问题

| ID | 问题 | 严重度 |
|----|------|--------|
| P-01 | `UpdateLastUsed` 每次请求写磁盘 | High |
| P-02 | 锁内执行文件 I/O | High |
| P-03 | `ValidateAPIKey` 线性扫描 O(n) | Medium |
| P-04 | 告警 goroutine 无 WaitGroup | High |
| P-05 | BridgeService 使用 `context.Background()` | High |
| P-06 | cleanup goroutine 无 WaitGroup | Medium |

#### 代码质量问题

| ID | 问题 | 严重度 |
|----|------|--------|
| Q-01 | `NewServer()` ~335 行巨型函数 | Medium |
| Q-02 | 5 个截图方法重复错误处理 | Medium |
| Q-03 | `ai_accuracy_test.go` 全部 t.Skip | Medium |
| Q-04 | `isMockBridgeClient()` 始终返回 false | Low |
| Q-05 | 69 个路由手动注册，不校验 HTTP Method | Low |
| Q-06 | SHA-256 无 salt 哈希 API Key | Medium |
| Q-07 | `saveToStorage` 静默忽略错误 | Medium |

---

## 二、架构设计

### 2.1 分层图

```
┌─────────────────────────────────────────────────────────┐
│  Skill 层 (TypeScript / MCP Tool)                       │
│  ┌───────────────────────────────────────────────────┐  │
│  │ search_assets / get_capabilities / get_quota /    │  │
│  │ verify_assets / manage_auth / ...                 │  │
│  │                                                   │  │
│  │ 职责: 向 LLM 暴露结构化 Tool，不含智能逻辑         │  │
│  │ LLM 自行决定: 用哪个引擎、什么查询、什么模式        │  │
│  └───────────────────────────────────────────────────┘  │
│                        │ HTTP/WS                        │
├────────────────────────┼────────────────────────────────┤
│  Server 层 (Go)        ▼                                │
│  ┌───────────────────────────────────────────────────┐  │
│  │  Web API + WebSocket                              │  │
│  └───────────┬───────────────────────────────────────┘  │
│              │                                          │
│  ┌───────────▼───────────────────────────────────────┐  │
│  │  Executor (接收结构化查询，并行执行，返回结果)       │  │
│  └───────────┬───────────────────────────────────────┘  │
│              │                                          │
│  ┌───────────▼──────────┐  ┌─────────────────────────┐  │
│  │ ResultProcessor      │  │ Verifier (端口验证)      │  │
│  │ 去重+合并+可靠性评分  │  │ 协议识别+指纹匹配        │  │
│  └──────────────────────┘  └─────────────────────────┘  │
│  ┌──────────────────────┐  ┌─────────────────────────┐  │
│  │ Annotator            │  │ Auth Manager            │  │
│  │ 风险评估+时间标注     │  │ Cookie+APIKey+加密存储   │  │
│  └──────────────────────┘  └─────────────────────────┘  │
│              │                                          │
│  ┌───────────▼───────────────────────────────────────┐  │
│  │  Engine Adapters (统一接口: FOFA/Hunter/Quake/...) │  │
│  └──────────────────────────────────────────────────┘  │
│              │                                          │
│  ┌───────────▼───────────────────────────────────────┐  │
│  │  Models + Config + Logger                         │  │
│  └──────────────────────────────────────────────────┘  │
└─────────────────────────────────────────────────────────┘
```

### 2.2 职责边界

| 职责 | 归属 | 说明 |
|------|------|------|
| 自然语言理解 | LLM | "查 example.com 端口" -> 知道要查什么 |
| 查询语法生成 | LLM | 生成 `domain="example.com"` (FOFA) / `domain:"example.com"` (Hunter) |
| 引擎选择 | LLM | 根据 capabilities 和配额决定用哪些引擎 |
| 查询模式选择 | LLM | 根据用户需求选 comprehensive / balanced |
| 结果解读 | LLM | "发现 3 个高风险资产" 的自然语言报告 |
| 引擎 API 调用 | UniMap Server | HTTP 请求、认证、限流、重试 |
| 端口验证 | UniMap Server | TCP 连接、协议识别 |
| 数据标注 | UniMap Server | 可靠性评分、风险评估、时间标注 |
| 结果去重合并 | UniMap Server | ip:port 去重、多源聚合 |
| 认证管理 | UniMap Server | Cookie 加密存储、API Key 管理 |

### 2.3 查询模式（QueryMode）

QueryMode 不是给 LLM 做决策用的，而是**服务端执行约束**。LLM 选择模式，服务端执行约束：

```go
type QueryMode string

const (
    ModeComprehensive QueryMode = "comprehensive" // 查询所有已认证引擎
    ModeSelective     QueryMode = "selective"     // 仅查询指定引擎
)

type ModeConfig struct {
    MinEngines  int           // 最少引擎数（comprehensive 下为 0=全部）
    CrossVerify bool          // 是否要求交叉验证
    Timeout     time.Duration
}

var DefaultModeConfigs = map[QueryMode]ModeConfig{
    ModeComprehensive: {MinEngines: 0, CrossVerify: true, Timeout: 120 * time.Second},
    ModeSelective:     {MinEngines: 1, CrossVerify: false, Timeout: 30 * time.Second},
}
```

- `comprehensive`：LLM 不指定引擎，服务端查询所有已认证引擎
- `selective`：LLM 指定引擎列表，服务端仅查询指定引擎

LLM 根据用户意图自行选择模式。服务端只负责执行约束（如 comprehensive 模式下不会裁剪引擎）。

### 2.4 数据可靠性分层

```
L3 (最高) - 3+ 引擎交叉验证 + 端口实时验证 + 历史一致
L2 (高)   - 2 引擎交叉验证 + 端口实时验证
L1 (中)   - 单引擎 + 端口实时验证
L0 (低)   - 单引擎 + 未验证
```

可靠性评分由服务端计算，LLM 可据此判断数据可信度。用户可设置 `min_reliability` 过滤低质量结果。

### 2.5 统一引擎接口

消除 v1/v2 分裂。统一接口在 `internal/engine/`：

```go
type EngineAdapter interface {
    Name() string
    Meta() EngineMeta

    Authenticate(ctx context.Context) error
    IsAuthenticated() bool

    // 查询：接收引擎原生语法（由 LLM 生成）
    Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error)

    GetQuota(ctx context.Context) (*QuotaStatus, error)

    // 能力声明：供 LLM 通过 get_capabilities 了解引擎特性
    Capabilities() EngineCapabilities
}

type EngineCapabilities struct {
    Name           string            // "fofa"
    QuerySyntax    string            // "ip=\"1.2.3.4\" && port=\"80\""
    SupportedFields []string         // ["ip", "port", "domain", "title", ...]
    Strengths      []string          // ["ip_search", "cert_search"]
    RateLimit      RateLimitConfig
    CostModel      CostModel
}

type SearchOptions struct {
    MaxAssets int
    Page      int
    PageSize  int
}
```

注意：没有 `Translate` 方法。LLM 直接生成各引擎的原生查询语法，不需要中间翻译层。

---

## 三、Skill 层设计

### 3.1 Skill 定义

UniMap Skill 以 Claude Code Skill / MCP Tool 形式暴露给 LLM。每个 Tool 有明确的输入输出 Schema。

```
skills/unimap-skill/
├── SKILL.md                          # Skill 描述，LLM 通过此了解能力
├── knowledge/
│   ├── engine_syntax.md              # 各引擎查询语法详解（从现有 adapter 的 Translate 方法提取）
│   └── engine_syntax_examples.json   # 结构化语法示例（供 get_capabilities 返回）
├── tools/
│   ├── search_assets.ts              # 核心查询
│   ├── get_capabilities.ts           # 引擎能力发现（含语法示例）
│   ├── get_quota.ts                  # 配额查询
│   ├── verify_assets.ts              # 端口验证
│   ├── manage_auth.ts                # 认证管理
│   └── get_query_status.ts           # 异步查询状态
└── client.ts                         # UniMap Server HTTP 客户端
```

### 3.2 引擎语法知识库

LLM 不天然知道各引擎的查询语法差异。Skill 层内置语法知识，来源是现有 adapter 的 `Translate` 方法中蕴含的语法映射规则。

**知识来源**：从 `internal/adapter/` 各引擎的 `Translate()` 方法中提取语法规则，转化为 LLM 可理解的文档。

示例（`knowledge/engine_syntax.md` 片段）：

```markdown
## FOFA 查询语法

查询通过 base64 编码传递。语法使用 `&&` (AND) 和 `||` (OR)。

### 字段
- ip: IP 地址，支持 CIDR。`ip="1.2.3.4"`, `ip="192.168.1.0/24"`
- port: 端口号。`port="80"`
- protocol: 协议。`protocol="http"`
- domain: 域名。`domain="example.com"`
- host: 主机名。`host="example.com"`
- title: 页面标题。`title="登录"`
- server: Web 服务器。`server="nginx"`
- header: HTTP 头。`header="application/json"`
- country: 国家代码。`country="CN"`
- cert: 证书信息。`cert="example.com"`
- body: 页面内容。`body="admin"`

### 组合
- AND: `ip="1.2.3.4" && port="80"`
- OR: `ip="1.2.3.4" || ip="5.6.7.8"`
- 组合: `(ip="1.2.3.4" || ip="5.6.7.8") && port="80"`

### 注意事项
- 查询会被 base64 编码后通过 qbase64 参数传递
- email 和 key 作为认证参数

## Hunter 查询语法

语法使用 `AND` / `OR` 关键字，字段用 `:` 分隔。

### 字段
- ip: IP 地址。`ip:"1.2.3.4"`, `ip:"192.168.1.0/24"`
- port: 端口号。`port:80`
- domain: 域名。`domain:"example.com"`
- title: 页面标题。`title:"登录"`
- header: HTTP 头。`header:"application/json"`
- body: 页面内容。`body:"admin"`
- status_code: HTTP 状态码。`status_code:200`
- country: 国家代码。`country:"CN"`

### 组合
- AND: `ip:"1.2.3.4" AND port:80`
- OR: `ip:"1.2.3.4" OR ip:"5.6.7.8"`
- 组合: `(ip:"1.2.3.4" OR ip:"5.6.7.8") AND port:80`

## Quake 查询语法

语法使用 `AND` / `OR`，字段用 `:` 分隔。

### 字段
- ip: IP 地址。`ip:"1.2.3.4"`
- port: 端口号。`port:80`
- service: 服务名。`service:"http"`
- domain: 域名。`domain:"example.com"`
- title: 页面标题。`title:"登录"`
- country: 国家。`country:"China"`

### 注意事项
- 支持时间范围过滤
- 认证通过 X-QuakeToken Header

## Zoomeye 查询语法

### 字段
- ip: IP 地址。`ip:1.2.3.4`
- port: 端口号。`port:80`
- service: 服务名。`service:http`
- hostname: 主机名。`hostname:example.com`
- title: 页面标题。`title:登录`
- country: 国家代码。`country:CN`

### 注意事项
- 语法较简洁，字段和值用 `:` 直接连接
- 支持 CIDR 表示法
```

`get_capabilities` Tool 返回时，每个引擎附带上述语法摘要和典型示例，确保 LLM 每次调用都有准确的语法参考。

### 3.2 Tool Schema

#### search_assets

```json
{
  "name": "search_assets",
  "description": "查询网络空间资产。支持多引擎并行查询、端口验证、可靠性评分。",
  "parameters": {
    "type": "object",
    "properties": {
      "queries": {
        "type": "array",
        "description": "引擎查询列表。每项指定引擎名和该引擎的原生查询语法。",
        "items": {
          "type": "object",
          "properties": {
            "engine": { "type": "string", "description": "引擎名: fofa, hunter, quake, zoomeye, shodan" },
            "query":  { "type": "string", "description": "该引擎的原生查询语法" }
          },
          "required": ["engine", "query"]
        }
      },
      "mode": {
        "type": "string",
        "enum": ["comprehensive", "selective"],
        "description": "comprehensive=查询所有已认证引擎(忽略queries中的engine)；selective=仅查询queries中指定的引擎"
      },
      "max_assets": { "type": "integer", "default": 1000 },
      "verify_alive": { "type": "boolean", "default": false, "description": "是否进行端口存活验证" },
      "min_reliability": { "type": "integer", "enum": [0,1,2,3], "default": 0, "description": "最低可靠性等级" }
    },
    "required": ["mode"]
  }
}
```

#### get_capabilities

```json
{
  "name": "get_capabilities",
  "description": "获取所有引擎的能力描述、查询语法、支持字段、配额状态。用于决定查询策略。",
  "parameters": { "type": "object", "properties": {} }
}
```

返回示例（每个引擎附带语法摘要 + 典型查询示例）：
```json
{
  "engines": [
    {
      "name": "fofa",
      "authenticated": true,
      "query_syntax": {
        "operators": "&& (AND), || (OR)",
        "fields": ["ip", "port", "protocol", "domain", "host", "title", "server", "header", "country", "cert", "body"],
        "field_format": "field=\"value\"",
        "example_simple": "ip=\"1.2.3.4\"",
        "example_combined": "ip=\"1.2.3.4\" && port=\"80\"",
        "example_complex": "(ip=\"192.168.1.0/24\" || domain=\"*.example.com\") && port=\"443\"",
        "notes": "查询会自动 base64 编码。支持 CIDR。"
      },
      "strengths": ["ip_search", "cert_search", "large_dataset"],
      "rate_limit": { "qps": 5, "per_day": 10000 },
      "cost": { "per_query": 1.0, "per_asset": 0.1, "balance": 1500 }
    },
    {
      "name": "hunter",
      "authenticated": true,
      "query_syntax": {
        "operators": "AND, OR",
        "fields": ["ip", "port", "domain", "title", "header", "body", "status_code", "country"],
        "field_format": "field:\"value\"",
        "example_simple": "ip:\"1.2.3.4\"",
        "example_combined": "ip:\"1.2.3.4\" AND port:80",
        "example_complex": "(ip:\"192.168.1.0/24\" OR domain:\"*.example.com\") AND port:443",
        "notes": "端口号不需要引号。支持 CIDR。"
      },
      "strengths": ["domain_search", "fresh_data"],
      "rate_limit": { "qps": 10, "per_day": 5000 },
      "cost": { "per_query": 0.5, "per_asset": 0.05, "balance": 8000 }
    }
  ]
}
```

#### verify_assets

```json
{
  "name": "verify_assets",
  "description": "对已有资产列表进行端口存活验证和协议识别。",
  "parameters": {
    "type": "object",
    "properties": {
      "assets": {
        "type": "array",
        "items": {
          "type": "object",
          "properties": {
            "ip": { "type": "string" },
            "port": { "type": "integer" }
          }
        }
      },
      "strategy": {
        "type": "string",
        "enum": ["quick", "full", "deep"],
        "default": "full"
      }
    },
    "required": ["assets"]
  }
}
```

### 3.3 LLM 使用流程示例

```
用户: "帮我查一下 example.com 开放了哪些端口，要可靠的结果"

LLM 思考: 需要全面查询 + 验证，选择 comprehensive 模式

LLM 调用: get_capabilities()
  → 获取 FOFA/Hunter/Quake 的查询语法和配额

LLM 调用: search_assets({
    mode: "comprehensive",
    queries: [
      { engine: "fofa", query: "domain=\"example.com\"" },
      { engine: "hunter", query: "domain:\"example.com\"" }
    ],
    verify_alive: true,
    min_reliability: 2
  })
  → UniMap Server 查询所有引擎，去重，验证，标注可靠性
  → 返回结构化结果，每个资产带 reliability 字段

LLM 解读结果:
  "example.com 开放了以下端口:
   - 80 (HTTP, nginx/1.18) — 可靠性 L3 (3 引擎验证)
   - 443 (HTTPS, nginx/1.18) — 可靠性 L3
   - 8080 (HTTP, Apache) — 可靠性 L1 (单引擎，已验证存活)
   - 3306 (MySQL) — 可靠性 L2 (2 引擎验证，已验证存活)，⚠️ 数据库端口暴露"
```

---

## 四、Server 层设计

### 4.1 执行器（Executor）

执行器接收结构化查询指令，并行调用引擎，返回原始结果。不做路由决策——路由决策由 LLM 通过 Skill 层完成。

```go
// internal/executor/executor.go

type Executor struct {
    registry  engine.Registry
    processor *ResultProcessor
    verifier  *verifier.PortVerifier
    annotator *annotator.AnnotationEngine
}

type ExecuteRequest struct {
    Queries        []EngineQuery   // 指定引擎 + 查询
    Mode           QueryMode       // comprehensive 或 selective
    MaxAssets      int
    VerifyAlive    bool
    MinReliability ReliabilityLevel
}

type EngineQuery struct {
    Engine string
    Query  string           // 引擎原生语法，由 LLM 生成
}

type ExecuteResponse struct {
    Assets      []*ProcessedAsset
    Stats       *ExecuteStats
    EngineStats map[string]*EngineResultStats
}

func (e *Executor) Execute(ctx context.Context, req *ExecuteRequest) (*ExecuteResponse, error) {
    // 1. 根据 Mode 确定实际查询列表
    queries := e.resolveQueries(req)

    // 2. 并行执行引擎查询
    rawResults := e.executeParallel(ctx, queries)

    // 3. 去重 + 合并 + 可靠性评分
    merged := e.processor.Process(rawResults)

    // 4. 端口验证
    if req.VerifyAlive {
        merged = e.verifier.VerifyBatch(ctx, merged)
    }

    // 5. 资产标注
    merged = e.annotator.AnnotateBatch(merged)

    // 6. 按可靠性过滤
    if req.MinReliability > 0 {
        merged = e.processor.FilterByReliability(merged, req.MinReliability)
    }

    return &ExecuteResponse{Assets: merged, Stats: e.buildStats(rawResults, merged)}, nil
}

// resolveQueries: comprehensive 模式下合并用户指定引擎和所有已认证引擎
func (e *Executor) resolveQueries(req *ExecuteRequest) []EngineQuery {
    if req.Mode == ModeSelective {
        return req.Queries
    }
    // comprehensive: 查询所有已认证引擎，合并用户指定的查询
    allEngines := e.registry.ListAuthenticated()
    queries := make([]EngineQuery, 0, len(allEngines))
    userQueries := make(map[string]string)
    for _, q := range req.Queries {
        userQueries[q.Engine] = q.Query
    }
    for _, name := range allEngines {
        if q, ok := userQueries[name]; ok {
            queries = append(queries, EngineQuery{Engine: name, Query: q})
        }
        // 没有用户查询的引擎不参与（LLM 需要提供每个引擎的查询语法）
    }
    return queries
}
```

### 4.2 Web API

```go
// web/router_v2.go

// POST /api/v2/search — 核心查询端点
// GET  /api/v2/capabilities — 引擎能力发现
// GET  /api/v2/quota — 配额查询
// POST /api/v2/verify — 端口验证
// POST /api/v2/auth/{engine}/apikey — 设置 API Key
// POST /api/v2/auth/{engine}/cookies — 设置 Cookie
// GET  /api/v2/auth/status — 认证状态
// GET  /api/v2/search/{id}/status — 异步查询状态
```

### 4.3 结果处理器与可靠性

```go
// internal/processor/processor.go

type ReliabilityLevel int

const (
    ReliabilityL0 ReliabilityLevel = iota // 单引擎，未验证
    ReliabilityL1                         // 单引擎 + 端口验证
    ReliabilityL2                         // 2 引擎交叉验证 + 端口验证
    ReliabilityL3                         // 3+ 引擎交叉验证 + 端口验证 + 历史一致
)

type ProcessedAsset struct {
    *model.Asset
    Reliability  ReliabilityLevel `json:"reliability"`
    SourceCount  int              `json:"source_count"`
    Verified     bool             `json:"verified"`
}
```

---

## 五、实施计划

### 阶段 0：基础清理与安全修复

**目标**：消除阻塞后续开发的技术债和安全漏洞
**前置依赖**：无

| 序号 | 任务 | 问题 ID | 涉及文件 |
|------|------|---------|---------|
| 0.1 | 修复 go.mod `go 1.26` -> `go 1.24` | A-05 | `go.mod` |
| 0.2 | 移除默认凭据自动生成，强制首次配置 | S-01 | `internal/config/config.go` |
| 0.3 | Admin Token 写入文件(0600) 而非 stdout | S-02 | `internal/config/config.go` |
| 0.4 | WebSocket 认证：adminToken 为空时限制绑定 127.0.0.1 | S-03 | `web/server.go` |
| 0.5 | 配置验证失败终止启动，不 fallback | S-08 | `internal/config/config.go` |
| 0.6 | 配置文件权限 0600 | S-09 | `internal/config/config.go` |
| 0.7 | 认证信息改用 context.WithValue | S-05 | `internal/auth/middleware.go` |
| 0.8 | 热更新配置使用 atomic.Pointer | S-06 | `internal/config/hot_update.go` |
| 0.9 | 禁用 URL 参数传递 API Key | S-04 | `internal/auth/middleware.go` |

**验收**：`go build ./...` 通过，`gosec ./...` 无 Critical

---

### 阶段 1：引擎接口统一

**目标**：消除 v1/v2 分裂，建立单一引擎抽象
**前置依赖**：阶段 0

| 序号 | 任务 | 问题 ID | 涉及文件 |
|------|------|---------|---------|
| 1.1 | 定义统一 EngineAdapter + EngineCapabilities + SearchOptions | A-01 | `internal/engine/adapter.go` |
| 1.2 | 定义统一 SearchResult/ProcessedAsset | A-01 | `internal/engine/types.go` |
| 1.3 | 迁移 FOFA 适配器（Search 接收原生语法） | A-01 | `internal/engine/fofa.go` |
| 1.4 | 迁移 Hunter 适配器 | A-01 | `internal/engine/hunter.go` |
| 1.5 | 迁移 Quake 适配器 | A-01 | `internal/engine/quake.go` |
| 1.6 | 迁移 Zoomeye 适配器 | A-01 | `internal/engine/zoomeye.go` |
| 1.7 | 迁移 Shodan 适配器 | A-01 | `internal/engine/shodan.go` |
| 1.8 | 实现 EngineRegistry | A-01 | `internal/engine/registry.go` |
| 1.9 | 废弃 `internal/adapter/` 和 `internal/model/unimap.go` 中旧接口 | A-01 | 删除/清理 |
| 1.10 | 更新 service 层 | A-02 | `internal/service/` |

**验收**：所有引擎通过统一接口注册调用，`go test ./internal/engine/...` 通过

**风险控制**：1.3-1.7 逐个迁移，1.9 在全部完成后执行。

---

### 阶段 2：执行器与结果处理

**目标**：实现结构化查询执行、去重合并、可靠性评分
**前置依赖**：阶段 1

| 序号 | 任务 | 涉及文件 |
|------|------|---------|
| 2.1 | 定义 QueryMode + ModeConfig | `internal/executor/mode.go` |
| 2.2 | 定义 ReliabilityLevel + ProcessedAsset | `internal/processor/types.go` |
| 2.3 | 实现 Executor（并行执行 + 模式解析） | `internal/executor/executor.go` |
| 2.4 | 实现 ResultProcessor（去重 + 合并 + 可靠性计算） | `internal/processor/processor.go` |
| 2.5 | 实现交叉验证逻辑 | `internal/processor/cross_verify.go` |
| 2.6 | 实现 FilterByReliability | `internal/processor/filter.go` |
| 2.7 | 重写 Annotator 为可配置规则引擎 | `internal/annotator/engine.go` |
| 2.8 | 集成 PortVerifier 到执行流程 | `internal/executor/executor.go` |
| 2.9 | 端到端集成测试 | `internal/executor/*_test.go` |

**验收**：
- `Execute()` 完成 查询->去重->验证->标注->返回 全流程
- comprehensive 模式查询所有已认证引擎
- selective 模式仅查询指定引擎
- 可靠性 L0-L3 正确计算

---

### 阶段 3：Web API v2

**目标**：暴露结构化 API 供 Skill 层调用
**前置依赖**：阶段 2

| 序号 | 任务 | 涉及文件 |
|------|------|---------|
| 3.1 | 实现 `POST /api/v2/search` | `web/v2_search_handler.go` |
| 3.2 | 实现 `GET /api/v2/capabilities` | `web/v2_capability_handler.go` |
| 3.3 | 实现 `GET /api/v2/quota` | `web/v2_quota_handler.go` |
| 3.4 | 实现 `POST /api/v2/verify` | `web/v2_verify_handler.go` |
| 3.5 | 实现认证管理端点 | `web/v2_auth_handler.go` |
| 3.6 | 结构化错误码（error_code + suggestion） | `web/error_codes.go` |
| 3.7 | v2 路由注册 + 中间件 | `web/router_v2.go` |
| 3.8 | API 文档 | `docs/API.md` |

**验收**：所有 v2 端点可用，错误响应含 error_code + suggestion

---

### 阶段 4：Skill 层

**目标**：创建 Claude Code Skill / MCP Tool，让 LLM 能调用 UniMap
**前置依赖**：阶段 3

| 序号 | 任务 | 涉及文件 |
|------|------|---------|
| 4.1 | 设计 SKILL.md（Skill 描述，LLM 通过此了解能力） | `skills/unimap-skill/SKILL.md` |
| 4.2 | 实现 UniMap Server HTTP 客户端 | `skills/unimap-skill/client.ts` |
| 4.3 | 实现 search_assets Tool | `skills/unimap-skill/tools/search_assets.ts` |
| 4.4 | 实现 get_capabilities Tool | `skills/unimap-skill/tools/get_capabilities.ts` |
| 4.5 | 实现 get_quota Tool | `skills/unimap-skill/tools/get_quota.ts` |
| 4.6 | 实现 verify_assets Tool | `skills/unimap-skill/tools/verify_assets.ts` |
| 4.7 | 实现 manage_auth Tool | `skills/unimap-skill/tools/manage_auth.ts` |
| 4.8 | Skill 集成测试（模拟 LLM 调用） | `skills/unimap-skill/tests/` |

**验收**：LLM 通过 Skill 能完成完整查询流程：发现能力 -> 检查配额 -> 执行查询 -> 返回结果

---

### 阶段 5：工程加固

**目标**：修复剩余代码质量和并发问题
**前置依赖**：可与阶段 2-4 并行

| 序号 | 任务 | 问题 ID | 涉及文件 |
|------|------|---------|---------|
| 5.1 | 敏感端点改用 RequireAPIKey | S-07 | `web/router.go` |
| 5.2 | UpdateLastUsed 批量持久化 | P-01 | `internal/auth/api_key.go` |
| 5.3 | I/O 移出锁外 | P-02 | `internal/auth/api_key.go` |
| 5.4 | ValidateAPIKey 改用 map O(1) | P-03 | `internal/auth/api_key.go` |
| 5.5 | API Key 哈希改用 HMAC+salt | Q-06 | `internal/auth/api_key.go` |
| 5.6 | saveToStorage 记录错误日志 | Q-07 | `internal/auth/api_key.go` |
| 5.7 | 告警 goroutine 添加 WaitGroup | P-04 | `internal/alerting/manager.go` |
| 5.8 | BridgeService 可取消 context | P-05 | `web/server.go` |
| 5.9 | cleanup goroutine 添加 WaitGroup | P-06 | `web/server.go` |
| 5.10 | 移除 CSP unsafe-hashes | S-10 | `web/server.go` |
| 5.11 | 拆分 NewServer | Q-01 | `web/server.go` |
| 5.12 | 提取截图重复错误处理 | Q-02 | `internal/screenshot/` |
| 5.13 | 路由按功能域分组 | Q-05 | `web/router.go` |
| 5.14 | 实现或移除 isMockBridgeClient | Q-04 | `internal/screenshot/router.go` |

---

## 六、阶段依赖总览

```
阶段 0 (基础清理 + 安全修复)
  │
  ▼
阶段 1 (引擎接口统一)
  │
  ▼
阶段 2 (执行器 + 结果处理)
  │
  ├──────────────────────┐
  ▼                      ▼
阶段 3 (Web API v2)    阶段 5 (工程加固，可并行)
  │
  ▼
阶段 4 (Skill 层)
```

**关键路径**：0 -> 1 -> 2 -> 3 -> 4
**可并行**：阶段 5 可与阶段 2-4 并行

---

## 七、风险与缓解

| 风险 | 影响 | 缓解 |
|------|------|------|
| 引擎接口统一期间 v1 不可用 | 用户无法查询 | 逐引擎迁移，保持 v1 fallback |
| LLM 不了解引擎查询语法 | 查询失败 | get_capabilities 返回详细语法说明和示例 |
| LLM 选择引擎不当 | 资产遗漏 | comprehensive 模式作为安全网 |
| Skill 层 TypeScript 环境依赖 | 部署复杂 | Skill 可选，HTTP API 独立可用 |
| 安全修复影响现有部署 | 兼容性 | 提供首次启动向导和迁移文档 |

---

## 八、验收标准总览

| 阶段 | 核心验收指标 |
|------|-------------|
| 0 | `go build` 通过，`gosec` 无 Critical |
| 1 | 统一接口，所有引擎注册调用正常 |
| 2 | Execute 全流程可用，可靠性分层正确 |
| 3 | v2 API 端点全部可用，错误码规范 |
| 4 | LLM 通过 Skill 完成发现->查询->验证->结果解读 |
| 5 | 并发问题修复，代码质量提升 |

---

## 九、明确排除

1. **不做 UQL / 中间查询语言** — LLM 直接生成引擎原生语法
2. **不做 Go 侧 AI 路由** — LLM 自己决定用哪些引擎
3. **不做 NLP / 语义理解** — 这是 LLM 的能力
4. **不做实时流式推送** — WebSocket 仅用于进度通知
5. **不做指纹级深度去重** — 基于 ip:port 去重
6. **不做引擎 API 代理** — 不替用户管理引擎账户
