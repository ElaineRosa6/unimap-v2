# UniMap v2 架构设计

## 项目定位

UniMap v2 是 AI Agent 的网络空间资产侦察 Skill，专注于：
- 绕过登录墙，让 AI Agent 调用搜索引擎 API
- 集成 ProjectDiscovery 工具生态，提供全面的信息收集能力
- 支持红队自动化信息收集流程

## 系统架构

```
┌─────────────────────────────────────────────────────────────┐
│                     AI Agent Layer                          │
│         (Cursor / Claude / ChatGPT / 自定义 Agent)          │
│         职责：意图理解、查询生成、结果分析                    │
└───────────────────────────┬─────────────────────────────────┘
                            │ Skill Tool Calls
                            ▼
┌─────────────────────────────────────────────────────────────┐
│                   Skill Layer (TypeScript)                   │
│         职责：API 调用、配额管理、认证协调                    │
└───────────────────────────┬─────────────────────────────────┘
                            │ HTTP API
                            ▼
┌─────────────────────────────────────────────────────────────┐
│                 Service Layer (Go)                           │
│  ┌──────────────┐  ┌──────────────┐  ┌──────────────┐      │
│  │ Engine Layer │  │  ICP Layer   │  │  PD Tools    │      │
│  │ FOFA/Hunter  │  │  备案查询    │  │ subfinder    │      │
│  │ ZoomEye/     │  │  (自定义API) │  │ naabu/httpx  │      │
│  │ Quake/Shodan │  │              │  │ nuclei(可选) │      │
│  └──────────────┘  └──────────────┘  └──────────────┘      │
│                            │                                │
│                    ┌───────┴───────┐                        │
│                    │  Proxy Layer  │                        │
│                    │  HTTP/SOCKS5  │                        │
│                    └───────────────┘                        │
└─────────────────────────────────────────────────────────────┘
```

## 核心模块

### 1. Engine Layer (搜索引擎适配层)

路径：`internal/engine/`（2026-08-01 从 adapter/ 迁移）

职责：
- 接收 AI Agent 生成的原生引擎查询
- 处理各引擎 API 鉴权、请求、分页
- 结果归一化为统一资产模型
- ip:port 基础去重

支持引擎：
| 引擎 | API | Cookie | 状态 |
|------|-----|--------|------|
| FOFA | ✓ | ✓ | 已实现 |
| Hunter | ✓ | ✓ | 已实现 |
| ZoomEye | ✓ | ✓ | 已实现 |
| Quake | ✓ | ✓ | 已实现 |
| Shodan | ✓ | - | 已实现 |

接口设计：
```go
// adapter.EngineAdapter - 简化的适配器接口
type EngineAdapter interface {
    Name() string
    Search(query string, page, pageSize int) (*model.EngineResult, error)
    Normalize(raw *model.EngineResult) ([]model.UnifiedAsset, error)
    GetQuota() (*model.QuotaInfo, error)
    IsWebOnly() bool
}
```

> **架构简化**：AI Agent 直接生成各搜索引擎的原生查询语法，无需中间翻译层。适配器只负责执行搜索和标准化返回结果。

### 2. ICP Layer (备案查询层)

路径：`internal/icp/`

职责：
- 调用用户自定义的 ICP 查询 API
- 返回域名备案信息

配置：
```yaml
icp:
  enabled: true
  api_url: "https://api.example.com/icp"
  api_key: "${ICP_API_KEY}"
  timeout: 30
```

### 3. PD Tools Layer (ProjectDiscovery 工具集成)

路径：`internal/pdtools/`

职责：
- 通过 CLI 调用 ProjectDiscovery 工具
- 统一输出格式
- 代理支持

集成工具：
| 工具 | 功能 | 必需 |
|------|------|------|
| subfinder | 子域名枚举 | 是 |
| naabu | 端口扫描 | 是 |
| httpx | HTTP 探测 | 是 |
| nuclei | 漏洞扫描 | 否 (可选) |

调用方式：
```go
type PDTool interface {
    Name() string
    IsAvailable() bool
    Run(ctx context.Context, opts ToolOptions) (*ToolResult, error)
}
```

### 4. Proxy Layer (代理层)

路径：`internal/proxy/`

职责：
- 统一代理配置管理
- 支持 HTTP/SOCKS5
- 按工具/引擎分别配置

配置：
```yaml
proxy:
  enabled: true
  http: "http://127.0.0.1:7890"
  socks5: "socks5://127.0.0.1:7891"
  engines:
    fofa: "http://proxy1:8080"
    hunter: "http://proxy2:8080"
  pdtools:
    subfinder: "socks5://proxy:1080"
    naabu: "socks5://proxy:1080"
```

## 数据流

### 搜索引擎查询
```
AI Agent → search_assets(原生查询) → Skill → /api/v2/query
  → UnifiedService → Adapter Layer → 原生 API 请求 → 结果归一化 → 返回
```

> AI Agent 直接生成引擎原生查询（如 `ip="1.2.3.4" port="80"`），无需中间翻译

### ICP 备案查询
```
AI Agent → query_icp(domain) → Skill → /api/v2/icp
  → ICP Layer → 自定义 API → 返回
```

### 子域名发现
```
AI Agent → discover_subdomains(domain) → Skill → /api/v2/pdtools/subfinder
  → PD Tools → subfinder CLI → 结果解析 → 返回
```

### 端口扫描
```
AI Agent → scan_ports(target) → Skill → /api/v2/pdtools/naabu
  → PD Tools → naabu CLI → 结果解析 → 返回
```

## 目录结构

```
unimap-v2/
├── cmd/
│   └── unimap-web/              # Web 服务入口
├── internal/
│   ├── engine/                  # 搜索引擎适配层（原 adapter/，已迁移）
│   ├── annotator/               # 资产标注
│   ├── auth/                    # 认证管理
│   ├── config/                  # 配置管理（拆分为 config/defaults/validation/env）
│   ├── engine/                  # 搜索引擎元数据定义
│   ├── icp/                     # ICP 备案查询
│   ├── logger/                  # 日志管理
│   ├── metrics/                 # Prometheus 指标
│   ├── model/                   # 数据模型
│   ├── pdtools/                 # ProjectDiscovery 工具集成
│   ├── plugin/                  # 插件系统
│   ├── proxy/                   # 代理管理
│   ├── service/                 # 服务层（UnifiedService）
│   ├── skill/                   # Skill API Server（原 MCP Server，已重命名）
│   └── utils/                   # 工具函数（缓存/熔断器/工作池等）
├── web/
│   ├── api/v2/                  # v2 API handlers
│   ├── templates/               # HTML 模板
│   └── server.go                # Web 服务器
├── configs/
│   └── config.clean.yaml        # 配置文件
└── docs/
    └── ARCHITECTURE.md          # 本文档
```

## 移除的模块

以下模块已移除，不再维护：
- 截图系统 (screenshot/)
- 篡改检测 (tamper/)
- 定时任务 (scheduler/)
- 分布式节点 (distributed/)
- 告警系统 (alerting/)
- CLI/GUI 入口

## 设计原则

1. **AI Agent 负责智能** - 查询生成、引擎选择、结果分析由 AI Agent 完成
2. **Go 服务负责执行** - API 调用、认证、限流、结果归一化由 Go 服务完成
3. **无翻译层** - AI Agent 直接生成引擎原生查询，适配器只负责执行
4. **CLI 调用外部工具** - ProjectDiscovery 工具通过 CLI 集成，降低耦合
5. **代理统一管理** - 所有外部请求通过代理层，支持灵活配置
6. **可选功能独立** - nuclei 等非核心功能可选开启
