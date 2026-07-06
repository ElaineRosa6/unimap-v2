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

[UniMap v2 构建入口缺失 - 未解决]
- Date: 2026-05-11 (发现) / 2026-06-11 (验证仍存在)
- Context: Agent 在执行 UniMap v2 实现审查时发现，截至 2026-06-11 仍未修复
- Category: 构建方法
- Instructions:
  - 仓库仍缺少 `cmd/` 目录和 `func main` 入口，`build.sh` 和 `Dockerfile` 依赖 `./cmd/unimap-web` 但对应文件不存在。
  - 实现审查文档（.monkeycode/docs/unimap-v2-implementation-review.md）声称已修复，但实际未提交到仓库。

[UniMap v1/UQL 链路已废弃]
- Date: 2026-05-14 (废弃) / 2026-05-11 (初始发现)
- Context: Agent 在执行 v2 收敛推进时完成
- Category: 代码结构
- Instructions:
  - v1/UQL 相关组件（parser.go, UQLNode, UQLAST, EnginePlugin.Translate, QueryRouter.Decide）已添加 DEPRECATED 注释。
  - `V2QueryService` 完全不依赖 UQL 组件，支持 native queries map 和 single query with engines 两种格式。
  - 迁移计划文档：`.monkeycode/docs/v1-v2-migration-plan.md`。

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

[UniMap v2 GitHub 仓库与认证]
- Date: 2026-06-11
- Context: Agent 在执行 git 操作时发现
- Category: 环境配置
- Instructions:
  - 仓库地址：`https://github.com/ElaineRosa6/unimap-v2.git`（私有仓库）
  - 使用 `gh auth` 进行认证，建议执行 `gh auth setup-git` 配置 Git 凭证
  - 活跃分支：main、260509-refactor-unimap-v2-implementation、master

[UniMap v2 v2 API 已接通]
- Date: 2026-05-14
- Context: Agent 在执行 v2 收敛推进时完成
- Category: 代码结构
- Instructions:
  - v2 API handler 已实现并与真实 `QueryAppService` 集成
  - 端点：`POST /api/v2/query`、`POST /api/v2/query/sync`
  - 主路由中已正确注册 `/api/v2/*` 路由
  - Skill 客户端已更新：`/api/v1/search` → `/api/v2/query`

[UniMap v2 项目完成度]
- Date: 2026-05-14
- Context: Agent 在执行阶段性进度报告时评估
- Category: 代码结构
- Instructions:
  - 当前完成度约 70%
  - 已完成：v2 引擎适配器（5个）、数据模型、v2 查询服务、Web 服务器、截图系统、调度器、Tamper 检测、分布式节点
  - 待完善：测试覆盖率、文档一致性、Shodan 引擎完善
  - 阶段性报告：docs/PHASE_PROGRESS_REPORT.md
