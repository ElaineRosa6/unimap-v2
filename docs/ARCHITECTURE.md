# UniMap v2 架构设计

> 当前架构基线：2026-12-07（`main`，Go `1.26.11`，已同步推送 `origin/main`）。早期 UQL 移除与历史方案见 [archive/README.md](archive/README.md)。

## 定位与边界

UniMap v2 是面向 AI Agent 的网络空间资产侦察执行服务：AI Agent 负责生成各引擎原生查询，UniMap 负责认证、配额短路、并行执行、去重、可靠性、验证、标注、缓存与持久化。浏览器自动化、截图与人工操作平台继续由 UniMap v1 承担。

## 统一查询管线

```text
HTTP API / Standard MCP / Skill REST compatibility / CLI
                     │
                     ▼
             V2QueryService facade
       ┌─────────────┼──────────────┐
       │             │              │
    Cache       ResultStore     Route Preview
       │             │          (no network)
       └─────────────┼──────────────┘
                     ▼
                  Executor
                     ▼
              EngineRegistry
      FOFA / Hunter / Quake / Shodan / ZoomEye / Censys / DayDayMap
                     ▼
     ResultProcessor → PortVerifier → AnnotationEngine
                     ▼
       Unified assets + L0-L3 + per-engine stats
```

`V2QueryService` 是唯一应用层查询 facade。`/api/v2/query`、`/api/v2/search`、Skill `query_assets` 和 `unimap-cli` 均通过它进入同一个 `Executor`。缓存命中发生在远端认证、配额和搜索之前；只有非缓存执行写入结果快照。

### 工作流模式

| 模式 | 引擎 | 端口验证 | 标注 | PDTools |
|---|---|---|---|---|
| passive | 全部指定引擎 | 按请求可选 | 否 | 否 |
| active | 全部指定引擎 | 是 | 是 | 否 |
| aggressive | 全部指定引擎 | 是 | 是 | 是 |
| stealth | 排序后的首个引擎 | 否 | 否 | 否 |

端口验证只有开关，没有深度档位：任何一种模式打开验证后走的都是同一条 TCP 连接加协议探测路径。
不要按“quick/full/deep”去预期不同强度的探测，那些档位从未实现。

## 核心模块

| 路径 | 职责 |
|---|---|
| `internal/service/` | 统一查询 facade、缓存、结果持久化、异步任务与路由预览 |
| `internal/executor/` | 四种模式、引擎执行、Processor/Verifier/Annotator/PDTools 管线 |
| `internal/engine/` | 七台空间引擎 API 适配、标准化、配额和代理 |
| `internal/processor/` | IP:Port 去重、字段合并、L0-L3 可靠性 |
| `internal/verifier/` | TCP、HTTP、TLS 与服务指纹验证 |
| `internal/annotator/` | 新鲜度、风险、交叉验证与地理标注 |
| `internal/credentials/` | AES-256-GCM 凭据文件、热替换与重启恢复 |
| `internal/auth/` | API Key 哈希/HMAC 校验和 `api:read`/`api:execute`/`api:scan`/`api:write`/`admin` 权限 |
| `internal/skill/` | Skill 描述、参数校验与执行 facade；提供 `/skill/v1/` 及 `/mcp/v1/` REST |
| `internal/mcpserver/` | 基于官方 SDK 的标准 MCP Streamable HTTP 适配；复用同一 Skill Registry |
| `internal/pdtools/` | 外部 ProjectDiscovery CLI 检测、调用与工作流 |
| `internal/browser/` | 用本机 Chrome/Edge 抓取渲染后 DOM（登录态在浏览器 profile 里，v2 不碰 Cookie） |
| `internal/reachability/` | 域名可达性验证（Mode 9.3–9.5）：DNS、HTTP(S)、页面类型与重点标签，不需要凭据 |
| `internal/fengniao/` | 企业工商与风险维度查询（风鸟/Riskbird）：模糊搜索定主体、逐维度取数、多 Key 槽位轮换、尽调方案 |
| `internal/aiqicha/` | 解析爱企查公司详情页内嵌的 `window.pageData`：只读页面自带的公开字段，不发请求 |
| `internal/github/` | GitHub 搜索五通道（代码/提交/仓库/用户/issue）：代码搜索必须鉴权、其余四条匿名可用；按账号轮换 token，限流与缺凭据按独立 outcome 返回；不抓网页、不碰 Cookie |
| `internal/dork/` | 按用途分组的 dork 语料与渲染规则：模板自写并声明依赖算子，服务端不发任何搜索请求 |
| `internal/evidence/` | 搜索命中线索回填存储：按 URL 去重，保留历次 sighting 与来源时间 |
| `internal/recon/` | 实体扩展工作流：种子 → ICP → DNS（系统解析器 + 可选 subfinder / dnsx）→ 引擎 → 关联推断，分阶段证据链、保守预算与运行记录 |
| `web/api/v2/` | REST DTO、权限分组、同步/异步查询、验证和管理端点 |
| `cmd/unimap-web/` | 8449 Web 服务入口 |
| `cmd/unimap-cli/` | 查询、引擎、配额、PDTools 与 API Key 引导工具 |

## 认证与数据

- 引擎凭据：七台空间搜索引擎都只走官方 API Key/PAT 通道。
- 服务鉴权：`Authorization: Bearer` 或 `X-API-Key`，按 4 类普通权限 scope（`api:read`、`api:execute`、`api:scan`、`api:write`）+ `admin` 分路由；`/verify`、`/reachability/check`、`/pdtools/*` 与主动扫描工作流强制 `api:scan`。
- 凭据持久化：AES-256-GCM；主密钥使用环境变量或权限受限的独立 key 文件。
- 查询持久化：非缓存查询写入权限受限 JSON 快照，受保留天数和最大条数限制。
- 错误输出：结构化错误码；URL、Key 和远端错误均经过脱敏。

## 其他执行面

- 异步查询：`POST /api/v2/query/async` 创建任务，任务支持状态、进度事件、超时和取消。
- 路由预览：`GET|POST /api/v2/route/preview` 仅读取本地 Registry/Meta，不发起认证、配额或搜索请求。
- 标准 MCP：`/mcp` 由官方 MCP SDK 提供 Streamable HTTP，会话与工具发现复用已启用 Skill；基础调用按 `api:execute` 鉴权，`check_reachability`、主动 `query_assets` 及启用主动探测时的 `expand_entity` 另需 `api:scan`。
- Skill 兼容面：`/skill/v1/*` 是稳定 REST 接口，`/mcp/v1/*` 保留为旧版 REST 映射，不与标准 `/mcp` 混用。
- OpenAPI：规范源文件为 `docs/openapi.yaml`，编译进二进制并由 `/openapi.yaml` 提供。
- ICP/PDTools：经独立 API 进入相应 client/manager，不绕过服务鉴权。

## 部署

生产镜像使用 Go `1.26.11`（`golang:1.26.11-alpine`）多阶段构建、Alpine 运行时、非 root 用户、8449 健康检查和只读根文件系统兼容布局。`/app/data` 保存 API Key、加密引擎凭据和结果快照。`scripts/verify-docker.ps1` 执行构建、非 root、健康、只读根、凭据/结果重启恢复及自动回滚验收。

## 设计原则

1. AI 负责查询智能，服务负责可验证执行。语法由调用方生成，所以服务必须先把语法交给它：`get_engine_info` 与 `/api/v2/capabilities` 同源发布每个引擎的运算符、字段写法、引号规则与三条示例，`query_assets` 的工具说明直接指向 `get_engine_info`。
2. 所有查询入口共享同一 facade 与 Executor，不保留第二套生产执行器。
3. 缓存、配额和持久化各执行一次，避免重复远端调用或重复扣额。
4. 真实引擎按“非空通过、零结果通过、预期受限、未配置”记录，不把认证成功等同于搜索成功。
5. 历史文档保留证据；README、API、本文和 `CURRENT_STATUS.md` 是当前事实入口，带日期的旧验收记录不代表当前在线状态。
