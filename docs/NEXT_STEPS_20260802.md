# UniMap V2 后续实施清单

> **历史快照**：本文只代表 2026-08-02 的操作与验收；“尚未推送”等表述也是当时状态。后续功能已于 2026-09-03 合入远端 `main`。当前入口为 [`CURRENT_STATUS.md`](CURRENT_STATUS.md)，不要把下面保留的实施步骤当作当前待办。

> 核对与闭环日期：2026-08-02（Asia/Shanghai）
> 当前分支：本地 `main`；`feat/auth-persistence-integration` 已 fast-forward 合入，按约定尚未推送远端。
> 定位：面向 AI Agent 的轻量引擎执行、Skill/MCP API、PDTools 与工作流编排；浏览器自动化继续由 V1 承担。

## 0. 闭环结果

| 编号 | 结果 | 权威证据 |
|---|---|---|
| V2-01 | ✅ 本地 `main` 合并完成 | 合并前 `go test -race ./...`、`go vet ./...`、`go build ./cmd/...`、`git diff --check` 退出 0 |
| V2-02 | ✅ 查询管线统一 | API/Skill/CLI 共用 `V2QueryService -> Executor`；契约与缓存测试位于 `web/query_contract_test.go`、`cmd/unimap-cli/main_test.go` |
| V2-03 | ✅ 真实引擎结论补齐 | FOFA/Hunter 非空通过；Quake 保持 V1 浏览器边界；Shodan/ZoomEye 预期受限，见真实验证报告 |
| V2-04 | ✅ 文档事实收口 | README、API、ARCHITECTURE 和本文成为当前入口，历史报告保留醒目标记 |
| V2-05 | ✅ OpenAPI 3.1 | `docs/openapi.yaml`、嵌入端点 `/openapi.yaml` 及解析覆盖测试 |
| V2-06 | ✅ 异步查询 | 创建、状态、进度事件、取消和超时；`internal/service/async_query.go` |
| V2-07 | ✅ 路由预览 | `GET/POST /api/v2/route/preview`，测试证明不调用远端引擎 |
| V2-08 | ✅ Docker 发布验收 | 构建上下文 1.44MB；UID `100`、health `healthy`、只读根、凭据/结果重启恢复 |
| V2-09 | ✅ LICENSE | 根目录 Apache-2.0 官方原文，SHA-256 `CFC7749B96F63BD31C3C42B5C471BF756814053E847C10F3EB003417BC523D30` |

Docker 验收的字面结果：

```json
{"image":"unimap-v2:closure-1785611944","container":"unimap-v2-closure-1785611944","uid":"100","health":"healthy","read_only_rootfs":true,"credential_sha256":"a0b98222c8bc6654980c8c0020ffb7b13c1af6189ffaf0e204245c164cae27b7","persistence":"credential and result snapshots survived restart"}
```

完整命令、退出状态、构建产物与回滚入口见 [`VERIFICATION_20260802.md`](VERIFICATION_20260802.md)。

以下章节保留为原始验收要求和实施依据；状态以上表为准。

## 1. 已确认基线

- `go test ./...` 已通过，工作区干净。
- 五引擎 API/Cookie 适配器、配额查询、代理、结构化错误、结果持久化和凭据加密存储已接通。
- `/api/v2/quota`、`/api/v2/capabilities`、`/api/v2/verify`、`/api/v2/auth/*` 已实现并有测试。
- Skill API 已挂载到 `/skill/v1/`，`/mcp/v1/` 保留兼容入口。
- Executor、Processor、Verifier、Annotator 和 L0-L3 可靠性评分已有实现；工作流入口使用 Executor。
- FOFA 第三方兼容端点无需 Email，官方 FOFA 端点仍要求 Email。
- 真实网络结果：
  - FOFA：`port="80"` 返回 `total=557213034 assets=1`，完整非空通过；
  - Hunter：`port="80"` 返回 `total=136579538 assets=1`，完整非空通过；
  - Quake：当前有效登录态在 V1 Chrome/Extension 中，V2 直接 Cookie 通道未复用该浏览器会话；
  - Shodan：Key 有效、余额 0，非会员搜索返回 403；
  - ZoomEye：配额可读，非会员搜索返回 402 `credits_insufficient`。

真实引擎证据见 [`REAL_ENGINE_VERIFICATION_20260801.md`](REAL_ENGINE_VERIFICATION_20260801.md)。

## 2. 当前必须完成

### V2-01 合并当前功能分支

目标：把凭据管理、持久化、真实引擎适配修复和验证记录合入 `main`。

实施：

1. 同步本文及其他过期状态文档；
2. 执行最终门禁；
3. 审查 `main...feat/auth-persistence-integration`；
4. 合并到 `main`；
5. 未经发布确认不推送远端。

完成标准：

- `go test -race ./...`、`go vet ./...`、`go build ./cmd/...` 全部退出 0；
- `git diff --check` 通过；
- `main` 包含功能分支全部已审查提交且工作区干净。

### V2-02 统一查询执行管线

现状：

- `/api/v2/query`、CLI 和 Query Skill 使用 `V2QueryService.ExecuteNativeQuery`；
- 工作流使用 `executor.Executor`；
- `internal/router.QueryRouter/QueryExecutor` 仍是另一套路径；
- 普通查询不会完整经过 Processor、Verifier、Annotator 的统一语义。

目标架构：

```text
API / Skill / CLI
       -> Executor
       -> Engine Registry
       -> Processor -> Verifier -> Annotator
       -> Cache / Persistence
```

实施：

1. 定义统一的应用层请求/响应 DTO，保留当前 `/api/v2/query` 兼容字段；
2. 让 API、Skill、CLI 复用同一 Executor facade；
3. 把缓存、配额短路、持久化放到统一 facade，避免重复扣额；
4. 删除未使用的旧 QueryRouter，或明确标记为内部兼容层；
5. 增加 API/Skill/CLI 等价结果契约测试。

完成标准：

- 同一查询从 API、Skill、CLI 返回一致的资产、错误码和引擎统计；
- 可靠性、验证与标注字段在声明启用时均可见；
- 缓存命中不重复调用远端引擎；
- 不保留无生产调用方的重复执行器。

### V2-03 补齐真实引擎结论

实施：

1. Hunter 使用低额度、高命中查询完成一次非空资产验证；
2. Quake 明确采用以下二选一：配置 V2 可撤销 Cookie/API Key，或保持“浏览器会话仅由 V1 管理”；
3. Shodan、ZoomEye 在当前非会员条件下维持“认证通过、搜索预期受限”，不伪造全绿；
4. 所有真实测试只输出统计和脱敏错误，不输出凭据与资产敏感字段。

完成标准：每个引擎在报告中明确标为“非空通过”“零结果通过”“预期受限”或“未配置”，不混用认证成功与搜索成功。

### V2-04 文档事实收口

`docs/PHASE_PROGRESS_REPORT.md` 等历史文档仍把已完成端点和模块列为未实现。实施时：

1. 把历史报告加上“后续状态已变化”的醒目标记；
2. 以 README、API 文档和本文作为当前入口；
3. 更新能力矩阵、路由、认证方式与真实引擎边界；
4. 删除重复或互相冲突的当前状态表，不删除历史证据。

## 3. 后续增强

| 编号 | 工作 | 优先级 | 完成标准 |
|---|---|---|---|
| V2-05 | OpenAPI 3 文档 | P2 | 覆盖 `/api/v2`、Skill/MCP、鉴权 scope、错误信封与示例 |
| V2-06 | 异步查询进度 | P2 | 有任务 ID、状态查询、取消、超时和进度事件 |
| V2-07 | 路由预览 | P2 | 不执行远端请求即可返回计划使用的引擎、认证通道和工作流模式 |
| V2-08 | Docker 发布验收 | P1 | 非 root 启动、health check、凭据/结果重启恢复、只读镜像验证 |
| V2-09 | LICENSE | P2 | 仓库根目录存在明确许可证并与发布策略一致 |

## 4. 推荐实施顺序

1. **先做 V2-04 + V2-01**：纠正文档并合并当前已验证功能；
2. **再做 V2-02**：统一执行管线，这是后续 API 与 Agent 行为一致性的主阻断；
3. **执行 V2-03 + V2-08**：补真实证据和容器发布证据；
4. 最后按需要实施 V2-05/V2-06/V2-07/V2-09。

## 5. 协作输入

- 当前代码阶段不需要新增账号材料；
- 若要求 Quake 在 V2 内直接查询，需要单独配置 V2 Cookie 或 API Key，V1 浏览器登录态不会自动跨项目共享；
- Shodan/ZoomEye 只有购买会员或搜索额度后，才升级为非空搜索验收；
- 合并本地 `main` 后，推送远端前需确认目标远端与发布窗口。
