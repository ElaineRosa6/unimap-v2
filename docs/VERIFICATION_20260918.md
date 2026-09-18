# 稳定化交付验收记录（2026-09-18）

范围：稳定化交付，不新增业务功能，不扩大重构范围。四个阶段各自一个独立提交，
最后一步是验收测试与记录。本文件所在提交即第五步提交。

## 提交序列

| 步骤 | 提交 | 内容 |
|---|---|---|
| 起点 | `a6355d5` | `main` 上的旧基线 |
| 一 | `c2038c7` | 保全与基线：快照、保全分支、源码基线提交 |
| 二 | `ed8b6ab` | 真实健康状态：ICP/PDTools 不再以对象非空冒充可用 |
| 三 | `48ffcac` | 四技能输出契约：单一权威定义打通三条传输 |
| 四 | `1af6f3e` | 有限清理：浏览器登录遗留、logger 初始化、审计产物归档 |
| 五 | 本提交 | 验收测试与记录 |

分支：`stabilize/20260918`（`main` 未改动，仍停在 `a6355d5`）。

## 一、保全与基线

快照位于 `.local/snapshots/20260918/`：`unimap-v2-all-refs.bundle`（1,438,513 字节，
`git bundle verify` 通过，含 17 个 ref）、`worktree-source.zip`、`staged.patch`、
`unstaged.patch`、`status-v2.txt`、`HEAD.txt`，另附 SHA256 清单。

敏感信息扫描：待提交的 diff 中没有新增凭据；唯一命中项都是被删除的占位值
（`docker-verification-admin-token`、旧缓存测试里的 `"secret"`）。

排除在基线之外的内容：`pyghidra_mcp_projects/`（无关目录）、`.local/`、`dist/`、
`results/`、`data/`、`.audit-results*/`（运行数据与审计产物）。

干净检出验收（`git clone --branch stabilize/20260918 --single-branch`，目标目录在仓库之外）：

| 命令 | 结果 |
|---|---|
| `go build ./...` | exit=0 |
| `go vet ./...` | exit=0 |
| `go test ./...` | 全部 `ok`（23 个包，未使用缓存） |
| `unimap-web.exe -version` | `2.0.0 (commit=c2038c788fd8b3dcf5e2f831df942fb798025470, modified=false)` |
| 以 `configs/config.clean.yaml` 启动 | `/health` 200；`/openapi.yaml` 200（11268 字节）；`/skill/v1/tools` 无 Key 返回 401 |

发布产物用 `build.bat` 重建，`dist/` 内两个二进制的提交号与源码一致。

## 二、真实健康状态

新增 `internal/health` 作为状态词汇的唯一来源；`icp.Client.Status()` 与
`pdtools.Manager.Status()` 只做本地自检（配置完整性、二进制是否在 `PATH`），
不访问上游、不执行外部工具。

实机结果：

| 场景 | 结果 |
|---|---|
| `config.clean.yaml`（全部关闭） | `icp=false`、`pdtools=false`，两个组件 `state=disabled`，`status=ok` |
| ICP 已启用并配了 `base_url` | `icp=true`、`components.icp.state=unverified`，123ms 返回（上游未启动，未被探测） |
| PDTools：subfinder 存在、nuclei 缺失 | `pdtools=true`、`components.pdtools.state=partial`（`1/2`），nuclei 为 `missing_dependency`，`status=ok` |
| 健康检查是否打上游 | 用 httptest 假上游计数，`/health` 命中 0 次 |

状态取值：`disabled` / `missing_dependency` / `ready` / `partial` / `error` / `unverified`。
顶层 `icp` / `pdtools` 等于组件的 `usable`；可选组件关闭、缺依赖或出错都不改变 `status`。

## 三、四技能输出契约

`Returns` 升级为可机读 JSON Schema，`DescribeSkill` 同时产出 `inputSchema` 与
`outputSchema`。Skill REST、标准 MCP 与 MCP `structuredContent` 出自同一处定义。

实机（ICP 已启用，共 4 个工具）：

| 路径 | 结果 |
|---|---|
| `GET /skill/v1/tools` | 四个工具都带 `outputSchema`；`required` 分别为 `check_quota=[status]`、`get_engine_info=[]`、`query_assets=[assets,total,engine_stats,errors]`、`query_icp=[search,page,page_size,total,groups]` |
| MCP `tools/list` | 与上面完全一致 |
| MCP `tools/call`（`get_engine_info`） | `structuredContent` 九个字段 + 文本块 |
| `POST /skill/v1/call`（`get_engine_info`） | `success=true`，`data` 与上面同一份字段 |

ICP 字段证据来自对真实 ICP_Query 服务（本地实例）的只读探测，关键词为
`深圳市腾讯计算机系统有限公司`、`qq.com`、`彩票`、`博彩`：

| 类型 | 探测结果 | 实际返回字段 |
|---|---|---|
| `web` | 200，3 行 | `domain`、`mainLicence`、`serviceLicence`、`unitName`、`natureName`、`contentTypeName`、`limitAccess`、`updateRecordTime` |
| `app` / `mapp` / `kapp` | 200，3 行 | `serviceName`、`serviceType`、`mainLicence`、`serviceLicence`、`unitName`、`natureName`、`contentTypeName`、`updateRecordTime` |
| `bweb` / `bapp` / `bmapp` | 200，0 行 | 无证据 |
| `bkapp` | 上游 `code=500` | 无证据 |

`licence`、`cityName`、`updateRecord` 在任何类型上都未观测到，schema 中已标注。
违法违规四类的字段未经证实，schema 明确要求调用方报告为"没有取到数据"。

## 四、有限清理

- 删除 `internal/auth/browser_login.go` 与 `internal/auth/v2_auth.go`：两者互相引用，
  仓库内再无其它消费者，也没有测试。`go mod tidy` 之后 chromedp / cdproto 及其
  gobwas、segmentio 间接依赖一并消失：直接依赖 9 → 7，`go.sum` 126 → 107 行。
- 保留有效的 API Key 鉴权（`api_key.go` / `middleware.go` / `permission.go`）与凭据
  加密（`internal/credentials` 的 AES-256-GCM，自带 encrypt/decrypt）。
- `logger` 不换框架，只补初始化：新增 `logger.InitFromEnv`（`LOG_LEVEL` 单一开关，
  未知值回落 `info`），由 `cmd/unimap-web` 在读取配置前调用。CLI 刻意不初始化——
  logger 写标准输出，会污染 CLI 的数据输出。实测 `LOG_LEVEL` 未设时输出结构化启动
  日志，`LOG_LEVEL=error` 时 info 行为 0 行。
- 审计产物先留存再取消跟踪：`.audit-results-incremental/`（81 个文件）与
  `target_config.yaml` 已归档到 `.local/archives/audit-20260918/`，
  `docs/AUDIT_20260801.md` 的引用同步更新。
- `pyghidra_mcp_projects/` 加入 `.gitignore`，文件原地保留未改动。

## 五、验收结果

本轮用例数 259 → 287，新增覆盖：

| 关注点 | 用例 |
|---|---|
| 超时 | `TestSearchReportsSlowUpstreamAsPerTypeError` |
| 取消 | `TestSearchStopsOnContextCancellation` |
| 缺依赖 | `TestRunToolFailsCleanlyWhenBinaryIsMissing`、`TestStatusReportsMissingDependencyWhenNothingIsInstalled` |
| 异常输出 | `TestRunToolRejectsDisabledTool`、`TestSkillsHandleWrongParameterTypesWithoutPanicking`、ICP 非 JSON 上游用例 |
| 配额短路 | `TestQuerySkillShortCircuitsOnExhaustedQuota` |
| 权限拒绝 | `TestV2RoutesRejectReadOnlyKeyForExecuteEndpoints`、`TestV2RoutesRejectExecuteKeyForWriteEndpoints` |
| 部分失败 | `TestSearchIsolatesPerTypeFailures`、`TestStatusReportsPartialWhenOnlySomeToolsAreReady`、`TestHealthReportsPDToolsMissingDependencyAsPartialAvailability` |

最终提交上重新做了一次干净检出验收（检出到系统临时目录，不在工作区、也不在任何
git 仓库范围内）：

| 命令 | 结果 |
|---|---|
| `git clone --branch stabilize/20260918 --single-branch <repo> <tmp>` | HEAD = 本分支最终提交 |
| `go build ./...` | exit=0 |
| `go vet ./...` | exit=0 |
| `go test ./...` | 全部 `ok`（25 个包，未使用缓存） |
| `dist/unimap-web.exe -version` | `2.0.0 (commit=<最终提交>, modified=false)` |
| 以 `configs/config.clean.yaml` 启动并探测 | `/health` 200（`components` 两个组件均 `disabled`、`status=ok`）；`/openapi.yaml` 200（13402 字节）；`/skill/v1/tools` 无 Key 401 |
| `build.bat` 重建发布产物 | `dist/` 两个二进制提交号与源码一致，`modified=false` |

`modified=false` 也是本轮清理带来的变化：此前未跟踪的 `pyghidra_mcp_projects/`
会让每次构建都被标记为"工作区已修改"。

## 未验证项

| 项目 | 状态 | 原因 |
|---|---|---|
| 真实引擎（fofa / hunter / quake / zoomeye / shodan） | 未验证 | 本机无可用的真实账号凭据，本轮只做契约级与本地路径验证 |
| Docker 容器部署 | 未验证 | 本机没有 Docker CLI，`scripts/verify-docker.ps1` 未执行 |
| 跨平台构建与运行 | 只验证 windows/amd64 | 未执行 `build.bat -All`，其它目标平台仅保证能交叉编译 |
| 违法违规四类（`bweb`/`bapp`/`bmapp`/`bkapp`）字段 | 未验证 | 探测关键词均返回 0 行或上游 `code=500`，无样本可依据 |

## 剩余阻塞项

- `main` 仍停在 `a6355d5`：本轮成果都在 `stabilize/20260918` 分支，合并需要用户决定。
- ICP 上游是独立进程，本仓库不负责其部署与存活；未配置时 `query_icp` 不注册。
- 引擎语法速查表来自文档誊写，缺真实账号复核（延续 2026-09-17 的记录）。
- `pdtools` 覆盖率仍低（6.4%），本轮只补了缺依赖与禁用路径的用例。

## 回滚方法

1. 本轮全部改动在分支 `stabilize/20260918` 上，`main` 未被触碰；丢弃分支即可回到
   `a6355d5`。
2. 逐阶段回滚用 `git revert <commit>`：`1af6f3e`（清理）、`48ffcac`（契约）、
   `ed8b6ab`（健康状态）、`c2038c7`（基线）。
3. 工作区级恢复用快照 `.local/snapshots/20260918/unimap-v2-all-refs.bundle`
   （`git bundle verify` 通过）与 `worktree-source.zip`。
4. 审计产物若需回到版本库：`.local/archives/audit-20260918/` 里有原始文件，
   移回原位再 `git add` 即可。
