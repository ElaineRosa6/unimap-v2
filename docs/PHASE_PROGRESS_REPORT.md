# UniMap v2 阶段性进度报告

> **历史快照（2026-05-14）**：后续已完成引擎统一、Executor、Skill API、配额、资产验证、凭据管理和结果持久化。当前状态与实施顺序以 [`NEXT_STEPS_20260802.md`](NEXT_STEPS_20260802.md)、`README.md`、`docs/API.md` 和 `memory/MEMORY.md` 为准。

> 生成日期: 2026-05-14
> 基准提交: c394cf2
> 项目完成度: ~70%

---

## 项目定位

**UniMap v2.0 — AI 驱动的网络安全资产认知代理**

聚合 FOFA、Hunter、Quake、ZoomEye 等网络空间搜索引擎，通过 AI 理解用户意图、自动生成原生查询语法、智能选择引擎，返回统一、去重、验证、标注的资产结果。

架构理念：**LLM 提供智能**（理解意图、生成原生查询语法、选引擎），**UniMap 提供执行**（认证、API 调用、端口验证、去重、标注）。

---

## 已完成模块

### 1. v2 引擎适配器层

| 文件 | 状态 |
|------|------|
| `internal/engine/adapter.go` | ✅ 统一 `EngineAdapter` 接口 + `EngineRegistry` |
| `internal/engine/fofa.go` | ✅ 已迁移 v2，原生查询语法 |
| `internal/engine/hunter.go` | ✅ 已迁移 v2，原生查询语法 |
| `internal/engine/quake.go` | ✅ 已迁移 v2，原生查询语法 |
| `internal/engine/zoomeye.go` | ✅ 已迁移 v2，原生查询语法 |

### 2. 数据模型

| 文件 | 状态 |
|------|------|
| `internal/model/unimap.go` | ✅ `UnifiedAsset`、`EngineQuery`、`EngineResult`、`QuotaInfo` |
| `internal/model/v2_asset.go` | ✅ `Asset` + `Verification` + `Annotation` + `GeoInfo` + `ScreenshotInfo` |

### 3. v2 查询服务 & API

| 文件 | 状态 |
|------|------|
| `internal/service/v2_query_service.go` | ✅ `ExecuteNativeQuery()` 多引擎并行查询 |
| `web/api/v2/handlers.go` | ✅ `POST /api/v2/query`、`POST /api/v2/query/sync` |
| `web/api/v2/response.go` | ✅ v2 统一响应格式 |

### 4. Web 服务器 & 路由

| 文件 | 状态 |
|------|------|
| `web/server.go` | ✅ 70+ 路由，完整 Server 结构体 |
| `web/router.go` | ✅ 集中式路由注册 + 限流 + API Key 认证 |
| `web/middleware_auth.go` | ✅ 安全中间件栈（CSP、HSTS、CORS、审计日志等） |

### 5. 截图系统

| 文件 | 状态 |
|------|------|
| `internal/screenshot/` | ✅ CDP 提供器 + Chrome Extension 桥接 |
|  | ✅ 截图路由（auto/fallback 模式） |
|  | ✅ 批量截图、DOM 选择器、健康探测 |

### 6. 定时调度器

| 文件 | 状态 |
|------|------|
| `internal/scheduler/` | ✅ Cron 调度 + 20+ 任务类型 |
|  | 查询、截图、Tamper 检测、Cookie 验证、配额监控、端口扫描、清理、告警汇总等 |

### 7. Tamper 检测系统

| 文件 | 状态 |
|------|------|
| `internal/tamper/` | ✅ 完整系统 |
|  | 检测器（49KB）、脚本分析、SEO 检测、恶意检测、规则库、白名单、动态阈值 |

### 8. 分布式节点

| 文件 | 状态 |
|------|------|
| `internal/distributed/` | ✅ 节点注册、任务队列、故障转移、快照管理 |

### 9. 告警系统

| 文件 | 状态 |
|------|------|
| `internal/alerting/` | ✅ 告警管理器 + 日志/Webhook 多渠道 |

### 10. 端口验证器

| 文件 | 状态 |
|------|------|
| `internal/verifier/port.go` | ✅ TCP 连接、HTTP 探测、TLS 探测 |
|  | ✅ 协议识别（正则匹配）、验证缓存 |

### 11. 标注引擎

| 文件 | 状态 |
|------|------|
| `internal/annotator/engine.go` | ✅ 时间、置信度、风险、关联标注 |

### 12. 认证系统

| 文件 | 状态 |
|------|------|
| `internal/auth/api_key.go` | ✅ API Key 管理（SHA-256 哈希） |
| `internal/auth/middleware.go` | ✅ 认证中间件、权限系统 |

### 13. 配置系统

| 文件 | 状态 |
|------|------|
| `internal/config/config.go` | ✅ YAML 配置 + 环境变量替换 |
| `internal/config/hot_update.go` | ✅ 配置热更新（文件监听 + 原子指针） |

### 14. Skill & MCP 框架

| 文件 | 状态 |
|------|------|
| `internal/skill/skill.go` | ✅ `Skill` 接口 + QuerySkill/QuotaSkill/EngineSkill |
| `internal/skill/mcp_server.go` | ✅ MCP Server（/mcp/v1/tools、/execute、/call、/schema） |
| `skills/unimap-cyber-recon/` | ✅ TypeScript Skill SDK |
|  | ✅ `UniMapSkill` 类 + `QuotaManager` + `AuthCoordinator` + `QueryDecisionEngine` |

### 15. 基础设施

| 文件 | 状态 |
|------|------|
| `internal/utils/concurrent.go` | ✅ WorkerPool、Semaphore、并发工具 |
| `internal/utils/cache/` | ✅ 内存缓存 + Redis 策略 |
| `internal/utils/circuit_breaker.go` | ✅ 熔断器 |
| `internal/utils/http_client.go` | ✅ HTTP 客户端 + 重试 |
| `internal/utils/resource_pool.go` | ✅ 资源池、对象池 |
| `internal/utils/degradation.go` | ✅ 降级策略 |
| `internal/utils/shutdown.go` | ✅ 优雅关闭 |

---

## 部分完成

| 模块 | 问题 | 文件 |
|------|------|------|
| **配额 API 端点** | 返回 "not implemented yet" | `web/api/v2/handlers.go:119-135` |
| **字段映射** | CountryCode/Region/City/ASN/ISP/Headers 从 `Extra` 映射 TODO | `internal/service/v2_query_service.go:106-113` |
| **Shodan 适配器** | 仅有 v1 版本，v2 未实现 | `internal/adapter/shodan.go`（v1） |
| **QueryRouter** | `Decide()` 标记废弃，`QueryExecutor` 未接入 v2 主查询路径 | `internal/router/query.go` |
| **结果处理器** | 缺少 L0-L3 可靠性评分、`FilterByReliability()` | 无独立 `processor/` 包 |
| **MCP Server 挂载** | 已构建但未挂载到主路由 | `web/router.go` 未引用 |
| **Uptime 接口** | 硬编码占位符 | `web/server.go:1021` |

---

## 仅规划（未实现）

| 模块 | 计划内容 |
|------|----------|
| **Executor 包** | 完整执行器 + 处理器/验证器/标注器流水线 |
| **可靠性评分 L0-L3** | 定义在优化文档中，未编码 |
| **异步查询 + 进度** | WebSocket 基础已有，缺少正式进度端点 |
| **认证管理端点** | `POST /api/v2/auth/{engine}/apikey` 等 |
| **能力查询端点** | `GET /api/v2/capabilities` 完整引擎能力 |
| **资产验证端点** | `POST /api/v2/verify` |
| **路由预览端点** | `GET /api/v2/route/preview` |
| **Swagger/OpenAPI 文档** | 标记 "planned" |
| **结构化错误码** | `error_code + suggestion` 格式 |
| **Phase 5 工程加固** | HMAC+salt API Key、批量持久化、O(1) 验证、CSP 修复等 |

---

## 已知风险

1. **双引擎接口共存** — v1（UQL 翻译）和 v2（原生查询）同时存在，最终需统一到 v2
2. **v2 查询绕过 QueryRouter** — `V2QueryService.ExecuteNativeQuery` 自己做并行执行，`QueryExecutor` 成了孤儿代码
3. **Shodan 适配器缺失** — v2 引擎列表中无 Shodan

---

## 最新进展

### 2026-05-13 代码审查修复

修复 7 个 P0/P1/P2 问题：
- `WorkerPool.Wait()` 双 close 保护
- `ErrFull` 一致性修复
- `atomic.Pointer` 竞态修复
- WebSocket goroutine panic 恢复
- `Semaphore.ReleaseN()` 使用 `Broadcast()`
- `RateLimiter.Wait()` 用 `time.After` 替代忙等待
- `Server.queryWG` WaitGroup 添加

### 2026-05-13 v2 核心实现

- 完成 v2 原生引擎查询执行
- 新增 MCP Server 框架
- 新增 TypeScript Skill SDK

### 2026-05-09 优化阶段

- 实施 Phase 0-5 优化
- 安全加固、Web UI 降级、AI 准确性测试、灰度发布机制

---

## 下一步建议

1. **Phase 2**：实现 Executor 包 + 结果处理器（可靠性评分、去重增强）
2. **Phase 3**：补齐配额 API、能力查询、资产验证端点
3. **Phase 4**：MCP Server 接入主路由，端到端联调
4. **Phase 5**：工程加固（API Key HMAC、批量持久化、CSP 修复）
5. **统一引擎接口**：清理 v1 UQL 路径，统一到 v2 原生查询
