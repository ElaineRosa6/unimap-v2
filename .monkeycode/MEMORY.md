# 用户指令记忆

本文件记录了用户的指令、偏好和教导，用于在未来的交互中提供参考。

## 格式

### 用户指令条目
用户指令条目应遵循以下格式：

[用户指令摘要]
- Date: [YYYY-MM-DD]
- Context: [提及的场景或时间]
- Instructions:
  - [用户教导或指示的内容，逐行描述]

### 项目知识条目
Agent 在任务执行过程中发现的条目应遵循以下格式：

[项目知识摘要]
- Date: [YYYY-MM-DD]
- Context: Agent 在执行 [具体任务描述] 时发现
- Category: [代码结构|代码模式|代码生成|构建方法|测试方法|依赖关系|环境配置]
- Instructions:
  - [具体的知识点，逐行描述]

## 去重策略
- 添加新条目前，检查是否存在相似或相同的指令
- 若发现重复，跳过新条目或与已有条目合并
- 合并时，更新上下文或日期信息
- 这有助于避免冗余条目，保持记忆文件整洁

## 条目

[UniMap 当前构建入口缺失]
- Date: 2026-05-11
- Context: Agent 在执行 UniMap v2 实现评估时发现
- Category: 构建方法
- Instructions:
  - 当前仓库的 `build.sh` 和 `Dockerfile` 都依赖 `./cmd/unimap-web`，但仓库没有 `cmd/` 目录和 `func main` 入口；后续构建修复应优先补齐或调整主程序入口。

[UniMap v2 与 v1 查询链路并存]
- Date: 2026-05-11
- Context: Agent 在执行 UniMap v2 实现评估时发现
- Category: 代码结构
- Instructions:
  - 当前项目同时存在 `internal/engine/*` 的 v2 引擎接口和 `internal/adapter/*`、`internal/core/unimap/*`、`internal/plugin/*` 的 v1/UQL 链路；按 v2 文档推进时应优先收敛到 LLM 生成引擎原生查询、Go 执行查询的结构。

[MCP Server 与 Skill 层桥接适配器]
- Date: 2026-05-15
- Context: Agent 在执行 MCP Server 挂载到主路由时发现
- Category: 代码结构
- Instructions:
  - `web/skill_adapters.go` 中实现了 `queryServiceAdapter`、`quotaManagerAdapter`、`engineRegistryAdapter` 三个桥接适配器，将 `V2QueryService` 和 `EngineRegistry` 接口适配到 `skill.QueryService`/`skill.QuotaManager`/`skill.EngineRegistry` 接口；后续如需在 MCP 层增加新的 Skill，需同时在此文件中补充对应适配器。

[V2 引擎适配器地理信息字段提取]
- Date: 2026-05-15
- Context: Agent 在修复 V2QueryService 字段映射 TODO 时发现
- Category: 代码模式
- Instructions:
  - 各 v2 引擎适配器（fofa/hunter/quake/zoomeye/shodan）将地理信息（country/region/city/asn/org/isp）放入 `asset.Extra` map，`V2QueryService` 通过 `extractStringFromExtra()` 辅助函数统一提取；新增适配器时应遵循此约定，在 `Extra` 中使用一致的 key 名。

[UniMap v2 认证模式实现]
- Date: 2026-06-09
- Context: Agent 在实施 UniMap v2 引擎适配器重构时实现
- Category: 代码模式
- Instructions:
  - 所有引擎适配器（fofa/hunter/quake/zoomeye）支持三种认证模式：API Key、Cookie、浏览器自动登录
  - API Key 模式：使用付费 API，消耗配额
  - Cookie 模式：使用网页版免费额度，不消耗配额，需要手动获取 Cookie
  - 浏览器模式：使用 chromedp 自动登录获取 Cookie，免费使用网页版额度
  - 认证模式优先级：api_key > cookies > browser_auth
  - Cookie 模式使用网页版 API 端点，与 API Key 模式使用不同的端点

[UniMap v2 与 uncover 的核心区别]
- Date: 2026-06-09
- Context: Agent 在分析项目定位时发现
- Category: 代码结构
- Instructions:
  - uncover：需要付费 API Key，不支持 Cookie/浏览器模式
  - UniMap v2：支持 Cookie/浏览器模式，可免费使用网页版额度
  - UniMap 的核心价值是绕过登录墙，让 AI Agent 能够免费使用搜索引擎
  - 项目定位：AI Agent 的网络空间资产侦察 Skill

[ProjectDiscovery 工具集成计划]
- Date: 2026-06-09
- Context: Agent 在制定集成计划时发现
- Category: 构建方法
- Instructions:
  - 当前 pdtools 模块使用 CLI 调用方式
  - 后续计划集成 Go 库：subfinder、naabu、httpx、nuclei、dnsx、uncover、tlsx、mapcidr、cdncheck
  - 集成计划文档：docs/PDTOOLS_INTEGRATION_PLAN.md
  - 优先级：subfinder > naabu > httpx > nuclei
