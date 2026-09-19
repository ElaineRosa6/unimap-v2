> **Claude Code 项目记忆同步说明**
> 
> 本项目的完整 Claude Code 会话记忆同时保存在 C 盘客户端目录：
> 
> ```
> C:\Users\ljw\.claude\projects\D--Project-Go-project-unimap-v2\memory
> ```

## 当前状态（2026-08-02）

### 项目概况
- 模块：`github.com/ElaineRosa6/unimap-v2`，Go 1.25.7
- 定位：AI Agent 网络空间资产侦察 Skill（API 查询 + PDTools + Skill API）
- 入口：`cmd/unimap-web`（主服务 :8449）+ `cmd/unimap-cli`（CLI 工具）
- 代码量：~18,000 行 Go（不含测试），37 个包
- 分支：`audit-remediation/merge-asset-info-refactor`，10 个提交

### 已完成
- 引擎适配器从 `internal/adapter` 迁移到 `internal/engine`，旧目录已删除
- `unified_service.go` 已删除，由 `v2_query_service.go` 替代（含查询缓存 + 配额检查）
- 4 种工作流模式接通 executor：passive/active/aggressive/stealth
  - passive: 仅引擎查询
  - active: 引擎查询 + 快速端口验证 + 风险标注
  - aggressive: 全量验证 + 标注 + PDTools (subfinder)
  - stealth: 单引擎、无验证、最小足迹
- PortVerifier 和 AnnotationEngine 已接入 executor 管线
- `/api/v2/verify` 已接入 PortVerifier，返回真实端口状态、置信度、响应时间和服务指纹
- 引擎凭据写入接口已接通 AES-256-GCM 加密存储，并热替换运行中适配器
- ~~Cookie 支持 TTL 生命周期管理；FOFA 浏览器 Cookie 模式已接通~~（2026-09-19 按决议移除：五家空间搜索引擎只保留官方 API Key 通道）
- 查询结果支持权限受限 JSON 快照、保留天数与最大记录数控制
- MCP Server 重命名为 Skill API（`/skill/v1/` 主路由，`/mcp/v1/` 向后兼容）
- Skill API 路由加 API Key 鉴权
- PDTools 安装检测（`CheckInstallation`）+ 按模式工具可用性查询
- 引擎适配器新增 `SetProxy` 接口，`Registry.SetProxyAll` 批量设置
- 结构化错误码（`internal/error/codes.go`，15 种 ErrorCode + HTTP 映射）
- E2E 管线测试（mock FOFA server，passive/active/service 三条路径）
- CLI 入口（`cmd/unimap-cli`：engines/tools/quota 子命令 + 直接查询）
- TS skill 包已删除（与 Go 服务断开）
- Dockerfile 更新（端口 8449，移除 Chromium，非 root，health check）
- `.gitignore` 清理（.gocache/.mimocode/.monkeycode/.audit-results 不再追踪）
- `go test -race ./...` 37 包全绿，`go vet` 通过
- 当前功能分支已 fast-forward 合入本地 `main`（未推送远端）
- API、Skill 与 CLI 已统一进入 `V2QueryService -> Executor` 管线，旧 `internal/router` 已删除
- 异步查询、路由预览、OpenAPI 3.1、Apache-2.0 与 Docker 发布验收脚本已补齐
- 测试配置使用 `t.TempDir()`，已删除会被测试反复污染的 `internal/config/test.yaml`
- Docker 真实验收通过：镜像内 UID 100、health=healthy、只读根文件系统、加密凭据与结果快照重启恢复

### 真实引擎结论
- FOFA、Hunter：API 非空资产完整通过
- Quake：V1 浏览器/Extension 通道完整通过；按架构边界继续由 V1 管理浏览器会话
- Shodan、ZoomEye：认证通过，搜索因当前账户权限/额度预期受限

### 架构
```
cmd/unimap-web/          主服务入口 (:8449)
cmd/unimap-cli/          CLI 工具
internal/
  engine/                引擎适配器 (fofa/hunter/quake/shodan/zoomeye)
  executor/              工作流执行器 (4 种模式)
  processor/             结果去重/合并/可靠性分级
  verifier/              端口验证 (TCP connect + 协议探测)
  annotator/             风险标注 (时间/置信度/风险/关联)
  pdtools/               ProjectDiscovery 工具链 (9 种工具)
  skill/                 Skill API Server (REST)
  service/               V2 查询服务 (缓存 + 配额检查)
  auth/                  RBAC 认证 (read/execute/write)
  proxy/                 代理池
  icp/                   ICP 备案查询
  metrics/               Prometheus 指标 (628 行)
  config/logger/utils/   基础设施
web/
  api/v2/                HTTP API handlers (20 条路由)
  server.go              HTTP 服务器 (CORS/限流/鉴权)
  router.go              路由注册
```

## 历史记忆

- [Project Identity](project_identity.md) — UniMap v2 is AI-driven, fundamentally different from unimap-icp-hunter
- [Optimization Plan](project_optimization.md) — 7-phase plan: safety fix -> engine unification -> UQL -> AI routing -> reliability -> orchestrator -> API
- [Audit Closure 2026-07-23](audit_closure_20260723.md) — 全量复核：测试通过，路由存在且受 API key 保护
- [Audit Fix 2026-08-04](audit_fix_cachekey_20260804.md) — verifier cacheKey 端口碰撞修复（string(rune(port)) → strconv.Itoa）+ 回归测试
- [Audit Push 2026-08-05](audit_push_20260805.md) — main 已推送远端（含 cacheKey 修复），ahead 清零
