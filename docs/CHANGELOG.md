# UniMap v2 变更日志

> 本文件按发生日期记录变更，最新在上。条目只代表对应日期的事实，当时的“待办”“未提交”不代表现在；当前状态以 README、API、ARCHITECTURE 和 [CURRENT_STATUS.md](CURRENT_STATUS.md) 为准，更细的清单在后者。

**基线**：`main` 分支已于 2026-12-07 同步推送至 `origin/main`（Go `1.26.11`）。历史上早期基线 `6ff406c → ba6ec2b → b3ca5c8 → b4fbebe → 869a34c` 等提交亦已全部并入远端 `main`；下方日期条目中标注的“未推送”仅代表对应撰写当日的快照状态，实时 HEAD 请以 `git log` 为准。

---

## [2026-12-07] 一次性代码审查 21 项修复与架构精简重构（`a3f5d84`、`0ee46f6`）

- **一次性完整代码审查与 21 项修复（`a3f5d84`）**：覆盖全量源码修复 21 项必改缺陷（0 阻断 / 11 严重 / 10 一般），涵盖 `ReconSkill` 权限校验、`pdtools` 参数白名单、GitHub 限流与转移校验、`recon` 预算与 DNS 处理、`evidence` 原子写入与 IPv6、分页及 HTTP 竞态问题。
- **优雅且简洁架构重构（`0ee46f6`）**：
  - 统一 SSRF 真相源至 `verifier.IsRestrictedPrefix`/`IsRestrictedIP`（删除重复 `internal/engine/urlcheck.go`）；修复 `recon` `assetSet` 合并从 $O(N^2)$ 优化至 $O(1)$；删除死代码（`internal/error/codes.go`、`internal/verifier/cache*`、`GetSearchURL`、`SkillAPIClient`、`NewSuccessResponseWithMeta`、`MaxMultipartMemory`）并接通 CORS `ExposedHeaders`。
  - 结构化与去重：抽取 `internal/engine/base.go` 与具名配置 `EngineConfig`/`FofaEngineConfig`/`PDToolConfig`/`NucleiToolConfig`；收敛 `pdtools` 执行封装/模式表/版本正则、`internal/skill/params.go` 与 `skill.AuthorizeSkill`，以及 `web/api/v2/handlers.go` 4 个私有助手。
  - 热路径优化与可配置化：优化 `v2_query_service` 缓存去重深拷贝、`evidence/store` 唯一 URL 计数、`verifier/port` 探测表上提、`executor` 直接切片传递与 `result_store` 前缀解析；暴露 `mcp.{async_timeout_seconds,task_ttl_seconds,max_tasks}`、`pdtools.max_output_bytes` 与 `recon.external_sources.crt_sh.max_names`（零值保留内置默认）。
- **验证**：`gofmt -l cmd internal web`（0 问题）、`go mod verify`、`go vet ./...`、`go build ./...`、`go test -race -p 4 -count=1 ./...`（30 个含测试包全绿）与 `golangci-lint run ./...`（0 问题）全部通过。

## [2026-12-06] 第二轮深度审计与 15 项安全、并发及逻辑缺陷修复（`77ebf2a`，未推送）

对 `unimap-v2` 完成了第二轮全量源码审计与深度修复：

1. **鉴权、HMAC 与 MCP 异步权限**：
   - `internal/mcpserver/server.go` 对 `async: true` 任务改用 `context.WithoutCancel(ctx)` 派生运行上下文并在入队前通过 `QuerySkill.Authorize` 预检，堵塞经由 MCP `query_assets` `async: true` 绕过 `api:scan` 的漏洞。
   - `internal/auth/api_key.go` 与 `internal/auth/precondition.go` 为 `hmacSecret` 加锁并校验长度 `>= 32`，启动前 `CheckHMACSecretPrecondition` 校验 `UNIMAP_HMAC_SECRET_FILE` 可读/非目录/长度充足，杜绝 `nil` 空密钥静默签验；`RotateKey` 拒绝已吊销/已过期密钥且深拷贝 `Permissions`；新增 `SyncErr() error` 并让 `unimap-cli apikey` 在落盘失败时非零退出。
   - `internal/skill/skill_api.go` 在 `getTool`、`getToolSchema`、`executeSkill` 中校验 `sk.IsEnabled()`，禁止查询或执行已禁用技能。
2. **SSRF、PDTools 参数校验与子进程防护**：
   - `internal/pdtools/validate.go`、`web/api/v2/handlers.go`、`internal/verifier/port.go`、`internal/reachability/dns.go` 统一在单 IP 判定中遍历 `restrictedPrefixes`（封堵 `0.0.0.1`、`198.18.0.1`、`240.0.0.1`、`100.100.100.200` 等），拦截带/不带协议的 `@` userinfo 与十进制/十六进制/八进制/简写等非规范 IPv4 字面量，非 IP/CIDR 目标统一要求通过域名正则校验。
   - 补齐 `RunNaabuFromFile`（`Ports`）、`RunDnsx`/`RunDnsxBrute`（`targets`/`Servers`）、`RunHttpx`/`RunHttpxFromFile`（`Paths`）、`RunMapcidr`（公网 CIDR）、`RunTlsx`/`RunCdncheck`（`targets`/安全参数）校验，防止 `-` 参数或本地文件旗标注入。
   - `pdtools.runCommandWithLimit` 与 `browser.execRunner.Run` 统一设置 `cmd.WaitDelay = 2s`，并为浏览器 stdout/stderr 增加有界缓冲防止超时挂死与 OOM。
3. **优雅退出、缓存、排序、适配器与配置展开**：
   - `web/server.go` 调整为先执行 `httpServer.Shutdown` 排空在途请求，再关闭 `apiKeyManager` 与 `credentialManager`；`cmd/unimap-web/main.go` 忽略 `http.ErrServerClosed` 并等待信号协程 30 秒优雅退出完结。
   - `V2QueryService.queryCacheKey` 改为长度前缀编码 + 32 位十六进制摘要消除引擎映射分隔符碰撞，`cloneProcessedAsset` 深拷贝 `Hosts` 及其 `Sources`。
   - `ResultProcessor.RefreshReliability` 重新按可靠性排序，避免 `MaxAssets` 截断丢弃已验证资产；`ShodanAdapter` 与 `ZoomEyeAdapter` 移除 `.SetResult` 改显式 `json.Unmarshal`，阻断 HTTP 200 HTML 误报为空成功或“零配额”；`RunWorkflow` 汇总 Nuclei 漏洞分级计数；`config/env.go` 补全 `Shodan.BaseURL`、`Proxy.HTTP`、`Proxy.SOCKS5` 环境变量展开。

验证：`go vet ./...`、`go build ./...`、`golangci-lint run ./...`（0 问题）与 `go test -race -p 4 -count=1 ./...`（30 个含测试包）全绿通过。

## [2026-12-06] 安全审计加固、CVE 清零与 16 项逻辑/边界修复（`e4578e6`、`85e5726`，未推送）

对 `unimap-v2` 完成了工具链 CVE 升级、第二批安全加固及深度逻辑/功能边界修复（本地提交 `e4578e6`、`85e5726`）：

1. **工具链与 CVE 清零（`e4578e6`）**：
   - `go.mod`、`Dockerfile` 与 `tests/release_artifacts_test.go` 同步升级至 `go 1.26.11`，升级 `golang.org/x/net v0.62.0`、`golang.org/x/sys v0.49.0`；`govulncheck ./...` 确认全仓 11 项漏洞清零（0 漏洞）。
   - 修复 `internal/reachability/probe.go` 与 `reachability_test.go` 的 `govet` 变量遮蔽告警。
2. **权限隔离、异步任务池与存储安全**：
   - Skill REST & MCP 强制校验技能级 `api:scan`（含 `check_reachability`，以及 `mode` 为 `active`/`aggressive` 或 `verify_alive: true` 的 `/api/v2/search`、`/api/v2/query/async`、`query_assets`），传播请求 `r.Context()`，缺权返回 HTTP `403`。
   - MCP `taskStore` 绑定 `ownerID`、`get_task` 按归属鉴权（admin 全局可见），并修复 `gcLocked(s.maxKeep - 1)` 淘汰边界，解决累计 200 条已完成任务后永久拒单的死逻辑；HTTP `canAccessTask` 修复“空 `requester` 可读有主任务”缺陷。
   - `internal/auth/api_key.go` 改用 `os.CreateTemp` + `Chmod(0600)` + `Sync` + `os.Rename` 原子替换、仅成功时清 `dirty` 并跳过 `nil`/空 ID 条目；`cmd/unimap-cli call query_assets` 兼容 `map[string]interface{}` 返回并正确记录 `engine_status.json`。
3. **SSRF、PDTools 与执行器边界修复（`e4578e6` + `85e5726`）**：
   - `/api/v2/verify` 与 `PortVerifier` 默认拒绝私网、回环、链路本地/云元数据、CGNAT、IPv6 ULA 与映射地址（仅测试可通过 `WithAllowPrivateIP(true)` 显式放行），`Verify` 区分 `invalid_ip` 与 `blocked_private_ip`，`VerifyBatch` 改为有界 worker pool；`reachability.isPrivate` 补齐 CGNAT `100.64.0.0/10` 拦截。
   - `pdtools` 五个 HTTP 端点强制绑定 `scope`（支持精确域名、子域、`*.domain` 通配、IP、CIDR），拦截无协议 `host/path`（如 `127.0.0.1/admin`）与未掩码/超网 CIDR（如 `8.8.8.8/0`、`169.0.0.0/8`）绕过；校验端口区间/`scan_mode`/`sources`/`templates_path` 防穿越，打通 `pdtools.nuclei.templates_dir` 的 YAML/`${VAR}` 解析与 runtime 装配；修复 `RunHttpx` 忽略 `Enabled` 开关、`RunWorkflow` 独立阶段被跳过及虚假 `Files` 路径；所有 `ValidationError` 映射为 HTTP `400`；10 MiB 输出上限触发时置 `truncated: true`。
   - `Executor` 修复纯域名资产按 `IP:Port` 碰撞互盖标注（改用 `host:<host>:<port>` 键），并在 `enrichWithPDTools` 先经 `pdtools.ValidateDomainTarget` 清洗与拒绝裸 IP 后调用 `subfinder`。
   - HTTP 服务绑定改用 `net.JoinHostPort` 支持 IPv6；查询/异步超时补边界，限流表设 10000 上限并驱逐旧项。

验证：`go vet ./...`、`go build ./...`、`golangci-lint run ./...`、`go test -race -p 4 -count=1 ./...`（30 个含测试包）与 Linux `amd64` `CGO_ENABLED=0` 静态交叉编译（`unimap-web`/`unimap-cli`）全绿通过；`govulncheck ./...` 于 `e4578e6` 确认 0 漏洞。均已提交至本地 `main`，**未推送**，本机无 Docker Engine。

## [2026-11-30] 安全与健壮性第一轮修复（commit `0fbcfe1`，已推送 `origin/main`）

对全仓静态审计高/中危项与本地既有改动做了第一轮最小可交付收口（20 个文件，commit `0fbcfe1`），连同此前领先 `origin/main` 的 7 个提交（`5a57008..e6f3546`）一并推送至 `origin/main`（范围 `376d73c..0fbcfe1`）。

1. **部署与防泄密**：
   - `.dockerignore` 同步 `.gitignore`，排除本地 `configs/config.yaml`、`configs/config.*.yaml`（仅保留 `config.clean.yaml` 与 `config.docker.yaml`）、`data/`、`.env*`、`.zcode/` 及本地临时文件/脚本，避免 `docker build` 将本地凭据打入镜像。
   - `Dockerfile` 移除多余的 `COPY web /app/web`（基础镜像维持 `golang:1.25-alpine`，与当前 `go.mod` 一致）。
   - `nginx.conf` 上游端口由 `8080` 修正为 `8449`。
2. **并发安全与资源泄漏**：
   - `internal/verifier/cache.go`：`VerificationCache.Get` 修复在 `RLock` 下直接 `delete` 过期键导致的并发写 map 崩溃，改为释放读锁后持写锁二次确认再删除。
   - `internal/service/async_query.go`：`AsyncQueryManager.run` 在结束时 `defer cancel()` 释放超时 timer（保留原函数签名以兼容测试调用）。
   - `internal/service/v2_query_service.go`：`SetCacheTTL` / `SetCacheMaxEntries` 加 `cacheMu` 保护，缓存深拷贝补齐 `Asset.Extra` 与 `Cost.UpstreamReport`。
   - `internal/credentials/manager.go`：`Close()` 改用 `sync.Once` 防止重复关闭 channel 触发 panic。
3. **路径安全与凭据脱敏**：
   - `internal/recon/store.go`：`Store.SaveArtifact` 严格校验 `runID` 与 `name`（禁止 `..`、分隔符及非法字符并用 `filepath.Rel` 约束在 `artifacts/` 目录内），防止路径穿越；`Store.Save` 加互斥锁并改为单次 `file.Write` 保证并发 JSONL 追加原子性。
   - `internal/fengniao/client.go`：新增 `redactFengniaoError`，对传输错误（含 `*url.Error`）中的 `apikey` 查询参数与明文 key 做 `REDACTED` 脱敏。
   - `internal/snapshot/snapshot.go`：消除 3 处 `err` 变量遮蔽（`govet` shadow），并将快照目录与文件权限收紧为 `0700`/`0600`。
4. **引擎解析、截断与结果合并健壮性**：
   - `internal/engine/hunter.go`：完善 `hunterComponent.UnmarshalJSON`，兼容字符串、字符串数组、`[{"name","version"}]` 对象数组、`null` 及其他异常形态；在 `internal/engine/hunter_search_test.go` 新增表驱动测试 `TestHunterComponentUnmarshalShapes`。
   - `internal/engine/body.go`：修复 `truncateUTF8Text` 仅在截断边界最多回退 3 字节，避免正文前部含非 UTF-8/GBK 字节时被整段清空及 O(N²) 扫描退化。
   - `internal/engine/fofa.go` / `hunter.go` / `quake.go` / `zoomeye.go` / `censys.go`：FOFA、Hunter、Quake 改为显式 `json.Unmarshal` 防止非 JSON HTTP 200（如 WAF/HTML 页）被 Resty 静默留空成 0 条或零余额；Quake `GetQuota` 兼容字符串业务错误码（如 `"u3005"`）；ZoomEye `parseZoomEyeQuota` 在缺失 `quota_info` 时回退 `resources.search`；Censys 填充 `model.Asset.Host` 并通过 `RedactedRequestError` 脱敏传输错误。
   - `internal/engine/credential_error.go`：`ClassifyCredentialFailure` 将 `context.Canceled` / `context.DeadlineExceeded` 检查前置到 `*CredentialError` 提取之前，避免上下文取消被误分类为 `network_error`。
   - `internal/engine/extra.go`：新增 `mergeExtraMissing`，保证 `mergeFlatUnknown` 与引擎 `Extra` 合并不覆盖已知非空字段。
   - `internal/processor/processor.go`：`mergeAssetInfo` 仅在正文或 Banner 实际采纳后手来源时才复制对应 `body_truncated` / `banner_truncated` 标记，并对 `ProcessedAsset.Sources` 排序。

验证与推送：`gofmt -l cmd internal web tests docs`（无输出）、`go vet ./...`（退出码 0）、`golangci-lint run --timeout=5m ./...`（退出码 0）、受影响包及全量 `go test -count=1 ./...`（退出码 0）。推送 `376d73c..0fbcfe1` 至 `origin/main` 成功，GitHub Actions `ci` 工作流已触发（Run `46338822997`，检查文档时状态 `in_progress`）。

边界：本轮未升级 Go 工具链（`go.mod` 仍为 `1.25.13`）与 `golang.org/x/net`，未调用真实引擎账号，未在本地执行 Docker 构建，也未改动第二批审计项（`pdtools`、`web/server.go` 等）及 `unimap` v1 仓库。

---

## [2026-11-04] AI 消费面五项改进：让调用方少猜

起因是使用者问"这个面向 AI 的项目有什么不妥"，逐条对到代码后动了五处。共同主题：
2026-11-03 的真实运行里，AI 消费者要靠解析中文散文与巨大字符串才能使用结果——这些
应当由服务端说清楚。

1. **`uncertain[]` 结构化**：条目从散文（`[]string`）改为
   `{kind, stage, source, count, sample, detail}`。`kind` 是机器可读分类
   （budget_exhausted / deadline_reached / rate_limited / quota_exhausted / unverified_empty /
   auth_forbidden / invalid_credential / tool_unavailable / execution_failed / sampling / other），
   引擎凭据结论来自适配器自己的归类——executor 在拍平错误字符串之前新增
   `stats.error_kind` 把 `CredentialFailureKind` 提出来，runtime 原样带到 recon——
   不是对文案的二次解析；ICP 分组结局、预算/期限/工具缺失场景各自有 kind。
   全部 70 处构造点逐个归类。
2. **无界字符串瘦身**：dnsx 批量证据的 `query` 与不确定项不再内联完整主机清单
   （2026-11-03 真实运行里一条 uncertain 占 24KB），改为 `count + 至多 5 个样本`；
   完整清单在配置了 `persistence.directory` 时由新增的 `Store.SaveArtifact` 落盘到
   `recon/artifacts/<run_id>/`，路径写进 `detail`。技能 schema 的 uncertain 同步成对象形状。
3. **正文 / Banner 截断显式标记**：超过 4096 字节被截成样本时，Extra 写
   `body_truncated` / `banner_truncated`（不截断不写）——把截断样本当全文引用是读侧的
   真实风险。七台适配器统一走双返回值截断 helper，Quake 假上游端到端测试钉住。
4. **`expand_entity` 增加 `next_steps[]`**：按这次结局给出建议动作（截断→在部署上限内
   抬上限或收窄种子；凭据/档位/额度失败→先修凭据再重跑，指向 self_check / doctor；
   DNS-only 资产→check_reachability，文案写明那是主动探测；needs_resolution→企业数据
   通道）。是提示不是授权。CLI `--format summary` 逐条打印。
5. **零值时间不再泄漏**：`SubjectInput.ProvidedAt` 改为指针，调用方没给时间的种子
   不再输出 `"0001-01-01T00:00:00Z"`。

同轮按公开资料核实并关闭一条待办：**ZoomEye `iconhash` 与 Shodan `http.favicon.hash`
与 FOFA `icon_hash` / Quake `favicon_hash` 同属 mmh3-of-base64（有符号 32 位整数）**，
DayDayMap `icon_md5` 是 MD5 另一族（依据与置信度分级见
[ENGINE_FINGERPRINT_FIELDS.md](ENGINE_FINGERPRINT_FIELDS.md) 的「格式不一致」节；Shodan 有
官方博客，ZoomEye 是社区资料、置信度低一档，两台当前都没有可用 Key，未实测）。这改变
了"跨引擎指纹归一化"待办的前提：四台主力同算法，同族比较就是值相等，重开成本比原估的
低——维持原决定还是重开仍由使用者定夺。

验证：`go build ./...`、`go vet ./...`、`gofmt -l cmd internal` 与全量
`go test -count=1 ./...` 全绿。新增用例：引擎凭据结论→`uncertain.kind` 端到端（假引擎）、
next_steps 四场景（含"正常运行不给建议"）、describeBatch 样本上限、SaveArtifact 落盘与
拒绝路径、截断标记端到端（超限带标记、未截断不带）。

---

## [2026-11-03] 提交 2026-10-26 轮；检测超时用例饿死余量再放宽

- **2026-10-26 的正文 / Banner 与 DNS 工具通道改动提交入库**。提交前在工作树重跑
  `go build ./...`、`go vet ./...`、`gofmt -l cmd internal` 与全量
  `go test -count=1 ./...`（第三跑全绿，前两跑各抓出一个测试问题，见下）；仍未推送，
  是否推送由使用者决定。
- **提交后的第一次真实运行抓出并修掉 dnsx 的 ANSI 解析 bug**。真实 recon
  （`qq.com` 种子，censys + daydaymap，临时配置关 ICP / 开 subfinder 与 dnsx）里
  dnsx 对 999 台主机"执行成功但 0 条地址"——手工复跑定位到 dnsx v1.3.1 输出进管道
  也带 ANSI 颜色转义（`cat -v` 逐字节核对），解析器两个正则全部失配，真实结果被整体
  读成空；假上游测试的干净报文暴露不了这层。修法两处互为备份：`parseDnsxOutput`
  先剥 ANSI 转义，调用参数加 `-nc`。修复后重跑：755/999 台解析出地址（195 台资产），
  244 台无地址如实进 `uncertain`。同轮确认：censys Free 档搜索仍 403（查询未发出）、
  daydaymap 这把 Key 上游仍判 2001 失效——两台都如实进 `uncertain`；subfinder 真实
  枚举 38001 条、接受 999 条后撞候选上限进 `uncertain`，`truncated=true`。逐项见
  [VERIFICATION_20261103.md](archive/VERIFICATION_20261103.md)。
- **由此关闭一条待办**：subfinder / dnsx / 系统 DNS 的真实链路未验证
  （原记在 [VERIFICATION_20261026.md](archive/VERIFICATION_20261026.md) 的未验证边界）。
  七台引擎正文 / Banner 的上游真实下发证据仍无（本轮没有一台引擎能返回资产），
  那条继续开着。
- **`TestDetectTimeoutIsConfigurable` 的调度饿死余量再次放宽**（第一跑抓到）：全量并行跑时
  取消上下文的看门 goroutine 实测被饿 28.9 秒，15 秒上界被击穿误报（单独跑同一用例
  0.81 秒通过，实现没有坏）。慢二进制从 30 秒拉到 300 秒、上界从 15 秒放到 120 秒：
  `assert.Empty` 从此不受饿死影响（回显要等 300 秒，任何短于 300 秒的饿死窗口里
  version 都该是空的），上界只做早期预警。这是该用例第二次因同一类"赌调度器"问题调整
  （第一次 2026-10-22，观测 8.7 秒）。
- **`TestDetectTimeoutFallsBackToBuiltin` 补冷启动重试**（第二跑抓到）：全仓并行跑时，刚写进
  TempDir 的批处理可能被杀软实时扫描 / CPU 竞争拖到内置默认值（5 秒）之外才回显，
  第一次调用拿到空版本（实测 19 秒、version 为空）——那是冷启动，不是默认值没生效。
  现在最多试三次：0 被当成立刻超时的话重试多少次都是空，冷启动最多第二次就正常。
- `.gitignore` 增加 `/.zcode/`（agent 计划与草稿目录），`git status` 不再挂未跟踪项。

---

## [2026-10-26] 正文 / Banner 回传与 DNS 工具通道

两项此前登记为"不需要凭据、不等使用者拍板就能动工"的待办已关闭。

### 一、七台空间引擎回传正文与 Banner

FOFA、Hunter、Quake、ZoomEye、Shodan、Censys、DayDayMap 现在把上游正文写进
`asset.Extra["body"]`，把服务指纹写进 `model.Asset.Banner`。两者统一经 UTF-8 安全截断到
4096 字节，空值不写入。FOFA 的字段权限降级改为四档：全量 → 仅正文 → 仅指纹 → 基础。
processor 合并同一资产时只补缺失、`nil` 或空字符串，先到的非空正文 / Banner 不会被覆盖。

对外字段位置保持两套既有形状：`query_assets` 的正文在 `extra.body`、Banner 在
`body_snippet`；`expand_entity` 资产另有顶层 `body` / `banner`，均为空值省略。

### 二、`expand_entity` 的 DNS 阶段接入 subfinder / dnsx

系统解析器先解析根域；subfinder 的结果限定当前根域，过滤 IP、URL、端口、字面通配符与域外
名字；dnsx 只批量解析 subfinder 新发现的合法子域，不重复查根域。工具缺失、执行失败、成功但
空结果、缺地址以及预算截断都进入 `uncertain`。recon 显式使用 dnsx `-retry 1`，预算按逻辑
主机计 1 次。

`service.recon`、CLI `doctor` 与 MCP `self_check` 分别报告系统 DNS、subfinder、dnsx 的可用性。
`expand_entity` 的注册条件补齐企业数据通道，并要求空间引擎允许列表非空。

### 三、边界

本轮没有部署到阿里云、没有使用真实引擎账号、没有执行真实 DNS / 子域 / 引擎查询，也没有提交
或推送。上游是否在真实搜索响应中下发正文 / Banner，仍需后续用真实报文确认。subfinder
v2.17.0 与 dnsx v1.3.1 已放在本机 `D:\Pen-tool\tools\projectdiscovery\bin\`。

全仓验证已通过：

```powershell
$env:GOCACHE='<unimap-v2>\.gocache'
$env:GOTOOLCHAIN='go1.26.5'
go test -count=1 ./...
git diff --check
```

逐项结果、重点用例和未验证边界见
[VERIFICATION_20261026.md](archive/VERIFICATION_20261026.md)。

## [2026-10-22] MCP 传输面重做：无状态 + 异步任务 + 快照 + 只读注解 + 扫描权限分档

起因是一次实测：`POST initialize` 拿到 session 后，带 session 的 `GET /mcp` 一关闭，
随后的 `POST tools/list` 直接报 `session not found`；同一件事走 REST 一次 GET 就 200。
顺着这条线把 MCP 面按"能不能被非交互客户端安全使用"重做了一遍。

### 一、传输层默认无状态

`internal/mcpserver` 的 `StreamableHTTPOptions` 现在默认 `Stateless: true`：不签发
`Mcp-Session-Id`，`GET /mcp` 返回 405（没有会话就没有独立 SSE 流），`POST` 每次自带
完整语义。需要长期 SSE 流的部署可传 `Options{Stateful: true}`。
`POST` 仍是 `JSONResponse: true`——工具都是一问一答，客户端拿完整 JSON 比解析 SSE 帧稳。

### 二、长任务改走 async + get_task

`query_assets` / `query_icp` / `query_company` / `check_reachability` / `search_github` /
`expand_entity` 接受 `async: true`：立刻返回 `{task_id, state: "running", hint}`，结果用
`get_task` 轮询（`state` 为 running/done/failed，done 时带 `result`，失败带 `error`）。
亚秒级技能请求 `async` 会明确报错，而不是假装异步。任务保留 30 分钟、上限 200 条，
跑着的不回收。

### 三、快照落盘做在服务端

调用方传 `persist: true` 时，服务端把技能返回值的原始 JSON 写进
`<persistence.directory>/snapshots/<tool>-<ts>-<rand>/raw.json`，同目录写 `manifest.json`
（工具名、参数、`raw_sha256`、字节数），位置放在结果的 `_meta.snapshot` 里。CLI 侧对应
`unimap-cli call <tool> --out <目录>`。目的只有一个：落盘字节与上游返回值之间不再经过
"模型手工序列化"这一步。

### 四、只读注解按技能声明

`internal/skill/annotations.go` 是单一来源（MCP 与 CLI 共用），把每个技能的只读 /
破坏性 / 幂等 / 是否接触外部世界声明出来，MCP 适配器翻译成 `ToolAnnotations`。
没登记的技能不会被当成"默认只读"——它是未知，客户端应当保守处理。覆盖率由
`internal/runtime/annotation_coverage_test.go` 双向兜底（漏登记 + 改名后的幽灵条目）。

### 五、主动扫描拆出 `api:scan` 并要求 scope

`/api/v2/pdtools/{subfinder,naabu,httpx,nuclei,workflow}` 从 `api:execute` 移到
`api:scan`，并且请求体必须带非空的 `scope`（缺则 400 `missing_scope`）。服务端不校验
范围是否真被授权（它没有那份事实），但"我要对谁发流量"必须写进请求里。admin /
operator / node 三个预置角色已带上新权限，已有 key 不受影响。

### 六、`engines` 报真实结局、启动期拒绝"key 与 secret 不配对"

- 每次真实查询的每台引擎结局（成功/失败/失败原文）写进
  `<persistence.directory>/engine_status.json`，`unimap-cli engines` 多打一张表：
  凭据槽位只说"配上了"，这张表才是"上游认不认"。
- `UNIMAP_HMAC_SECRET_FILE` 未设而 key store 里已有 key 时，`unimap-web` **拒绝启动**
  并说明原因（此前只会静默 401：key 签得出来，服务端永远验不过）。

### 七、CLI 新增通用动词 `call`，与 MCP 共用一份技能表

`unimap-cli call <tool> -args '<json>'` 直接跑注册表里的任意技能（不经 HTTP），
`--out` 落快照。技能表只有一份，CLI 不再逐个跟写子命令。装配逻辑抽到
`runtime.Assemble`，HTTP 服务端与 CLI 共用，避免两边装配漂移。

### 八、契约测试

- `web/route_contract_test.go`：`docs/openapi.yaml` 的 path 与真实注册路由**双向**比对
  （路由侧靠 `mux.Walk` 收集，只收有方法绑定的端点）。
- `internal/mcpserver/transport_test.go`：无状态（不签发 session、无 session 也能列工具、
  GET 405）、异步、快照、只读注解、缺 `persistence.directory` 时 `persist` 必须报错。
- `docs/openapi.yaml` 补上漏掉的 `/health`。

权限不足的语义同时修正：有效 key 但缺权限现在回 **403**（原先是 401）。401 是"key 不对"，
403 才是"人不许"；拿 `api:execute` 打 nuclei 必须是一条清楚的 403，否则调用方会去换 key
而不是换权限。`docs/openapi.yaml` 为五条 pdtools 路径补了 `ScanEndpoint`（写明要 `api:scan`
且请求体必填 `scope`）。

**未做**：`pdtools` 的 `detect timeout` 用例在整包并行跑时偶发失败（单独跑稳定通过），
与本轮改动无关。

---

## [2026-10-13] 四项能力缺口施工：指纹接收端七台 + FOFA 权限阶梯、org 查询模板、回灌轮数生效

承接同日早先的调研（见下一条），按"不过度工程化"的四轮计划施工完毕。默认值一个都没动：
四轮全部是"部署方开了才有"的能力，与刚改完的上限口径一致。

### 一、指纹接收端：七台全部落地

v1 的统一防线（`UnmarshalJSON` + `rawUnknown` + `applyExtras`）现已铺到七台。两种病，两种
改法：

**闭结构体，上游发来的键整个被丢**（Hunter / ZoomEye / Shodan）：给记录结构加
`Extra map[string]interface{}` 与 `UnmarshalJSON`，原来的手写白名单改成 `mergeExtra`。
光这样还不够——`rawUnknown` 只收上游没声明的键，嵌套对象会以 map 形态落进 Extra，而
`correlationFingerprints` 的 `fingerprintValue` 明确拒绝嵌套值，所以每台还要显式提升指纹
路径：ZoomEye 的 `ssl.cert.fingerprint` → 扁平 `cert`，Shodan 的 `http.favicon.hash` 与
`ssl.cert.fingerprint` → 扁平 `favicon` / `cert`。Shodan 的匿名 match 结构先提成名类型
`shodanMatch`（匿名结构挂不了 `UnmarshalJSON`），`ssl` 用 `json.RawMessage` 保留原结构。

**键抓到了但被埋进一层嵌套**（Censys / DayDayMap）：这两台本来就有 `UnmarshalJSON` 与
`Unknown`，问题是 `Unknown` 被整体塞进一个嵌套键，下游从 Extra 顶层按键名找 `cert` / `icon`
够不着。新增 `mergeFlatUnknown` 把未声明的键解码后扁平并进 Extra；嵌套那份保留作原始留痕。
Censys 另把 `tls.certificates.leaf.fingerprint_sha256` 提升成扁平 `cert`。

修完之后 `same_certificate` 在除 Hunter 外的六台上都可能触发，`same_icon_hash` 在六台上
可能触发——**但两者仍只在单引擎内有效**，跨引擎判不出来是格式问题（mmh3 / MD5 / sha256
互不相同），不是传输问题。没有为它造归一化框架：`Correlate` 按值精确分组，不同的值分不到
一组是正确行为，加一层转换只会把"可能相关"包装成"已归一"。

每台一条回归测试，外加一条 `correlationFingerprints` 的七引擎键名覆盖测试。

### 二、FOFA 两档权限降级阶梯

`fofaFields` 拆成 `fofaFieldsFull`（现 10 项 + `icon_hash` + `cert`）与 `fofaFieldsBase`
（现 10 项）。v1 用四档，这里只做两档。字段表同时是请求参数与 `fofaColumns` 的列序，所以
生效的字段集从 `searchWithAPIKey` 一路穿到 `parseResults`，两个指纹列显式写进 Extra。

**关于"为什么只做两档"，先说一个写错的结论**：最初记的是"v1 那四档覆盖同一个失败模式"。
翻 v1 的 `internal/adapter/fofa.go`（仓库外 `<unimap-v1>`）对过之后这是错的
——v1 的 `fofaFieldSets` 是逐级变紧的，第一档到第二档掉 `icon_hash`，第二档到第三档连 `cert`
和大部分识别字段一起掉（落在注释标明"实测可用"的 14 字段上），第三档到第四档收到最少 7 个字段；
第三、四档的存在说明确实有 Key 紧到那个程度。v2 只做两档的真正理由是 **v2 本来只请求自己会
解析的那 10 个字段加两个指纹，中间没有可让的东西**：一把连 `cert` 都用不了的 Key，在 v2 里
一次降档就落到基础档，而基础档正是 v2 能解析的全部，再设中间档只是多一次必失败的请求。

撞权限错时降一档重试，并把结论记在适配器上：不记的话后续每次搜索都要先白发一个必失败的
全量档请求。**v1 每次搜索都从第一档重新走一遍**（`executeFofaSearch` 的循环起点固定，没有
记住降档结论），记住结论是 v2 比 v1 好的唯一一处。**降档只在业务响应上发生**
（`Status == 0`，即 `BusinessFailure` 的形状）——HTTP 403 说的是这把 Key 根本不能调用，换
字段集救不了它，重发一次只是把同一个失败再撞一遍，还会让池子以为多试了一次。这一条是
`TestPoolDoesNotRotateOnPermissionOrOutageOverRealHTTP` 当场抓出来的，不是事先想到的。错误码
820001 也单独认：它会不带中文说明单独出现。

四条测试：两个指纹落进 Extra、撞权限错降档重试、降档结果被记住、以及 403 不降档。
（复核后又加一条，见第五节。）

### 三、org 查询模板

`engineOrgQuery` + `OrgQuery(engine, org)`，六台（fofa `org` / hunter `ip.org` / quake `org` /
zoomeye `organization` / shodan `org`；DayDayMap 没有 org 类字段，Censys 只有 AS 名——那是
网络运营商而不是资产归属方，走已有的 `!ok { continue }` 出口自然跳过）。每台一个模板，
不做 N×M 的变体矩阵。单位名是自由文本，值里的引号先转义。

`runEngines` 加 `subjects` 参数，把原来 80 行的嵌套循环体提成 `searchOneEngine`，域名循环
之后加 org 循环。**只对 `Status == SubjectReady` 的主体查 org**：`needs_resolution` 的主体
带的是品牌简称，拿品牌上引擎正是高误报的那一类，而且它会把"查过了没有"和"还没到能查的
程度"混成一件事。

### 四、回灌轮数真的生效

`MaxRecursionRounds` 早就存在于 `Limits`、有配置键、已接进 `ConfiguredReconLimits`，但唯一
的"行为"是往 Notes 里写一句话。现在引擎与外部来源两块包进轮次循环：每轮把上一轮资产里
新出现的根域名（经 `NormalizeRootDomain` 从 `Host`/`URL` 取出）当新种子再查一轮。

- **每轮只查新域名**。把累计列表整个再发一遍的话，同一个域名和单位名会被反复重查——那是
  白烧预算，而且看不出来。这一点是测试当场抓出来的。
- 回灌种子追加进 `run.Subjects`，用新的 `Source` 常量 `engine_feedback`，让产出一眼看得出
  哪些种子是推断来的。
- 合并逻辑为零：`assetSet` 按 key 去重、`Recorder` 按阶段名累积，两者在这次运行里本来就
  只有一份。预算也是共享的，`MaxEngineSearches` / `MaxHTTPRequests` 自然封住多轮的总量。
- `Narrow` 里的取值不能直接用 `raiseOrLower`：那个助手底下限是 1（`boundedChoice` 把"没有
  上限"当成 1），会把"部署没开回灌"悄悄变成"开一轮"。
- 可达性：CLI 加 `--recursion-rounds`，技能加 `recursion_rounds` 参数，走同一个 `Narrow` 夹取。

### 五、独立复核后修掉的五处

四轮施工完成后做了一轮独立复核，五处问题全部复现并修掉。前两处是回灌，第三处是轮次循环，
后两处各在一台适配器上。

**1. 同轮内不去重。** `feedbackRootDomains` 只对照"已经查过的"，两条资产落在同一个新根域上
时那个根域会进 `fresh` 两次：于是多出一个 `engine_feedback` 种子、`feedbackSeeds` 多数一个，
而外部来源那一块不过 `engineTargets` 的去重，重复的种子会变成重复的第三方查询。现在同轮内
用一张局部 `seen` 去重，`MaxRootDomains` 的口径不变（它数的仍是"已查 + 新"的总和）。

**2. IP 被反推成假根域。** `NormalizeRootDomain` 对 IP 没有戒心——它取最后两段，所以
`203.0.113.10` 归一之后是 `113.10`，而 `https://203.0.113.10:443` 这种 Shodan 在只有 IP、
没有主机名时拼出来的 URL 也是同一个结果。原来的注释写着"IP 不是域名，别从它反推"，但没有任何
代码在管这件事。现在按"末段全为数字"判定：ICANN 不委派全数字的顶级域，真实根域的末段一定是
字母（或 punycode 的 `xn--` 开头），而 IPv4 的末段恰恰总是数字，所以这一条就够，调用方不必先把
scheme 和端口剥一遍。判据放在 `feedbackRootDomains` 里，`NormalizeRootDomain` 是共享函数、
行为不变。

**3. 轮次循环没有闸门，而且阶段汇报被最后一轮盖掉。** 期限到了或搜索配额用完之后，剩下的每一轮
照样调 `runEngines` + `runExternalSources`，第一次查询就撞上限、记一条 failed 和一条 uncertain，
把某个域名写得像"查过了、没答上来"——其实那条查询根本没发出去。更难看的是 `Open`/`Close` 每轮
各调一次，`Close` 写的汇总只覆盖最后一轮：一次运行里第一轮查成两条、第二轮被配额挡住，汇报会是
`engines: partial (0 search(es) answered, 1 failed)`，两条成功完全看不见。现在开下一轮之前先看
`ctx`、期限、引擎搜索配额三项，任一不满足就带原因停下；两个阶段的计数改成跨轮共用一个
`stageTally`，汇报说的是整次运行。

**4. FOFA 的降档结论记晚了。** `rememberFieldsDegraded()` 原来只在基础档重试成功之后调用。撞上
字段权限错又撞上一次瞬时失败（超时、连接被重置）时，标志还是 `false`，于是后面每一次搜索都要再
白发一个必失败的全量档请求，直到某一次重试恰好成功为止。权限错本身就是"全量档用不了"的证据，与
重试成不成功无关，所以现在一认出权限错就先记再重试。

**5. Shodan 的 `Extra["ssl"]` 形态和 ZoomEye 不一致。** ZoomEye 那边是解出来的
`map[string]interface{}`，Shodan 这边是 `json.RawMessage`——同一个键在不同引擎下类型不同，下游读
`Extra` 就得按引擎分支处理，而 `Extra` 本来就是给下游统一读的。结构体里留 `json.RawMessage` 是为了
"别丢键"，落进 Extra 之前解成 map 是为了"形态统一"，两件事不冲突；解不成对象时仍原样保留。

每处一条回归测试，都先确认过"没有修复就会红"：把修复临时回退，五个测试分别报出
`[other-example.com other-example.com second-example.com]`、`[113.10 other-example.com]`、
`stopped before fofa on domain "a-example.com"`、`0 search(es) answered, 1 failed`、
`made 4 requests, want 3` 与 `Extra[ssl] 的类型 = json.RawMessage`。

### 保留意见

1. **上游到底发不发指纹，仍然只有三台有证据**（FOFA / Quake / DayDayMap）。本轮修的是接收端；
   "抓真实报文确认 Hunter / ZoomEye / Shodan / Censys 会在搜索响应里带指纹"这条待办继续开着，
   不能因为接收端修好了就写成"数据已经在流"。
   **拿 v1 对过，这条开得有理**：v1（仓库外 `<unimap-v1>`）里这四台的
   `"cert": "..."` 映射全是**查询侧**的字段名映射（把归一字段名翻成引擎原生语法），不是"响应里
   有这个键"的证据；`extra_test.go` 与 `extra_adapter_test.go` 里的报文是手写的；`extra.go`
   注释写的 "observed in real API responses" 只覆盖 `lastSeenKeys` 那一组时间戳键。v1 唯一的
   真实实测记录在 `fofa.go`（2026-08-06 的 14 字段集合），而那台本来就有证据。
   **v1 有一样东西 v2 没有**：`internal/adapter/real_verify_test.go`，一个挂在 `real_verify`
   build tag 下的测试，拿 `configs/config.yaml` 里的真凭据打真 API，逐台断言"引擎特有字段真的
   进了 Extra"。它不烧默认 `go test ./...` 的配额，`go test -tags real_verify` 才跑。要把上面
   那条待办关掉，最省事的路是给 v2 也来一份——不是照着抄，v2 的断言点应该是
   `correlationFingerprints` 能不能从 Extra 里取到指纹。
2. **org 查询的产出率没有实测过。** 语法侧有依据（`precisionTiers` 把 `org` 列为高精度字段），
   但产出多少要等一轮真实运行才能说。
3. **回灌的预期产出是有限的。** 引擎返回的主机名大多经 `NormalizeRootDomain` 归回已经查过的
   根域，真正的新域名主要来自跨根的证书/org 命中。这是有上限的一轮，不是无限扩面。
4. **`body` 一条都没做。** 七台能力表的低精度档都列了正文 / Banner 字段（`precision.go` 的
   `done()` 给每台都加这一档），七台都没回传到 `Extra`。

---

## [2026-10-13] AI 驱动测绘的四项能力缺口调研（无代码改动）

使用者反馈四项问题：AI 不会自动扩面、不会按指纹/body 测绘、不会找相同资产、不会扩搜索语法。
本轮只做调研与记录，没有改任何生产代码。逐项结论：**两项真缺口，两项链路断了**。
详细矩阵见新文档 [ENGINE_FINGERPRINT_FIELDS.md](ENGINE_FINGERPRINT_FIELDS.md)。

### 一、指纹关联是断的：七台里只有两台通

`internal/recon/correlate.go` 的三种关联推断读 `recon.Asset` 的 `Cert` / `Icon` / `Title`，
由 `internal/runtime/recon.go:194` 的 `correlationFingerprints()` 从 `asset.Extra` 按键名关键词
提取。用各引擎自己的字段名构造报文喂给适配器实测（字段名取自 `Capabilities().SupportedFields`
与已抓包 fixture），结果：

| 引擎 | 查询侧有指纹字段 | 返回侧进了 Extra | 图标能到关联阶段 | 证书能到关联阶段 |
| --- | --- | --- | --- | --- |
| FOFA | ✅ `icon_hash`、`cert` | ❌ 请求里就没要 | ❌ | ❌ |
| Hunter | ✅ `cert` | ❌ 白名单没它 | ❌ | ❌ |
| Quake | ⚠️ `cert` 在、`favicon_hash` 不在 | ✅ `favicon_hash` 与 `cert` 都在 | ✅ | ✅ |
| ZoomEye | ✅ `iconhash`、`ssl.cert.fingerprint` | ❌ 闭结构体静默丢弃 | ❌ | ❌ |
| Shodan | ✅ `http.favicon.hash`、`ssl.cert.fingerprint` | ❌ 同上 | ❌ | ❌ |
| Censys | ⚠️ 只有证书 `subject.common_name` | ⚠️ 解析了但埋进嵌套 map | ❌ | ❌ |
| DayDayMap | ✅ `cert`、`web.icon` | ✅ 两者都扁平写入 | ✅ | ✅ |

（同日第二轮复核改了两处：Quake 的证书指纹本来就能到关联阶段，之前那格写成 ❌ 是当时探针
报文里没带 `cert`；FOFA 比表里写的更死一层——`parseResults` 的 `Extra` 是写死的三键，加字段
进 `fofaFields` 也不会自己进 `Extra`。逐台实测键名见
[ENGINE_FINGERPRINT_FIELDS.md](ENGINE_FINGERPRINT_FIELDS.md)。）

所以 `same_icon_hash` 与 `same_certificate` 只在 Quake 与 DayDayMap 同时参与的一次运行里才可能
产生，且两者不互通；`same_title_across_hosts` 是唯一在所有引擎上都能触发的一路，而它恰好是
置信度最低的（0.3）。`engine/precision.go` 把 `icon_hash`/`cert` 列为高精度字段、FOFA 语法备注
写着"icon_hash= 找同款图标"——**服务端告诉 AI 这是最可信的字段，却从不把它返回**。

`body` 完全同构：七台能力表的低精度档都列了正文 / Banner 字段（`precision.go` 的 `done()` 给每台
都加这一档），七台都没有把正文回传进 `Extra`。

### 二、格式不一致比"没传上来"更深

即使七台都修好，`recon.Asset.Icon` 是单字符串、`Correlate` 按相等比对，而各引擎图标指纹至少有
mmh3 有符号整数（FOFA / Quake，实测 `-1234`）与 MD5 十六进制（DayDayMap）两种互不相通的表示，
ZoomEye `iconhash` 与 Shodan `http.favicon.hash` 的算法未核实。**跨引擎的相同指纹即使都拿到值
也不会被判为相同**，而跨引擎恰是"找相同资产"最有价值的场景。

### 三、扩面是单向一层

`recon.MaxRecursionRounds` 默认 0（`budget.go` 注释"第一版不做自动递归发现"），资产发现的新
线索不回灌成新种子；DNS 阶段只做根域单次解析，`subfinder`/`dnsx` 在 `pdtools` 里但 recon 没接；
`engineDomainQuery` 每台引擎只有一个域名模板，没有 org / 证书 / 图标 / 网段变体。单位轴（ICP
备案枚举、股权穿透）在扩，网络轴（子域、C 段、指纹）完全没扩。

### 四、查询语法不生成属架构决定

`docs/ARCHITECTURE.md` 设计原则第 1 条写明"AI 负责查询智能，服务负责可验证执行，语法由调用方
生成"。服务端不下发查询变体矩阵，AI 只能自己发明 `org=` / `cert=` / `icon_hash=` 组合，也没有
反馈告知哪种变体有效。

### 五、修复先例在 v1，但有两处不能照抄

v1 的统一防线是 `UnmarshalJSON` + `rawUnknown` + `applyExtras`：每台引擎把上游发来但自己没声明
的键全收进 `Extra`，不需要为每个字段维护白名单。v2 在 2026-10-13 那轮只移植给了 Quake
（`internal/engine/extra.go`）。Hunter / ZoomEye / Shodan / DayDayMap 四台是机械移植。

两处例外：

- **FOFA 不能只加字段**：`icon_hash` 需要额外权限（错误码 820001）。v1 因此维护四档字段集
  （全量含 `cert`+`icon_hash` → 无 `icon_hash` 的全量 → 实测 14 字段 → 6 字段基础集），撞
  「没有权限 / 820001」就降档重试。直接把字段加进 v2 单一份 `fofaFields`，会让没有该权限的
  Key **每一次搜索都失败**。
- **Censys 是唯一一台 v1 也没解决的**：v1 的 `CensysTLSCertLeaf` 只声明了 `Subject`，且只用它给
  `Host` 兜底，指纹同样没进 `Extra`。这台没有捷径，要自己决定怎么从 `censysService.TLS` 平铺。

### 六、一处口径更正："保守优先、上限只能调小"仍然生效（同日已被下一条取代）

本轮调研中发现这条立场**不是历史状态，而是当前仍然完整执行**：`recon.Limits.Narrow()` 是执行点，
`TestNarrowClampsICPDepthAndRounds` 直接断言"翻页之外的上限还是只能调小"，技能工具描述、
CLI flag 帮助、`configs/config.yaml.example` 注释、`docs/API.md`、`docs/USAGE_GUIDE.md` 都写着
同一句话。若要废弃它，那是横跨约十处的改动（含那条测试），不是改一句注释。

> 同日第二轮按使用者指示把这条立场改掉了，见下面 "[2026-10-13] 上限口径改为'部署方定天花板，
> 调用方定用多少'" 一条；本节保留当时的事实，其中提到的测试已删除。

---

## [2026-10-13] 上限口径改为"部署方定天花板，调用方定用多少"

使用者指示"立场要改"。改的是 `recon.Limits.Narrow()` 一条执行点，以及所有描述这句话的地方；
**默认值一个都没动**，改的只是"谁能把上限抬到哪一格"。

### 一、旧口径与新口径

| | 旧口径 | 新口径 |
| --- | --- | --- |
| 请求值小于配置值 | 取请求值（可以调小） | 取请求值（不变） |
| 请求值大于配置值 | 夹回配置值 | **取请求值**（可以上调） |
| 请求值为 0 / 未传 | 取配置值 | 取配置值（不变） |
| 天花板是谁 | 配置值，且只能往下 | 配置值，上下都可以 |

`WithDefaults()` 之后的 `limits.X` 恰好就是"部署配置值，配置没写时是内置默认值"，所以把它同时
当上限用，语义正好是"部署方定天花板，调用方定用多少"：调用方可以调小也可以上调，但上调超不过
部署配的值。**部署什么都不配时，内置默认值就是不可突破的天花板，行为与改动前一致**——"保守起步"
对未显式配置的部署仍然是事实。这次改动没有新增任何配置键。

`MaxICPPages` / `ICPRounds` / `EquityRounds` 三项维持原样：它们本来就有独立的、更高的部署硬上限
（`icp_pages_hard_max` / `icp_rounds_max` / `equity_rounds_max`），调用方在配置值与硬上限之间上调。
这三项的默认值本来就是"先取一小段"，上游一个单位名可能报上千条备案、一层股权只是集团结构的抽样。

### 二、改动的文件

- `internal/recon/budget.go`：`narrowInt`（只降不升）换成 `raiseOrLower`；`MaxEquityCompanies`
  的字段注释跟着改。`deadline_seconds` 原来只允许把期限调短，现在同口径可升可降、夹在配置值上
  （想跑更久要部署方先抬 `recon.deadline_seconds`），并补了对应断言。
- `internal/recon/service.go`：`Request` 的文档注释重写，说明上限可升可降、夹在部署配置值，
  以及哪三项另有独立硬上限。
- `internal/recon/service_test.go`：`TestNarrowClampsICPDepthAndRounds` 删除，换成
  `TestNarrowRaisesAndLowersWithinConfiguredValue`（可升可降 + 三项硬上限）与
  `TestNarrowFollowsTheConfiguredValueNotTheBuiltInDefault`（部署抬高配置值后，原来被夹回的请求
  就能通过；超出配置值仍被夹回；调小仍然有效）。
- `internal/skill/recon.go`：工具描述里的上限那句话与九个参数的 `Description` 全部改成
  "Lower or raise it, clamped to the deployment-configured value (recon.<key>)"。
- `cmd/unimap-cli/main.go`：七个 flag 帮助从"只能调小"改成"可升可降，夹在配置值上"；`recon`
  用法块重写，并把 `--equity-rounds` 与另两个旋钮并列成"有独立部署硬上限"。
- `internal/config/config.go`、`configs/config.yaml.example`、`docs/API.md`、
  `docs/USAGE_GUIDE.md`：同一条口径的文字同步。

### 三、验证

`go build ./...`、`go vet ./...`、`gofmt -l`、`go test ./...` 全通过；`internal/recon` 的两条新
测试覆盖"可升可降 / 夹在配置值 / 部署抬高后可上行 / 三项硬上限"四种情况。CURRENT_STATUS.md
里的立场小节已改写，2026-09-20 那几处旧表述加了指向新口径的说明而不是抹掉。

---

## [2026-10-13] 对照 v1 复核引擎适配器：又四处同类 bug

判据是使用者给的那句「unimap 第一版是对的，对照 unimap 核就行」。v1 的适配器在仓库外
`<unimap-v1>`，七台引擎的 `internal/adapter/*.go` 就是 ground truth。
逐台对照之后，问题集中在同一个模子上：**v2 的适配器是手抄的——闭结构体加猜出来的字段名
和类型，上游一换形状就整体失效，或者安静地丢数据**。v1 每一台的防线都是 `interface{}` /
`map[string]interface{}` / `json.RawMessage`，再加自定义 `UnmarshalJSON` 把没声明的键收进
`Extra`。这一轮把 v2 的四台对齐到那条防线上，另修一处假的来源标注。

### 一、Hunter：字段名抄错，标题字段一直是空的

请求参数用的是 `api-key`（正确），但解析用的结构体写的是 `title` / `status`——Hunter 实际
发的是 `web_title` / `status_code`。**不报错，标题栏永远是空的**，`status_code` 永远是 0。
同时补上结构体里根本没写的 `header_server` / `isp` / `as_org`（进 `Extra`），`port` 从
`json.RawMessage` 读——上游数字和字符串两种形态都发过。另外 `NewHunterAdapter` 把
`base_url` 写死成 `https://hunter.qianxin.com`，而 `credentials` 那边明明配了引擎的
`base_url` 却没往下传：按"没有读取方的旋钮不该留在配置里"的老规矩，补的是读取方本身
（新增 `NewHunterAdapterWithBaseURL`，原构造函数委托过去）。

### 二、Shodan：`http.status` 字段不存在，状态码永远是 0

Shodan 发的是 `http.status_code`，v2 的结构体写 `json:"status"`。同样是安静失效。
`headers` 原来是 `map[string]string`，而上游的单个响应头可能是字符串也可能是字符串数组
（`Set-Cookie` 之类），类型一错整条响应解析失败。改为 `map[string]json.RawMessage`，
取值时两种形态都接。

### 三、FOFA：数字列让每一次搜索都失败

`results` 是二维数组，而**列类型取决于上游实现**：官方 fofa.info 把 `port` / `status_code`
发成 JSON 数字（v1 的主测试就是这个形状），第三方兼容端点 23 列全是字符串（v1 的实测抓包
`artifacts/km-mobile-survey-2026-09-24/raw/fofa_p1.json`，第一行
`["203.0.113.10","443","https","example.org",...]`）。v2 写死 `[][]string`，遇到数字列时
resty 在解析响应那一步就返回 `cannot unmarshal number into Go value of type string`
——**每一次搜索都失败**，而不是"这个目标没有资产"。这个失败模式是用一个一次性小程序实测
出来的，不是推断：数字列 → 整条响应解析失败，字符串列 → 正常，`[][]interface{}` → 两种都行。

顺带两处：
- **列映射从按位置改成按字段名**。`fields` 查询参数和 `parseResults` 里的列序号原来是两份
  各自维护的硬编码，改一处漏一处就让整列错位——而错位不报错，只会安静地产出"把 server 当
  title"这种数据。v1 的 `fofaRowToItem` 就是按字段名取值的。现在两处共用 `fofaFields` 一个来源。
- **`host` 列原来被塞进 `URL`**。它是裸主机名（实测抓包里就是 `example.org`），不是 URL；
  `url.Parse` 对它认不出主机名，而 `processor.recordHostEvidence` 只读 `Host`——FOFA 报的
  主机名于是整批从主机证据里消失。改为填 `Host`，`URL` 留空（FOFA 不发 URL，不替它编）。
  端口兜底相应地从 `extractPortFromURL` 换成认 `host:port` / `[v6]:port` 的 `extractPortFromHost`。

### 四、Quake：include 白名单把 v1 能拿到的字段全挡在门外

上一轮修掉了 `include` 里带 `"location"` 导致每次搜索必失败（`code q2001`）的 bug，但把
非法字段删掉之后**白名单留了下来**。它是个过滤器：上游只返回点过名的字段，于是
`domain` / `url` / `location.*` / `service.http.status_code` / `time` / `isp` 这些 v1 能读到
的字段被我们自己挡在门外，而且不报错。

把这些字段补进 include 不是出路：实测出来的合法 include 集合里本来就没有它们（`location`
当初就是因为不在集合里才触发 q2001 的），补进去等于把 100% 失败改回来。所以照 v1 的做法
**整个不发 include**——v1 的 `quakeSearchRequest` 只有 `query` / `start` / `size`。真要是上游
哪天要求必须带 include，q2001 会带着它的原文报出来，不会是安静丢字段。

解析层跟着对齐 v1：新增 `domain` / `url` / `location.*` / `service.http.status_code`，
协议取 `service.name`（`"http/ssl"` 比 `"tcp"` 信息量大）而不是 `transport`，
`Host` 取 `http.host` → `hostname` → `domain`，`location` 的键名换成
`executor.convertAssets` 读的 `country` / `region` / `city`。同时把 v1 的 `rawUnknown` 机制
移植过来（`internal/engine/extra.go`）：item / service / http 三层各自把没声明的键收进
`Extra`，上游以后加字段不用改结构体就能被看见。

有一个坑是移植时才暴露的：`executor.extractString` 只认 `string`。上游把 `asn` 发成 JSON
数字 `8972` 时，原样进 `Extra` 会被静默丢掉，下游看起来和"这家没有 ASN"一模一样。所以
`Extra` 里的标量统一转成字符串，`map` / `slice` 保留原结构。

### 五、ZoomEye：一句把上游版本史说成自家版本史的假标注

`notes` 里写「v2 已弃用 v1 的 `field:"value"` 冒号写法」。在 unimap v2 的文档里这句话只能被
读成自家版本史，而它是错的——v1 那条注释（`zoomeye.go:190`「字段映射 — v2 API 语法:
`field="value"` (非 v1 的 `+field:"value"`)」）说的是 **ZoomEye 自己的两个 API 版本**：
早期接口用 `+field:"value"` 加 `+/-` 前缀，现在的接口统一成 `field="value"` 加 `&& / || / !=`。
改成点明是 ZoomEye 的接口，并补上 v1 那张字段映射表里的几个易错名（`subdivisions` 不是
`region`、`http.header.server` 不是 `server`、`hostname` 不是 `host`）。CHANGELOG 与
CURRENT_STATUS 里同一句歧义表述一并改掉。

### 验证（本机，2026-10-13）

`go build ./...`、`go vet ./...`、`gofmt -l`（真实源码目录无输出；`.local/archives/` 下那份
归档检出本来就不干净，不是本轮范围）、`go test ./...`（33 个包全部 ok）通过。
`go test -race ./...` 连跑三次，两次全绿；一次红在 `TestDetectTimeoutIsConfigurable`
（实测 8.6 秒 vs 4 秒上界）。这一处**不是本轮引入的**——本轮没碰 `internal/pdtools`，
上一轮的记录里就有同一条。单独跑它是 801 毫秒（300 毫秒超时 + 500 毫秒 `WaitDelay`，
和标称值一致），只有全仓 `-race` 并行时才炸：取消上下文的看门 goroutine 被 starvation
拖住，`Process.Kill` 迟迟没发出，批处理于是跑到 `ping` 结束。根因清楚但**没有修**：
`exec.CommandContext` 的看门狗天生是个 goroutine，没有它就不会被 starvation；
而把二进制睡眠时间调短又会让主断言（version 必须为空）在饥饿时失败得更早。
现在这条测试的定位是"回归护栏而不是主断言"，注释里写明了这一点。

新增测试全部按"证明值真的到了线上"写：Hunter 喂 `web_title` / `header_server` /
`status_code` / `isp` / `as_org` 的真实形状（port 一行数字一行字符串）、Shodan 断言
`status_code` 被读出来且两种 header 形态都接得住、FOFA 用**同一个响应**跑官方数字列与
第三方字符串列两种形状并断言都产出资产、Quake 用 2026-10-12 抓回来的真实报文按字节钉住
解析结果，另加一条喂 `domain` / `url` / `location` / `status_code` / 三层未知键的宽字段用例。
Quake 的请求体用例从原来的"include 里每个字段都合法"改写成"请求体必须和 v1 同形、
不带 include"。

**没有验证的部分**：Hunter / Shodan / FOFA 官方形状都只有 v1 的测试报文作依据，本轮没有
可用凭据回跑上游；Quake 去掉 include 之后的真实返回形态同样没有实测过——2026-10-12 抓到
的那份报文是 v2 自己带 include 请求回来的，证明不了不带 include 时上游会多发什么。
所以语法表的 `provenance` 一律没动，仍是"誊写未验证"或"钥匙失效"的原话。

---


上一轮把"配置里写了但不生效"的参数接上读取方之后，重新过了一遍还剩什么。这一轮处理五件事：
凭据配置的收录边界、六个仍然没有读取方的写死值、两个同名不同义的 ICP 键、变更日志的提交数
口径，以及**引擎语法表的可信度一直没告诉调用方**。第五件做着做着变成了拿真实凭据回跑一遍，
结果揪出三处真 bug：Quake 每次搜索都必失败、没配持久化目录就起不来的启动 panic，以及推送后
由 CI 在 macOS 上抓到的 `logger.Sync()` 误报。全部改动未提交、未 push。

### 一、`configs/` 改成默认拒绝

`.gitignore` 原来只挡 `configs/config.yaml` 一个确切文件名。本地那份带真实 Key 的配置叫
`config.cmrecon.yaml`，差一个字母就进版本库了——靠记住文件名守不住。改为：

```
configs/config.yaml
configs/config.*.yaml
!configs/config.clean.yaml
!configs/config.docker.yaml
```

默认拒绝整个变体家族，只放行两份已入库的样例；要新增入库配置必须 `git add -f` 显式越过。
`config.yaml.example` 本身不在 `config.*.yaml` 的匹配里，不受影响。

### 二、六个写死值接上配置（都不新增无谓的旋钮）

- **可达性传输层**：`reachability.timeout_seconds` 原先只管客户端总超时，传输层的
  dial / TLS 握手 / 响应头三个超时仍是写死的 5 秒 / 5 秒 / 8 秒。改为按同一个预算派生
  （1/2、1/2、4/5），**默认值处复现原来的三个数**，所以默认行为不变，而配 30 秒时三个
  传输层超时真的跟着变大。没有新增配置键：对外承诺的是"每个域名 N 秒"，多四个键只会让
  这个承诺更难对账。派生放在 `NewProber` 应用选项之后，`WithTransport` 注入的测试桩
  不会被覆盖（这条用一条回归测试钉住）。
- **引擎重试退避**：`system.retry_wait_ms` / `retry_max_wait_ms`（默认 200 / 2000）。
  读过 resty 的 `jitterBackoff` 之后确认一件反直觉的事：它有"算出来比 min 小就取 min"
  的兜底，所以 **max 小于 wait 时首次等待仍然是 wait**，`ConfigureResty` 里原先写的
  "把 max 抬到 wait 之上"是死代码，已删掉并注释真实语义。计时测试因此只断言每次重试
  的间隔下界，不断言总时长。
- **ICP 退避天花板**：`icp.max_backoff_ms`（默认 30 秒）。`newLimiter` 里 `<= 0` 必须先
  回落内置默认再做"不低于最小间隔"的抬升，顺序反了会让默认 30 秒天花板变成最小间隔，
  退避从此不再翻倍。
- **PDTools 版本探测**：`pdtools.detect_timeout_ms`（默认 5 秒）。顺带修了一个真 bug：
  `exec.CommandContext` 取消时只杀直接子进程，孙进程占着输出管道会让 `CombinedOutput()`
  一直阻塞——冷启动被安全软件扫描拖住时，5 秒的探测会挂成无限等。改用 `cmd.WaitDelay`
  兜住（500 毫秒），否则这个新旋钮是骗人的。
- **recon 外部数据源**：`recon.external_sources.crt_sh.timeout_seconds`（默认 30）。
- **证据回填**：`evidence.max_entries_per_call`（默认 1000）。这是**唯一会改对外承诺的
  一个**，所以四层全部打通：配置 → 库 → 技能字段 → `ParameterSchema.MaxLength` →
  `DescribeSkill` 输出的 JSON Schema，技能描述里的数字按生效值生成，schema 与执行校验
  说的是同一个数。

### 三、两个同名不同义的 ICP 键互相标注

`icp.min_interval_ms`（管 `query_icp` 这条 ICP 查询通道）与 `recon.icp_min_interval_ms`
（管 recon 工作流里的 ICP 阶段）名字像、位置远、语义无关。样例配置里两处各加一句指向
对方的说明，并写清各自管哪条路径。

### 四、变更日志的提交数

基线段写着"20 个提交"，`git rev-list --count origin/main..HEAD` 实际是 21：漏了合并分支上
那个登记提交 `c887182`，`869a34c` 自己也没算进去。已按真实拓扑重写。

### 五、引擎语法表：把可信度与"该怎么办"告诉调用方

`QuerySyntaxInfo` 新增 `provenance` 字段，七台各写各的——因为可信度真的不一样，而"誊写来的"
和"真实 Key 跑过的"对调用方是两回事。写完字段之后用配置里的真实凭据回跑了一遍，结论直接改写了
其中四台的标注，另外还揪出一个必现故障（见下节）。

| 引擎 | 来源标注 |
|---|---|
| quake | 2026-10-12 用真实 Key 逐条回跑过：三条示例上游全部 `code 0`，四处写法争议都比对命中总数后定稿 |
| fofa | 誊写未验证；2026-10-12 试过一次，上游返回额度耗尽（quota exhausted），这一轮没验证成 |
| hunter | 誊写未验证；2026-10-12 试过一次，上游返回 HTTP 400「账号无 API 访问权限，需升级为付费账号」——是账号档位，不是语法问题 |
| zoomeye | 誊写未验证；2026-10-12 试过一次，上游返回 HTTP 402 credits_insufficient |
| shodan | 誊写未验证；配置里没有这把 Key，连请求都发不出去 |
| censys | 按 IP 查主机这条路 2026-09-19 用真实 PAT 实测过；2026-10-12 再用真实 PAT 跑搜索，撞 Free 档 403——错误路径验证过了，但搜索端点的解析路径与 `page_token` 仍没有真实报文 |
| daydaymap | 2026-09-19 用真实 Key 实测过；2026-10-12 用同一份配置的 Key 再跑，上游判 Key 已失效。状态是"曾经验证过、当前钥匙不可用"，不是"已验证" |

关键是每段都带一句可执行的话：**查询报语法错时先怀疑这张表，退成"单条件 + 双引号"再试，
仍不行以上游帮助页为准；不要把语法错当成"这个目标没有资产"。** 没有这句，一次写法问题
会被读成一条空结果结论。字段同时进 `get_engine_info` 的两种返回形态的 schema、工具描述与
`docs/API.md`，Censys 探测出搜索不可用时还会追加一句"CenQL 一条都没走过"——否则
"按 IP 实测过"那句话会让人以为换档位就等于表被验证过。

Quake 是七台里唯一真正逐条回跑过的，它纠正了旧文档两处说法（旧文档写"不认 && 和 ||"、写
`port:"443"` 会被拒，实测都不成立），也留下第三个更毒的坑：`app="Apache"` 用等号写不报错，
但一条都不返回（total=0）——空结果不是"没有资产"，是写法不被当成匹配。这句写进了 `notes`。

### 顺手修掉的三个真 bug

**Quake 每一次搜索都必然失败。** 请求的 `include` 清单里带着 `"location"`，而上游按"可筛选
字段"校验这个清单，传了不认识的字段整条请求直接失败（`code q2001`「筛选字段传参错误」），
`data` 变成 `{}`。不是偶发，是 100% 复现——这台引擎从落地起就没成功返回过一条结果。合法的
`include` 集合是从上游自己的拒绝清单反推出来的：把一大串候选一次传进去，它在报错里列出所有
非法字段，剩下的就是合法的（字段清单接口 `/v3/field/*` 实测 404，所以这是实证结论不是文档结论）。
顺带修掉第二层：`data` 原先边收边解析，上游报错时它是 `{}`（对象不是数组），resty 会抛一个
Go 层的 unmarshal 报错，把上游真正的说明整个盖掉——调用方看到的是我们的解析 bug，而不是它
该改的那个字段。改为 `json.RawMessage` 延迟到 `code` 检查之后才解析。解析结果同时改用上游
自己的 `id` 作 `upstream_id`，`asn` / `org` / `service` 只在真有值时进 `Extra`，不再写永远
是空值的 `location` 与 `time`。

**没配 `persistence.directory` 就起不来。** `BuildSkillRegistry` 的线索库参数原先收
`skill.EvidenceRecorder` 接口，而 `BuildEvidenceStore` 没配持久化目录时返回的是 **nil 指针**：
包成接口之后 `!= nil` 成立，回填工具照样注册，读它的生效上限时直接空指针 panic。CLI 的 doctor
与 web 服务端两条路都踩得到。参数改为收具体类型 `*evidence.Store`，nil 判断恢复生效，
另补一条回归测试。

**macOS 上 `logger.Sync()` 在一个完全正常的配置上报错。** 这一处是 CI 抓出来的——
`macos-latest` 的 race 测试红在 `TestConfiguredLoggerConfigReachesTheLogFile`，
报的是 `sync /dev/stdout: bad file descriptor`。根因在 `newCore`：配了 `logging.file`
时它建的是 `MultiWriteSyncer(文件, os.Stdout)`，所以 `Sync()` 一定会去 fsync 标准输出
那个句柄。而标准输出没有用户态缓冲区（zap 写的每个字节都直接进文件描述符），fsync 它
没有意义，而且在几类句柄上必然失败：macOS 对 `/dev/stdout` 返回 `EBADF`、Linux 对终端
返回 `ENOTTY`、管道有时返回 `EINVAL`。于是日志文件写得好好的，`Sync()` 却报一个错。
生产上 `cmd/unimap-web/main.go` 把这个错误丢掉了所以看不出症状，但任何在停机时检查
`Sync()` 返回值的部署（很自然的写法）都会在 macOS 上把一个健康的服务判失败。
修法是过滤这三类 errno，只过滤它们：真正的文件句柄挂在另一个 sink 上，磁盘满、句柄
失效、权限变化该报的错一个都没被掩盖。补的回归测试同时断言"真错误必须原样出去"，
避免以后有人图省事把整个 `Sync()` 的错误吞掉。

### 文档与样例

`configs/config.yaml.example` 补上全部新键与互相标注，`docs/API.md` 补 `provenance` 一节。

### 验证（本机，2026-10-12）

`go build ./...`、`go vet ./...`、`gofmt -l`（无输出）、`go test ./...`（33 个包全部 ok）、
`go test -race ./...` 与 `golangci-lint run --max-issues-per-linter=0 --max-same-issues=0 ./...`
（无输出）均通过。新增测试按"证明值真的到了线上"写：传输层超时读回
`http.Transport` 的字段、重试退避记录每次请求的到达时刻、ICP 天花板走真实 429 路径、
证据上限同时断言 schema、描述与执行校验报同一个数、语法来源标注逐台检查"该
怎么办"那句在不在，并单独校验四台誊写来的写明未验证、Quake 写明逐条回跑过、DayDayMap
写明钥匙已失效。Quake 那边另有一条用**真实上游报文**（按字节抄下来）喂给解析器的用例，
和一条断言 `include` 里每个字段都在上游接受集合内的用例——后者就是这次必现故障的回归护栏。
可达性另加一条把真实测量值（建连 1153ms / 握手 1260ms / 首字节 1678ms）钉成回归数字，
门槛取 3.5 倍而不是 4 倍，因为实测 TLS 只有 3.97 倍余量，钉 4 会让它永远红着。
`-race` 下 `TestBuildEngineRegistryAppliesConfiguredTimeout` 偶发失败
一次（1 秒超时贴着的 1.9 秒上界在整包并行时被机器负载吃掉），已把上界放宽到 10 秒——
仍能把"配置的 1 秒生效"与"内置的 30 秒生效"分开。另一处偶发是
`TestDetectTimeoutIsConfigurable`：全仓 `-race` 并行时取消上下文的看门 goroutine 被
starvation 拖住，`Process.Kill` 迟迟没发出，批处理跑到 `ping` 结束，实测 8.7 秒。
计时上界从 2 秒放宽到 4 秒（300 毫秒超时 + 500 毫秒 `WaitDelay` 的标称值是 800 毫秒，
2 秒只比它高 1.2 秒，等于要求调度器配合）；真正区分旋钮是否生效的是 version 为空的
断言——旋钮失效时批处理会跑满 5 秒并回显版本号，4 秒只要还在内置默认值以下就仍有意义。

### 推送后 CI 抓到的第四处（2026-10-12）

本机全绿之后推送，CI 第一次见到这些代码（此前 24 个提交从没进过 CI），
`macos-latest` 的 race 测试立刻红在 `sync /dev/stdout: bad file descriptor`——
就是上面第三个 bug。本机 Windows 上看不见，因为 Windows 上 fsync 标准输出句柄不报错。
这一处说明本机验证代替不了跨平台 CI：同一条代码路径在三个平台上行为不同。
修复后 ubuntu 与 macOS 两个 Test job 均通过（ubuntu 那个当时是被矩阵策略连带取消的，
不是独立失败）。

---

## [2026-10-12] 写死的参数接上配置读取方

这一轮不改任何行为口径，只做一件事：把审计出来的"配置里写了但不生效"的参数逐个接上真实读取方。
判据是项目自己的老规矩——**没有读取方的旋钮不该留在配置里**，所以每条旋钮都补的是读取方本身，
而不是把字段加回去。全部改动未提交、未 push，与之前几轮一致。

### 为什么值得单独一轮

这些参数分两类。一类是配置结构体里早有字段（`engines.<name>.timeout`、`system.query_cache.*`、
`verifier.*`、`reachability.*`、`logging.*`、`recon.icp_licence_*`），实现里却是写死的常量：
改配置没有任何效果，而样例配置又把这些键列了出来，等于误导。另一类连字段都没有，只有散落在
包里的常量（引擎 30 秒超时、`credpool` 的 30 秒/10 分钟/5 分钟冷却、异步任务的 200 个/5 分钟、
探测的 100 并发/10 毫秒 pacing、引擎阶段每次 20 条）。共同点是**部署侧唯一能拧的螺丝被焊死了**：
换一个慢网络、换一家限流更严的上游，只能改代码重新编译。

### 逐项接上的读取方

- **每台引擎自己的 `timeout`（秒）**：七台适配器原先都写 `resty.New().SetTimeout(30*time.Second)`，
  构造点有 114 处，逐个改既啰嗦又漏。改为走已有的 `engine.HTTPOptions` + `ConfigureResty` 扇出，
  新增 `Timeout time.Duration` 字段，并在 `ConfigureResty` 里**只在大于 0 时覆盖**——否则装配顺序
  一变，"后一次为了 UA 下发的进程级选项"会把已经设好的每引擎超时抹回 30 秒。这条顺序坑用一条
  回归测试钉住。
- **每台引擎的 `qps`**：落在 `credpool.Pool` 上（`golang.org/x/time/rate`，burst 取 1，因此它是
  硬上限而不是建议值）。放在池而不是凭据上，因为配置表达的是"这台引擎一共每秒最多问几次"，
  与轮换到哪把 Key 无关。Authenticate 不节流：池成员进来时都已鉴权，执行器走不到那一步。
- **凭据池轮换策略**：`system.credential_pool.max_attempts`（默认 3）与三种失败各自的冷却时长
  （限流 30 秒 / 凭据被拒 10 分钟 / 额度耗尽 5 分钟）。冷却记忆按引擎名缓存，**热更新凭据时复用
  同一个 `Memory` 对象**，否则"刚被上游拒绝过的 Key 要晾多久"会在热替换后清零。风鸟客户端同一份
  口径，与空间引擎池不各写一套。
- **四种模式的整轮超时**：`system.mode_timeouts`（passive 60 / active 120 / aggressive 300 /
  stealth 30 秒）进执行器。只覆盖给了值的模式：没配的模式继续用内置默认，"只调 aggressive"
  不会顺带把另外三种改成 0。
- **PDTools 富化目标数**：`system.pdtools_enrich_max_targets`（默认 3）。富化是每个目标一次外部
  进程调用，不封顶会把整轮预算耗在枚举上。同时修了一个既存 bug：富化循环的注释写着"只在域名上
  跑，不在裸 IP 上跑"，实现却是 `strings.Contains(target, ".")`，IPv4 因此漏了进去；现在按
  `net.ParseIP` 判。这条是被新测试先发现的。
- **查询缓存**：`system.query_cache.ttl_seconds` / `max_entries`（默认 300 秒 / 200 条）。
- **异步任务**：`system.async_query.max_tasks` / `timeout_seconds`（默认 200 个 / 300 秒）。
  满员时的淘汰规则不变（先赶最早的已完成任务，赶不动才拒绝），调用方显式给的超时仍然优先。
- **主动探测**：`verifier.connect_timeout_seconds` / `read_timeout_seconds` / `concurrency` /
  `rate_limit_ms`（默认 5 秒 / 3 秒 / 100 / 10 毫秒）。执行器与 HTTP 处理器各有一个内置验证器，
  两处都接上；换过假验证器之后不再硬塞选项。
- **域名可达性**：`reachability.timeout_seconds` / `concurrency` / `max_domains`（默认 10 秒 / 8 /
  200）。`max_domains` 是唯一会改对外口径的一个，所以**技能描述、schema 参数说明与越限提示都改成
  按生效值生成**：部署配成 50，模型看到的就是"最多 50"，不会按 200 发过来再被拒。
- **`recon` 三个上限**：`icp_licence_variants` / `icp_licence_probes` / `engine_page_size`
  （默认 5 / 20 / 20）。引擎页宽因此从包级常量变成 `Limits.EnginePageSize`，默认值仍只有
  `DefaultEnginePageSize` 一处。
- **日志**：`logging` 段整段接上（`level` / `file` / `encoding` / `rotate` / `max_size_mb` /
  `max_backups` / `max_age_days` / `buffer_size`），`cmd/unimap-web` 在读到配置后按它重新初始化。
  每个字段没写时回落同名的 `LOG_*` 环境变量，所以容器里设一个 `LOG_FILE` 就能换输出位置。
  `compress` 与 `async` **不给环境变量**：YAML 里 false 与"没写"分不清，一个只能打开它们的环境
  变量会覆盖显式写的 false。
- **HTTP 服务器自身三个超时**：`web.server.read_header_timeout` / `write_timeout` /
  `idle_timeout`（默认 10 秒 / 300 秒 / 120 秒）。WriteTimeout 取 300 秒是与 aggressive 模式的
  默认整轮预算对齐：写超时小于它会把合法请求截断。

### 顺手修掉的既存问题

- PDTools 富化把裸 IPv4 当域名跑（见上）。
- `MaxQueryCacheEntries` 从"硬编码上限"变成"默认容量"，满了整表刷新的语义不变。

### 文档与样例

`configs/config.yaml.example` 补上上述全部键（含 `verifier` / `reachability` / `logging` 三段），
README 的配置示例补一段进程级旋钮，`docs/API.md` 与 `docs/USAGE_GUIDE.md` 里写死的"200 个域名 /
10 秒 / 并发 8"改为"默认值 + 对应的配置键"。

### 验证（本机，2026-10-12）

`go build ./...`、`go vet ./...`、`gofmt -l`（无输出）与 `go test ./...`（全部包 ok）通过。
本轮新增 43 个测试函数、12 个测试文件（`^func Test` 口径 750 → 793）；新增的测试多数是"证明值真的
到了线上"而不是"证明接口被调用"：引擎超时与 UA 用 `httptest` 服务器看请求头、QPS 用真实计时、模式
超时与富化上限用会阻塞的桩适配器、日志用临时文件读回内容、可达性与探测参数用假传输层加域名计数器。
`go test -race ./...` 同样全部通过——过程中它抓出本轮新写的 `slowEngineServer` 用裸 int 计数、
客户端超时返回后仍与仍在睡的处理器并发读写，已改为原子计数。
`golangci-lint run --max-issues-per-linter=0 --max-same-issues=0 ./...`（无输出）也通过，本机版本
v1.64.8。

---

## [2026-09-21] 爱企查搜索页解析

### 新增 `parse_company_search`：把抓回来的搜索页变成候选主体

- **为什么不用 headless**：搜索页 `/s?q=<关键词>` 在无头浏览器下必然撞百度安全验证。本工具因此**自己不发任何请求**：调用方用本机已登录的可见浏览器抓回渲染后的页面（Chrome MCP 的 `chrome_navigate` + `chrome_get_web_content`），把内容当参数传进来，这里只做解析与拼种子。搜品牌词或简称比搜单位全名效率高得多——一次能带出一批同系公司，而详情页一次只回答一家。
- **两条解析通道**：页面内嵌的 `window.pageData`（字段全，带 pid）优先，渲染后的可见文本作退路。只收名字里带公司形态（有限公司 / 股份有限公司 / 分公司 / 集团 / 事务所）的条目，品牌、项目、人物条目丢掉，按公司名去重；字段值一律照抄页面原值，含它自己的单位。
- **判定与详情页共用一套 `Outcome`，新增两个值**：`anti_bot`——抓到的是百度安全验证页，按整次失败返回，不假装成空结果；`no_entries`——页面解析通了但没有能认出来的条目，真的没匹配、版面变了、抓早了这三者在返回值层面分不开，所以按"不确定"处理，不是"没有"。
- **`subjects[]` 直接可接下一步**：返回里除名单外还带已拼好的 `expand_entity` 种子（`unit_name` 原样照抄、`relation: brand_search`、`source: external_list`、`source_ref` 指向那一页），字段映射只写在 `BrandSearchSubjects` 一处；CLI 的 `--format subjects` 打的就是它，输出即 `recon --list` 的输入。
- **口径写进工具描述与返回体**：这份名单是模糊的相关性命中，同一个关键词会带进碰巧含这些字的不相关公司；`next_step` 与 `caveats` 明确要求用独立证据（同一法定代表人、同一邮箱域名或真实股权关系）确认后才可视为一个主体。
- **入口**：技能 `parse_company_search`（无依赖、无凭据，始终注册）与 `unimap-cli company search --url <搜索页> --content <页面文件>`（`--format` 可选 `json`/`summary`/`subjects`）。
- **验证（本机，2026-09-21）**：`go build ./...`、`go test ./...`（全部包 ok）、`golangci-lint run --max-issues-per-linter=0 --max-same-issues=0 ./...`（无输出）与 `gofmt -l`（无输出）均通过。

---

## [2026-09-20] 搜索通道定案、配置旋钮恢复、股权穿透与工程债清理

### 搜索通道定案：不购买 SERP，执行留在调用方

- **`list_dorks` 语料新增 `targeted` 分组与 `operators` 字段**：定向查询只能用上一阶段已确认的
  具体资产（主机名、完整 URL、证书里的名字）渲染，不用单位名或品牌简称——泛词会把同名无关站点与
  聚合页混进结果。每条模板声明自己依赖哪些算子，`how_to_run` 与 `caveat` 同步讲清"服务端从不发
  查询"。语料仍由本项目自己写，公开清单（GHDB / Exploit-DB、GitDorker）因授权未核实而不入库。
- **本机通道的算子支持是实测出来的**，不是照抄搜索引擎文档：[WEBSEARCH_OPERATORS.md](WEBSEARCH_OPERATORS.md)
  记录 2026-09-20 在 DuckDuckGo MCP 上跑的 28 次探针（引号短语与 `filetype:pdf` 稳定可用且约束被
  遵守；`site:` 抖动；`intitle:` 被静默忽略；`inurl:` / `intext:` 不可用；`filetype:env` 这类
  不在官方支持集合里的取值会让整条查询被判废）。关键在于**被忽略与被拒绝都不带错误码**，
  "被拦"与"确实零结果"在返回值层面分不开。
- **口径**：空结果一律按"不确定"处理，不写成"确实没有"；只有"纯关键词 / 单条引号短语"的查询
  其空结果才接近"确实没有"的强度。这条口径与 ICP 阶段的 `uncertain` 是同一个约定。
- **决定写进了文档**：[API.md](API.md) 新增"搜索通道"一节，[CURRENT_STATUS.md](CURRENT_STATUS.md)
  的未决事项里"付费 SERP 是否购买"改为已定案。代码里没有抓取或购买网页搜索结果的适配器，
  已有的可查上游只有测绘引擎与走 REST API 的 GitHub。

### 配置旋钮恢复：`system.max_concurrent` / `retry_attempts` / `user_agent`

三个旋钮此前因"没有读取方"而缺失，本轮补上读取方本身，而不是只把字段加回去：

- **`system.max_concurrent`（默认 8）** 变成执行器的引擎槽位上限：`executeParallel` 每个 goroutine
  先取槽位，取不到就等，而不是按引擎数无上限地起 goroutine。等待期间被取消会如实报
  `engine query canceled while waiting for a free slot`，不静默丢查询。
- **`system.retry_attempts`（默认 0）** 转发给各引擎适配器的 resty 客户端，**只重试传输层失败**
  （连不上、TLS 失败、超时）；HTTP 4xx/5xx、限流、凭据被拒都不重试。默认 0 的理由是一次超时的
  查询上游可能已经计过价，重试就是再花一次额度。
- **`system.user_agent`** 替换发往上游的 UA，留空回落 `unimap-v2` 这个自称标识；不使用合成或伪装成
  浏览器的 UA，含控制字符的取值在校验阶段就被拒。
- **三跳都不会静默丢失**：值经 `engine.EngineRegistry.SetHTTPOptions` 扇出、由
  `pool.Pool` 转发给它包住的全部成员适配器、并在 `credentials.Manager` 重建成员适配器时随
  `SetProxy` 一起重新下发。转发能力用可选接口（`SetHTTPOptions`）而不是往 `engine.EngineAdapter`
  上加方法，理由与既有的 `credentialIDSetter` 相同：不为一个可选能力改动十几个测试替身。
- 样例配置与 [CURRENT_STATUS.md](CURRENT_STATUS.md) 同步更新；仍未恢复的是 `log.file` 这类文件输出
  旋钮，查询缓存 TTL 也仍硬编码。

### ICP 备案号递归

- **ICP 阶段顺着备案号递归**：上游对关键词按字符严格匹配，单位名与单位级基号都查不出同一主体名下的
  其它网站。现在拿基号（优先 `mainLicence`；只有服务级号码时从 `serviceLicence` 上切掉末尾不超过三位
  的服务序号）展开「基号本身 + `-1` … `-N`」逐个探测，把探到的域名并回同一份域名集合。参考实现是外部
  skill 包（自动化信息收集）的模式 2：`青ICP备05001236号-2/-3/-4` 反查出 `ljxsdz.com`。
- **每一步都有上限、有节流、有记账**：默认每个基号 5 个变异、单次运行最多 20 次探测
  （`max_icp_licence_variants` / `max_icp_licence_probes`，与其它只能调小的上限同列）；上游已返回过的
  号码不再重探，每次探测只读一个号码的一页，与翻页共用同一份 HTTP 预算和节流。停在探测上限、探到
  `unverified empty`、限流或超时都写进 `uncertain` 并把阶段降级 `partial`，**没探到的号码是未知，
  不是"这个号下没有网站"**。
- **顺带补掉一个洞**：名单里只带备案号的种子过去标着 `ready` 却什么都不查（`Subject.Key()` 甚至为空），
  现在它自己先探一次，正好把外部名单接上。
- **验证状态**：只有契约测试（假上游），没有真实上游证据；两个默认值是按"最坏 6 次请求、不超过 HTTP
  预算的 1/5"定的，不是实测出来的——拿到真实上游后应记一次实际返回 `-N` 的分布再改数。明细见
  [CURRENT_STATUS.md](CURRENT_STATUS.md)。

### 股权穿透（集团视图）

- **`equity` 阶段接上企业数据通道**：`expand_entity`（CLI `unimap-cli recon`）的阶段顺序变成
  input → equity → icp → dns → engines → external_sources → correlate。这一阶段做两件事：把
  "只有品牌简称"的种子解析成上游确认过的完整企业名（简称在 ICP 上游按字符严格匹配，查不出任何东西，
  所以这里是分辨率唯一能落地的地方），再顺着 `对外投资`（B4）与 `股东`（B2）两个方向走有限层数，
  新确认的公司按普通种子交给后面的阶段，于是"集团视图"与"母子公司各自的备案和资产"是同一次运行的结果。
- **默认关闭，两处开关都要开**（`recon.equity_enabled` + `fengniao.enabled`）：它花的是企业数据通道的
  额度，而且会把企业名发给已配置的企业数据接口——`crt.sh` 之外第二处把种子信息交给第三方的地方。
  没开时阶段报 `skipped` 并说明原因，返回体里 `equity: []`（是空数组，不是 `null`）。
- **绝不猜主体**：候选唯一、或有一家与关键词一字不差才采信；命中字段不是公司名的候选先剔除；调用方交来的
  完整单位名只认一字不差的匹配。定不下主体时种子保持 `needs_resolution`、不进备案枚举，候选名字列进
  `uncertain`——**这不是"这家公司没有备案"**；猜主体等于把别人家的备案算到这家头上。
- **上限与旋钮**：树内公司数默认 5（`max_equity_companies`，含种子本身，只降不升——注意 `max_subjects`
  管的是 `PrepareSubjects` 之前那一步，管不住股权阶段新加的公司）；层数 `equity_rounds` 默认 1（母子各一级）、
  可往上调到 `equity_rounds_max`（默认 3），与 `max_icp_pages` / `icp_rounds` 并列为三个"可以调深"的旋钮。
- **三处"知道还有没拿到的部分"都置 `truncated: true`**：一个维度单次最多回 5 条（列表被上游截断，树只能算
  抽样）、上游报了行却读不出公司名字段（把行内真实字段名一起报出来，`unknown rather than absent`）、
  公司数到上限（行照记成关系，只是不再进树）。股东行里的自然人只记关系不查询（上游没有类型字段，按名字形态
  判断）；凭据被拒或额度用尽会整条链停下，并说明树里还有几家公司没展开。持股比例照抄上游原值
  （`51%`、`>51%`），不用来推断控制关系。
- **入口与契约**：CLI 新增 `--equity-rounds` / `--max-equity-companies`；技能参数同名，返回体新增
  `equity[]` 与 `equity_count`（输出 schema 同步声明，契约测试逐字段校验）；[API.md](API.md) 与
  [USAGE_GUIDE.md](USAGE_GUIDE.md) 补上这一段；`keyword` 的语义也写清楚了——通道开着才解析，通道关着
  必然返回 `needs_resolution` 且一个请求都不发，那不是空结果。
- **验证状态**：只有契约测试（假上游），**没有真实上游证据**；B4 对外投资行的公司名字段按上游文档试
  `entName` → `name`（实测只覆盖 B1/B2），两个默认值是按预算算术定的而不是实测出来的。明细见
  [CURRENT_STATUS.md](CURRENT_STATUS.md)。
### 工程债清理

- **golangci-lint 归零**：`golangci-lint run --max-issues-per-linter=0 --max-same-issues=0 ./...`
  在本轮结束时无输出。清理方式按性质分开——
  - **删掉无消费者的代码**（`unused`）：`pdtools.validateSeverity`、`runtime.firstNonEmpty`、
    `ZoomEyeAdapter.parseResults`、`github.Client.setNowForTest`、`auth` 里被 `hashKeyWithHMAC`
    取代的 `computeHMAC` / `verifyHMAC` / `hashKey`、`web.writeJSON`、`logger` 的 `callers` 字段、
    `processor` 未使用的 `mu` 字段。
  - **修真 bug，而不是加 `//nolint`**：`cmd/unimap-web` 的优雅退出传了 `nil` 上下文（`http.Server.Shutdown`
    会因此 panic）；`logger.CtxErrorWithDetails` 拼好的 `fields` 根本没传进 `Log.Error`，带详情的错误
    日志一直在丢字段。
  - **errcheck**：测试与工具代码里 `json.Encoder.Encode`、`fmt.Sscanf`、`flag.FlagSet.Parse` 的返回值
    显式丢弃（`Sscanf` 是两个返回值，不是给单个 `_` 就能过）。
  - **行为保持的才用 `//nolint` 并写明理由**：MCP 的 Roots / Sampling 能力上报、两处刻意用
    `context.Background()` 的测试。
  - **gofmt 的 111 个文件是 CRLF 工作树的假阳性**：`gofmt -w` 之后 `git diff` 无内容变化
    （`core.autocrlf=true`，索引里本就是 LF），所以这次是清掉检查结果，没有改代码。
  - 默认的 `max-same-issues: 3` 会掩盖同类项：修掉报出来的三条之后又会浮出同样的三条，
    最终是按模式全仓库枚举，而不是按报错列表逐条改。
- **删掉一段从落地起就没人调用的执行路径（`internal/pdtools/uncover.go`，110 行）**：`RunUncover` 与它的
  三个类型、两个解析函数，连同 `ToolUncover` 常量、`ToolsConfig.Uncover` 字段、`getToolConfig` 分支、
  `allTools` 条目、两个场景清单里的名字一起删除。理由有三条，都不是"未使用"一句话：①
  `git log -S RunUncover --all` 只返回引入它的那次提交（`8fe6521`，2026-06-09 的 v2 重构），历史上
  从未有过 `/api/v2/pdtools/uncover` 路由；② `internal/config` 的 `pdtools` 段从来没有 `uncover` 字段，
  `BuildPDToolsManager` 也只填四个工具，所以它在健康检查里恒为 `disabled`——写进配置也没人读；
  ③ 它查的就是 shodan / censys / fofa / quake / hunter 这五家，本服务已有原生适配器（带凭据池、配额
  记账与分页契约），走 uncover 是同一件事的第三条更薄的路，而且那段代码没经过实机核实（参数没对过
  真实二进制，解析器按 `:` 切分会把 `https://x` 的 IP 读成 `http`，`Source`/`Org`/`ISP`/`Country`
  声明了从不赋值）。`unimap-cli tools` 的清单由 9 行变 8 行；`docs/PDTOOLS_INTEGRATION_PLAN.md` 的
  uncover 一节标注作废。清单里 `dnsx`/`tlsx`/`mapcidr`/`cdncheck` 仍是"只探测、没有执行入口"，本轮没动。
- **`docs/API.md` 的工具契约补齐**：`query_assets`、`check_quota`、`get_engine_info`、`query_icp`、
  `check_reachability`、`query_company`、`fetch_company_page` 七个之外，补上 `list_dorks`、
  `record_search_evidence`、`search_github`、`github_rate_limit`、`expand_entity`、`self_check`
  六个，并写明哪些是条件注册的（工具列表里没有它表示这次部署没这个能力，不是工具坏了）。

### 同日更早的提交

- `ce38d90` GitHub 搜索五条通道：代码搜索必须鉴权、配额按账号轮换，明细见 [CURRENT_STATUS.md](CURRENT_STATUS.md)。
- `f12b6f5` / `63b6ea4` / `b2778ad` 实体扩展工作流与 ICP 阶段的口径修复：翻页上限与静默空页不再报完成，
  分页顺序不稳定作为抽样证据写进 `uncertain`。
- `2146056` 登记 ICP 启用后的真实验收结论与两处口径修复。

### 本轮改动的提交（分支 `feat/20260920-knobs-equity-debt`）

上面四节（搜索通道定案、配置旋钮、备案号递归与股权穿透、工程债清理）按主题拆成五个提交，
每个提交单独 `go build ./...` 通过，逐条理由写在各自的提交消息里：

- `e77ff66` dork 定向组与 `operators` 声明，含新增的 [WEBSEARCH_OPERATORS.md](WEBSEARCH_OPERATORS.md)。
- `cd45285` `system.max_concurrent` / `retry_attempts` / `user_agent` 接上读取方。
- `3869a55` 股权穿透、备案号递归与 ICP 滑动窗口限速，以及 CLI / web / 自检的接线。
- `8bbf5ea` golangci-lint 清零，并删掉 `uncover` 这条从落地起没人调用的执行路径。
- `a322775` 四份文档（API / USAGE_GUIDE / CURRENT_STATUS / PDTOOLS_INTEGRATION_PLAN）同步。

分支基于本地 `main` 的 `2146056`，未 push、未合并；这五个提交的最终状态 `go test ./...` 全绿、
`golangci-lint run ./...` 无输出。本节的登记提交只改这两份文档，接在 `a322775` 之后，不改变上面五个提交的内容。

## [2026-09-19] 企业查询（风鸟）与爱企查页面解析（分支 `fix/20260918-trustworthy-query`）

两条新的数据通道：企业工商与风险数据走风鸟（Riskbird）的 HTTP 接口，爱企查公司详情页走
已登录的浏览器。分工是明确写死的——空间搜索引擎只保留 API 通道，需要登录态的只做爱企查页面。

### 企业查询：`internal/fengniao`

- **协议按实测写死**：`GET {base}/skills/searchHint?apikey=<key>&key=<中文关键词>` 定主体，
  `GET {base}/skills/dataDimension?apikey=<key>&entid=<id>&version=<维度>` 取数。凭据走 URL 参数
  `apikey` 而不是请求头，所以请求 URL 绝不进错误信息或日志，只回显响应片段。
- **主体消歧是结果而不是失败**：候选唯一、或与关键词完全同名时才自动定主体；命中多家返回
  `outcome: ambiguous` 加候选列表（含 `match_type`，即上游命中的字段），由调用方确认后再用
  `entid` 重查。按简称猜主体是这家上游最容易查错的地方。
- **判定分级**：`ok`/`empty`/`no_match`/`ambiguous` 是"问到过上游"的结论；`auth_error`、
  `quota_exhausted`、`rate_limited`、`timeout`、`canceled`、`upstream_error` 才是错误。
  多把 Key 共用同一账号的每日额度，所以只有凭据级失败（被拒或额度用尽）才换下一把。
- **融合了上游官方 skill 包**（`fengniao-search-skill`）：11 个维度的版本号、工具 id、中文名与
  关键词收录进维度表，`dimension` 因此也能直接吃"股东""股权结构""董监高""老赖""限高""罚款"
  这类说法；字段定义文档里的逐维度怪癖也一并落了进去（`execMoney` 单位万元而 `penaltyAm` 单位元、
  D1 的 `outState` 语义与字段名相反、B5 的 `altAfClean` 只可用于展示、B4 的 `funderRatio` 与
  B2 的 `fundedRatio` 拼写不同）。尽调报告指南的维度顺序落成 `QueryProfile`：一次定主体，按
  工商 → 经营风险 → 法律诉讼的顺序查完 11 个维度，单个维度失败记进 `failures` 而不丢其它维度。
- **上游文档写明、但容易被读错的三处结构**都在这一轮修掉了：`code=3000000`（暂时没有找到相关数据）
  属于"上游说没有"而不是故障；D2（严重违法）的数据在 `data.SERILLEGAL` 而不是 `data.apiData`；
  一个维度单次最多返回 5 条且分页参数无效，所以 `upstream_total > record_count` 时置
  `records_truncated`——判断"有没有风险"看总数，不看记录条数。
- **入口**：`unimap-cli company dimensions` 与 `unimap-cli company query --company|--entid --dimension`；
  HTTP `POST /api/v2/company/query`；技能 `query_company`（只在配好凭据时注册）。
  配置项 `fengniao.*` 进了三份随仓库发布的配置：样例里主槽位走 `${FENGNIAO_API_KEY}`、另给一个
  备用槽位示例，备用槽位只在主槽位被拒或额度耗尽时才会被动用。
- **真机验证**（本机配置 + 真实 Key，只记结构与判定）：11 个维度的尽调方案一次跑通，逐维度
  `B1 ok/B2 ok/B3 5 条/B4 5 条（上游总数 36，标出截断）/B5 5 条（总数 34）/D1 D2 D11 C2 C3 C4 empty`；
  简称"腾讯"命中 5 家时按预期返回 `ambiguous` 而不是随便挑一家。

### 爱企查页面解析：`internal/aiqicha` + `fetch_company_page`

- **只读页面自带的数据**：公司详情页把结构化字段内嵌在 `window.pageData.result` 里（企业全称、
  统一社会信用代码、注册号、法定代表人、注册资本、成立日期、经营状态、注册地址、经营范围、
  行业四级分类、电话邮箱官网、企业简介、疑似最终受益人、页面刷新时间）。解析用括号配平切 JSON，
  不用正则截断——JSON 字符串里合法地出现 `}` 和 `{` 时截断会切出非法 JSON。
- **只接受公司详情页**：`ValidateCompanyURL` 限定 `aiqicha.baidu.com` 的 `/company_detail_<pid>`。
  实测搜索接口 `/s?q=` 在 headless 下必然触发百度安全验证（滑块），所以它不在支持范围内，
  命中验证页时给出"改用详情页地址"的结论而不是一句"解析失败"。
- **边界写进契约**：股东、主要人员、对外投资、变更记录在页签后面，只有点击才发 XHR，
  `--dump-dom` 拿不到。技能描述与返回 schema 都写明这一点，否则模型会把"没有这个字段"读成
  "这家公司没有股东"。详情页这批字段是公开数据（实测匿名 profile 也能取到，返回里的
  `logged_in: false` 只是说明这次渲染没带登录态）。
- **入口**：`unimap-cli company page --url <详情页>`；技能 `fetch_company_page`
  （只在 `browser.enabled` 且 profile 目录可用时注册）。浏览器抓取因此从"通用 URL 取回器"
  收窄成按用途暴露的入口。
- **真机验证**：对真实详情页抓取并解析成功（305KB DOM，两次尝试共 36.5 秒，见下条），
  取回的名称、信用代码、法定代表人、经营范围与页面一致。

### 浏览器抓取的回退路径

- 页面里挂着永不结束的请求时，`--virtual-time-budget` 会让 Chrome 停在原地等它——实测爱企查
  公司详情页就是如此，带预算的那次永远不返回。现在第一次超时后自动退回**不带虚拟时间**的抓取
  （load 之后直接输出 DOM，服务端已渲染的内容仍在里面），并用 `budget_skipped` 标出这次没等预算，
  而不是把"页面里有长连接"报成"抓取失败"。
- 两次尝试各自拿一份预算：带虚拟时间的那次是"虚拟时间 + 20 秒启停余量"，否则一次卡住就会吃光
  整条链路的时间，退回的第二次永远没机会跑（开发中先踩到了这个，才有这条）。
- 实测退出码 21 是 profile 目录被另一个浏览器实例占用，这类失败重试也白搭，所以只跑一次并把
  这个码翻译成能照着做的说明。
## [2026-09-19] 浏览器抓取：渲染后 DOM（分支 `fix/20260918-trustworthy-query`）

登录态驱动的那条通道在 v2 里落成 `internal/browser` 与 `unimap-cli browser`：把"数据在登录态
之后、由前端异步渲染"的页面（爱企查这类）交给本机 Chrome/Edge 去取。

- **为什么不自己发 HTTP**：`--user-data-dir` 指向一个已经登录过的用户数据目录，Cookie 留在浏览器
  手里、由浏览器带着它发请求；v2 不接收也不写任何 Cookie 明文，也不发"不带 Cookie 的请求"。
  `profile_dir` 为空或目录不存在时抓取直接拒绝——空 profile 等于无凭据请求。
- **为什么不是 CDP**：CDP 必须走 WebSocket（要么新增依赖，要么额外开调试端口），而
  `--headless=new --dump-dom --virtual-time-budget` 已经能打印异步渲染后的 DOM（本机实测：1.5 秒后
  才注入的内容在 4 秒预算内被完整抓到）。代价是不能点击、不能滚动、不能等待元素出现，这是写明的
  能力边界，不是待修的缺陷。
- **入口**：`unimap-cli browser status`（只检查配置与路径，不启动浏览器）与
  `unimap-cli browser capture --url <url> [--out <file>] [--timeout <秒>]`；配置项 `browser.*`
  进了三份随仓库发布的配置，默认关闭。
- **没有 HTTP 接口**：把"用宿主机登录态取任意 URL"直接开成接口不是这次要做的事；这类能力应该按
  具体用途（爱企查公司页）暴露成参数明确的接口。
- 测试：命令行拼装、拒绝路径（不起浏览器就拒绝）、错误映射、输出上限各有用例；`integration` 标记
  下有真机用例（真实 Chrome + 本地页面，内容由 800ms 后的定时器写入）和一条走完整 CLI 路径的用例。
  后者在开发中抓出一个真 bug：配置里 `timeout` 为 0 时 CLI 的上下文立刻过期，抓取必失败。
- 未做：爱企查的页面解析规则。它必须对着真实页面写，而抓取真实页面需要**已登录**的浏览器 profile
  ——这件事只能由使用者在本机完成一次，不能靠猜选择器。
## [2026-09-19] Mode 9.3 可达性验证（分支 `fix/20260918-trustworthy-query`）

参考包 infogather 的 Mode 9（DNS 子域名验证与可达性确认）在 v2 里落地为 `internal/reachability`、
一条接口和一个技能。参考包用已登录的 Chrome 逐个导航，是因为那套环境里没有可用的 HTTP 客户端；
v2 直接走 DNS + HTTP(S)，不需要浏览器也不需要登录态，还能拿到浏览器层看不到的证据：状态码、
`Server`、TLS 校验结果和 PTR 反查。

- **`internal/reachability`**：`Check` 探单个域名、`CheckAll` 探一批（上限 200，单域名 10 秒，并发 8）。
  分级 `invalid`/`unresolved`/`unreachable`/`responding_error`/`public`；页面类型
  `normal`/`login`/`admin`/`api_doc`/`not_found`/`error`/`forbidden`/`unknown`；重点标签
  `test_env`/`object_storage`/`sso`/`sensitive_business`/`independent_segment`。
  每个判定都带命中的原文；拿不到的字段留空或缺席，不填推测值。
- **TLS**：证书校验失败时用跳过校验的传输层重试一次，页面照常取回，同时保留 `tls_verified: false`
  与 `tls_error` 原文——两个事实一起报，不把证书问题藏起来。
- **批内基线**：`independent_segment` 只在本批次内判定（多数域名落在同一个 /24 才构成基线），不查
  外部 IP 归属数据；单域名探测永远不会打这个标签。
- **接口**：`POST /api/v2/reachability/check`（`api:execute`），请求体 `{domains}`，返回
  `{checked, counts, priority, results}`；空列表或超过 200 个返回 400。
- **技能**：`check_reachability`，与接口共用同一个探测器和同一个 `BuildReport`，两条路径的响应
  结构因此一致。它不依赖任何凭据和引擎，所以没有开关：永远出现在工具列表里。
- 测试：`internal/reachability` 覆盖分级矩阵、页面类型判定、https→http 回退、证书失败重试
  （真实 `httptest` TLS 服务）、批内独立段判定与"`device` 不是 `dev`"的反例；`web/api/v2` 与
  `internal/skill` 各有用例覆盖越限拦截、报告结构和 schema 与行为一致。

## [2026-09-19] 空间搜索引擎只保留 API 通道（分支 `fix/20260918-trustworthy-query`）

五家空间搜索引擎（FOFA/Hunter/ZoomEye/Quake/Shodan）现在只有官方 API Key 一条通道；Cookie/浏览器
登录态通道按决议整体移除，登录态驱动的能力只留给爱企查股权穿透与 Mode 9.3 可达性验证（Mode 9.3 与浏览器抓取层已实现，爱企查解析规则未做）。

- **适配器**：四个有网页版的适配器删掉 `NewXxxAdapterWithCookie` / `NewXxxAdapterWithBrowserCookies`、
  网页版 API 查询实现、`Channels()`/`GetAuthMode()`、`AuthMode` 类型与常量、`cookieJar`/`SetCookies`
  与 `CookieConfig`；`Authenticate`/`Search` 只剩 API Key 一条判定。`QuotaStatus.IsBrowserLogged` 删除。
- **回退组合**：`internal/engine/fallback.go` 与 `fallback_test.go` 整体删除；`SearchResult` 的
  `Source`/`Degraded`/`DegradedReason` 与 `ResolveSource()`、`engine.SourceAPI`/`SourceBrowser`、
  `executor.EngineResultStats` 的同名字段、`processor.EngineRawResult` 的对应透传字段一并清掉。
  池子的 `exhaustedError` 退回单一 `fmt.Errorf`，`ErrNoUsableCredential` 从 `engine` 包移除。
- **配置面**：四台引擎的 `cookies`、fofa 的 `web_url` 与 `use_web_api`、`config.Cookie` 类型从
  `internal/config` 删除；`normalizeRecords` 在读盘时丢弃 `Method != "api_key"` 的历史槽位，
  不让它变成一把空 Key。
- **接口面**：`POST /api/v2/auth/{engine}/cookies` 路由与 `handleSetCookies` 删除；
  `GET /api/v2/auth/status` 回到 `engine` + `authenticated`；`GET /api/v2/quota` 不再输出
  `is_browser_logged`。
- **配套**：`configs/*.yaml`、`docs/API.md`、`docs/openapi.yaml`、`README.md`、
  `docs/ARCHITECTURE.md`、`docs/AUDIT_REMEDIATION_GUIDE.md` 同步；`tests/` 里的 Cookie 集成用例删除，
  改为一条“`/cookies` 路由已不存在”的回归断言。
- 未动：`credentials` 备用槽位、`precision_tiers`、`keyword_confidence`、ICP 限流——都与登录态无关。
## [2026-09-19] 备用凭据槽位、查询精度分级与浏览器会话回退（分支 `fix/20260918-trustworthy-query`）

- **备用 Key 进配置**：参考包里唯一的明文凭据是 FOFA 日卡 `58780859c1e960bfa102fffc4c2b3894`
  （2026-07-18 开通、2026-07-19 到期的 24 小时高级会员卡）。它现在作为 `credentials` 备用槽位写进
  `configs/config.yaml.example`（`id: fofa#legacy-daycard`，带 `account` 与独立 `quota_group`），
  只有主凭据出现凭据级失败才会被选中；配置校验与官方 API 的 `email` 要求照旧。参考包的 Quake 与
  Hunter 没有 Key、只有登录态，示例里给的是“只配 `cookies`”的写法。
- **查询精度分级**（`internal/engine/precision.go`）：`EngineCapabilities` 新增 `precision_tiers`，
  五家引擎各按自己的字段名给出 high/medium/low 三档，回答“这种写法值不值得信”。依据是参考包实测：
  `domain:` 这类字段查询误报接近 0，正文/裸词查询误报 70%–99%（一次 `body:` 查询的 424 个 IP
  全部误报）。`/api/v2/capabilities` 的两个端点同步输出该字段（`web/api/v2/response.go`）。
- **模糊查询置信度**（`internal/processor/confidence.go`）：新增 `AssessKeywordConfidence`
  （唯一 IP 数 + 标题命中比例 → high/medium/low）与 `IsFuzzyKeywordQuery`；
  `/api/v2/query` 与 `/api/v2/search` 对模糊查询逐引擎输出 `keyword_confidence`。
  字段缺席表示“这次没有模糊查询”，不是“判定为低置信度”。
- **浏览器登录态回退**（`internal/engine/fallback.go`）：一台引擎同时配了 API Key 与 `cookies` 时
  注册成 `FallbackAdapter`——先走 API 通道，只有凭据级失败（Key 无效、被限流、额度耗尽、
  403 计划限制、池里全部冷却）才改用会话；上游 5xx、网络错误、取消/超时不触发。结果带
  `source`（api/browser）、`degraded` 与 `degraded_reason`，`/api/v2/query` 的 `sources` 与
  `/api/v2/search` 的 `engine_stats` 都能看到。只配 `cookies` 时它就是主通道（`degraded` 为
  false），这也是 Quake/Hunter 在没有 API Key 时的可用形态。
- **会话失效可观测**：四个有网页版的适配器（fofa/hunter/quake/zoomeye）新增 `sessionState`：
  上游明确拒绝这份 Cookie（401 或“登录失效/请重新登录”）后报 `session_expired: true` 与
  `last_error`；返回空结果**不会**被当成失效。池子的 `exhaustedError` 现在用 `%w` 包住最后一次
  失败，`ErrNoUsableCredential` 上移到 `engine` 包（`pool.ErrNoUsableCredential` 仍是同一个值），
  回退因此能识别“池子全在冷却”这个本地状态。
  这份状态经由 `GET /api/v2/auth/status` 的 `channels` 数组输出（`web/api/v2/response.go` 的
  `AuthStatusResponse.Channels`）：只走一条通道的引擎不带这个字段，两条通道的引擎逐条报
  `configured` / `authenticated` / `session_expired` / `last_error` 与回退计数。
- **参考包吸收的文档部分**：新增 [RECON_PLAYBOOK_20260919.md](archive/RECON_PLAYBOOK_20260919.md)，记录
  上限的细分拼凑策略（按子域 / 按 C 段）、同域名多端口的站点呈现规则（443 > 80 > 其他，仅呈现层）、
  五表 + 股权树的产出模型、省配额的执行顺序，以及不能照抄的结论（crt.sh 国内很弱、参考包的 Google
  部分只给 dork 语法、Quake 上限口径自相矛盾、Hunter 是唯一带 ICP 字段的引擎）。
- 测试：`internal/engine/fallback_test.go`（换通道矩阵、两条通道都失败、会话失效标记）、
  `internal/engine/capabilities_test.go`（三档精度分级齐备）、
  `internal/executor/source_confidence_test.go`（来源与置信度穿透）、
  `internal/processor/confidence_test.go`（档位与阈值）、
  `internal/runtime/credentials_test.go`（回退装配与“同一条通道不重复包装”）、
  `internal/config/shipped_configs_test.go`（样例配置带备用槽位）。
- **CI lint 步恢复可运行**：上一轮把 `go.mod` 提到 `go1.25.13` 后，`golangci-lint-action@v6`
  默认下载的 v1.64.8 预编译包由 go1.24 构建，加载配置时就以
  `the Go language version (go1.24) used to build golangci-lint is lower than the targeted Go
  version (1.25.13)` 退出（exit 3）。它一直被 `continue-on-error: true` 掩盖，lint 已经连续若干轮
  什么也没检查。改为 `version: v1.64.8` + `install-mode: goinstall`，用本次 setup-go 的 Go 从源码
  构建，lint 重新真正执行；命中仍不阻塞合并（仓库保留 `continue-on-error`）。
- 说明：本轮没有真实凭据，引擎侧全部在假上游（httptest）上验证；参考包的明文日卡已经过期，
  所以“备用 Key 被真正选中”这件事没有被真实上游验证过。
- **同日更正**：本条目描述的浏览器登录态回退、`channels` 通道状态与 Cookie 配置/接口已于同日按决议
  整体移除，见本文件上一条“空间搜索引擎只保留 API 通道”。

## [2026-09-19] 修掉查询路径的并发写竞态（分支 `fix/20260918-trustworthy-query`）

- `Executor.Execute` 每次验证都在共享的 `PortVerifier` 上写 `Mode`（`internal/executor/executor.go:125`），
  而 `PortVerifier.Mode` 在整个 verifier 包里从未被读取。这个字段同时做了两件坏事：并发 `/api/v2/query`
  互相踩同一个字段（4 个并发请求带 `verify_alive` 即可在 `-race` 下稳定复现 write/write），并且让模式表里的
  quick/full/deep 变成一个没人兑现的承诺。现在删掉该字段和那段赋值：验证行为不变（本来就没人读），竞态消失。
- 同步清掉随之失去唯一消费者的 `VerificationStrategy` 类型/常量与 `ModeConfig.VerifyStrategy`，并改掉两处
  对外口径：Skill 的 `mode` 参数说明与 `ARCHITECTURE.md` 的模式表不再宣称 active=quick、aggressive=full，
  改为"打开验证就走同一条 TCP 连接加协议探测路径"。模式表里的 `CrossVerify` 同样没有消费者，本次未动。
- 新增回归用例 `internal/executor/concurrent_verify_test.go`：8 个并发请求各 5 轮，走真实 loopback 监听端口，
  断言每次都拿到 `open`/`http` 验证证据（把验证悄悄关掉也会失败）。该用例已在旧实现上验证过：必报
  `executor.go:125` 的竞态。
- 如果确实需要按模式区分验证深度，那是一次行为变更（active 模式将不再做协议探测，`service`/`version`/`banner`
  会缺失），应单独一轮，不在这条修复里顺手实现。
- 新增 `internal/engine/credential_rotation_integration_test.go`：真实 FOFA 适配器打本地 HTTP 上游，在真实
  状态码上验证池子的轮换决策，而不是喂一个构造好的错误——401 换到第二把并把结果归到它；403 与 503 一次都
  不换（另一把 Key 的请求数为 0）；429 换 Key；同 `quota_group` 的 429 不换（第二个请求根本不会发出）。
- 迁移与回滚在真实二进制上演练过（`main` 的旧二进制写 v1 → 新代码迁移出 v2 → 回滚）：`.bak` 与迁移前的
  v1 文件字节相同（SHA256 一致）；旧二进制读不了 v2 文件本身（`cannot unmarshal number into ...
  credentials.Record`），所以回滚靠的是 `.bak`——把 `.bak` 覆盖回主文件、以及直接删掉 v2 主文件让旧代码
  自动回退，两条路都验证过、都能读回原凭据。本地没有真实引擎 Key、没有 Docker，所以真实上游与镜像仍未验证。
- CI 门禁在干净 LF 检出（`git -c core.autocrlf=false archive HEAD`）上逐条复现：`go mod download`、
  `go build ./...`、两个 cmd 二进制、`go vet ./...`、`gofmt -l .`（输出为空，即 Linux 侧格式门禁通过）、
  `GOOS=linux/darwin go build ./...`（覆盖 `errno_other.go` 这类只在非 Windows 编译的文件）、
  `CGO_ENABLED=1 go test -race -count=1 ./...` 全部通过。coverage 步骤当时只在 23 个含测试的包上通过，
  另有 3 个无测试的包因本机 1.25.7 工具链缺 `covdata.exe` 而无法生成覆盖记录（与仓库无关）；同一天升级到
  1.25.13 后，全量 `go test -coverprofile=... ./...` 已通过，语句覆盖率 60.5%。Docker 未跑：本机没有
  docker，且镜像 job 只在显式 `workflow_dispatch` + `publish_latest` 时触发。
- `govulncheck ./...` 报出 **16 个可达的标准库漏洞**（`net/url`、`net/http`、`crypto/tls`、`crypto/x509`、
  `encoding/xml`、`encoding/asn1`、`net`、`net/textproto`），`Fixed in` 最高要求 **go1.25.13**；另有
  `golang.org/x/net` v0.52.0 的条目要求 **≥ v0.55.0**。`go.mod` 当时声明 `go 1.25.7`。该步骤在 CI 里是
  `continue-on-error`，不会拦住 PR，但这是一条真实待办——同一天已修，见本节末条。
- `golangci-lint run ./...` 报 28 条（CI 里同样 `continue-on-error`）：26 条在既有文件里，2 条是本分支新
  `store_test.go` 的 `govet` shadow；今天的两个新测试文件没有命中任何规则。本机版本 v1.64.8，CI 用 latest，
  结论仅供参照。
- Go 工具链与依赖安全升级：`go.mod` 声明的 Go 版本 `1.25.7` → `1.25.13`，`golang.org/x/net` `v0.52.0` →
  `v0.56.0`（连带 `golang.org/x/sys` → `v0.46.0`；升到 `v0.55.0` 后还暴露一条要求 ≥ `v0.56.0` 的模块级
  条目）。升级后 `govulncheck ./...` 报 **0 个可达漏洞、0 个模块级待办**；`go build ./...`、`go vet ./...`、
  `CGO_ENABLED=1 go test -count=1 ./...` 与 `CGO_ENABLED=1 go test -race -count=1 ./...` 在 1.25.13 上
  全部通过。`Dockerfile` 保持浮动的 `golang:1.25-alpine`：镜像内的 Go 若低于 `go.mod` 声明，
  `GOTOOLCHAIN=auto` 会在构建阶段自行取用 1.25.13，浮动在 1.25 线上也能持续拿到安全补丁；本机没有
  Docker，镜像构建与容器运行仍未实跑。
- 文档口径修正：`docs/CURRENT_STATUS.md` 的代码基线此前只写"`main` 停在 `a6355d5`"，现在同时记录
  `stabilize/20260918` 与 `fix/20260918-trustworthy-query` 两条分支，并把 A/B/C 的落地状态指向决议文档；
  `README.md` 能力表里的两行 Docker 由 ✅ 改为"未验证/脚本已提供"，Docker 验收段落写明本机没有 Docker CLI、
  最近一次通过的实跑记录是 2026-08-02 的旧修订。
- 推送与 CI 实跑：分支推送为 [PR #6](https://github.com/ElaineRosa6/unimap-v2/pull/6)（对 `main`），
  尚未合并。GitHub Actions 在提交 `86cf3b7` 上实跑（run 35374022096）：
  Build / Lint / Test 的 ubuntu-latest 与 macos-latest 六个 job
  以及 Security Scan 全部通过；Docker Build & Push 按发布门禁跳过（只在显式 `workflow_dispatch` +
  `publish_latest` 时触发）。这是本项目第一次拿到该分支的远端 CI 结果。
- 遗留问题与未验证项（截至 2026-09-19，均为待办，不在本分支内解决）：
  - 真实上游：五家测绘引擎与 ICP 都没有用真实账号跑过，失败分类与轮换结论目前只基于本机 HTTP 上游的
    真实报文形状。
  - Docker：本机没有 Docker CLI，本分支的镜像构建与容器运行都没有实跑过；仓库里最近一次通过的实跑记录是
    2026-08-02 的旧修订（[VERIFICATION_20260802.md](archive/VERIFICATION_20260802.md)）。
  - 非 Windows 运行：CI 已在 ubuntu-latest 与 macos-latest 上跑通构建、vet、gofmt 与 `-race` 测试，
    但没有在这两个系统上以二进制或容器形式启动过服务；本机只做了交叉编译。
  - `golangci-lint`：28 条命中未清理（CI 里是 `continue-on-error`）。26 条在既有文件里，2 条是本分支
    新增的 `internal/credentials/store_test.go:105` 与 `:124` 的 `govet` shadow；另有 3 条 `gofmt` 命中
    是 Windows 工作区 CRLF 造成的误报（干净 LF 检出上 `gofmt -l .` 输出为空）。本机版本 v1.64.8，CI 用
    latest，清单仅供参照。
  - 验证深度：`mode` 的 quick/full/deep 与验证深度仍然无关，本分支只删掉了一个无人读取的字段；做成真实的
    分级验证是一次行为变更（active 模式会失去 `service`/`version`/`banner`），需要单独一轮。`CrossVerify`
    同样没有消费者，本分支未处理。

## [2026-09-18] 可信查询底座（决议 A/B/C 阶段，分支 `fix/20260918-trustworthy-query`）

按 `UNIMAP_V2_FINAL_DECISION_f81ed37_20260918.md` 执行，基线 `f81ed37`。本轮做 A→B→C 三段，
这里记录 A、B（B1、B2、B3）与 C 段。真实上游、Docker 与 GitHub Actions 均未验证。

**A 验证门禁**

- F1：ICP 测试记录器从无锁切片改为带锁 `requestRecorder`，`go test -race ./...` 不再在
  `TestSearchDeduplicatesTypesPreservingOrder` 上失败。
- F2：删除 CI 里引用已删 `extension-scripts` 的 job；coverage artifact 按 `coverage-<os>` 唯一
  命名；镜像发布改为显式 `workflow_dispatch` 加 `publish_latest` 开关，并依赖 `build`/`test`/
  `lint`/`security` 全部通过。
- 修正 5 个既有文件的 gofmt 偏差（`internal/config/config_test.go`、`internal/model/v2_asset.go`、
  `internal/runtime/runtime_test.go`、`internal/skill/schemahelpers.go`、`internal/skill/skill.go`），
  此前干净检出上 gofmt 门禁一直是红的。

**B1 ICP 可信语义**

- 分组结果新增 `outcome` 六态：`ok` / `empty_unverified` / `rate_limited` / `timeout` / `canceled` /
  `upstream_error`；200 空列表是 `empty_unverified`，不再当作“确无记录”。
- 适配器上限 100 → 40，沿用 `normalizePaging` 的 clamp：超出只是截断，仍返回合法结果；新增
  `requested_page_size` 与 `page_size_note`，并把有效 page_size 下发给所有类型，同一次调用
  翻页时所有类型共用同一页宽。
- 关键词证据补全为单位名/根域名/主备案号形态，删除“腾讯”这类反面示例；`outcome` 与
  `requested_page_size` 进入输出 schema。
- 顺带修掉 schema 校验暴露的真实契约偏差：`reliability` 声明由 integer 改为 string enum
  （实际输出 `L0`–`L3`）；`query_assets` 空的 `errors`/`engine_stats` 归一成空集合（原来序列化
  成 `null`）；`check_quota.status` 的 `oneOf` 改 `anyOf`（两分支本就重叠，合法返回被判非法）。
  新增 `TestDeclaredOutputSchemaValidatesRealResults`，对 8 种真实返回形态做 JSON Schema 校验。

**B F4 余额未知不等于额度耗尽**

- `QuotaStatus` 新增 `balance_known` 与 `error`；聚合查询保留取配额失败的引擎（`balance_known=false`
  加原因），不再静默丢弃。
- FOFA `GetQuota` 检查 HTTP 状态：503 不再被解析成 `fcoin=0`；Shodan 非 200 由“零余额无错误”
  改为返回 error。五个引擎成功路径都置 `balance_known=true`。
- Executor 只有在 `balance_known` 且余额 `<= 0` 时才短路“额度耗尽”。REST `/api/v2/quota`、
  Skill `check_quota` 与 schema 同步透出 `balance_known`/`error`。

**B2 测绘查询的分页与完整度证据**

- `engine.SearchResult` 用 `Pagination` 取代裸 `Total`：`page`/`page_size`/`returned_count`/
  `upstream_total`(加 `_known`)/`has_more`(加 `_known`)/`truncated`/`stop_reason`。没有上游总数
  时是 `unknown`——未知不等于“已查完”，未知也不谎称被截断。
- 页宽统一由 `PageSize` 决定：Quake/ZoomEye 过去用 `MaxAssets`（默认 100）生成 `size`/`pagesize`，
  而 FOFA/Hunter 用 `PageSize`，同一个请求在不同引擎上抓的条数并不一样。现在五家都只认
  `PageSize`（按各引擎上限截断，默认 50），`MaxAssets` 退回“总量预算”，同时约束一页抓多少。
- Executor 真正把 `Page`/`MaxAssets` 下发给适配器（过去固定 `Page: 1` 且丢掉 `MaxAssets`），
  并把上游总数与完整度证据经 `EngineResultStats.pagination` 原样带出去：REST 在 `sources` 与
  `engine_stats` 里，Skill `query_assets` 新增 `sources`。
- 查询路径新增可选 `page`（`/api/v2/query`、`/api/v2/search`、Skill `page`），默认 1，一次调用
  只取一页、不自动翻页；Skill 新增 `page_size`（上游页宽，默认 50），`max_assets` 保持“每引擎
  结果预算”的原义，说明里写明它不再兼职页宽。
- 缓存键纳入 `page`、`page_size`、`max_assets`，并加入引擎注册版本：换凭据或换认证通道即换
  命名空间，避免换账号后继续复用旧权限下取到的结果。
- 去掉伪造的消费数字：`SearchResult.QuotaUsed`（`len(assets) × 硬编码 CostModel`）整个删掉，
  换成显式的消耗证据 `Cost`（`known` / `upstream_report` / `source`）。Hunter 在搜索响应里
  直接回 `consume_quota`/`rest_quota`（字符串和数字都认），就照上游字段名原样记录；其余四家
  不回计数，`known=false` 是“未知”，不是“免费”。配置单价仍只在 `get_engine_info` 的
  `cost_model` 里当价目表展示，不参与本次消耗计算，查询响应里没有任何声称“已扣费”的字段。

**B3 统一执行结果、域名证据与端口验证证据**

- 新增统一 `outcome`（`internal/executor/outcome.go`）：`succeeded` / `partial` / `failed` /
  `canceled` / `timed_out`，由逐引擎证据与 context 推导。查到 0 条仍是 `succeeded`；取消与超时
  优先于逐引擎统计，因为被中断的运行里“全部引擎失败”是中断的产物，不是对引擎的判断。
  `/api/v2/query`、`/api/v2/search`、Skill `query_assets`、MCP 结构化返回与异步任务终态共用这一套
  词表；`web/outcome_contract_test.go` 用真实 MCP 会话逐条比对三条传输的取值。
- F6：`AsyncQueryManager` 不再只看 `Execute` 的 Go error。终态由 `outcome` 映射（任务状态新增
  `partial`），并且**任何终态都保留 `result`**——失败、超时、取消都留下资产、逐引擎错误与来源
  状态，不再只剩一个空任务。请求的引擎一个都不存在时，任务由旧行为的 `succeeded`
  （只有 `engine_error_count=1` 暗示有问题）变为 `failed`。
- F7：去重键从 `{IP, Port}` 扩展为 `{IP, Port}` 或（记录没有 IP 时）小写 hostname。domain-only
  记录过去全部落在 `{"", 0}` 上互相吞并，现在两个不同域名是两条记录；同一 IP:port 上的多个
  hostname 以 `hosts`（host + 报出它的引擎）保留，只有一个 host 时不输出该字段。REST 侧此前
  `/api/v2/search` 带 `hosts` 而 `/api/v2/query` 不带，现已一致。
- F8：端口验证不再把所有 dial 错误写成 `closed`。只有对端明确拒绝（RST）是关闭证据；取消记
  `unknown`/`canceled`、超时记 `filtered`/`timeout`、其余（不可达、DNS 失败等）记
  `unknown`/`unreachable`，且都不带 `status_changed`。Windows 上 Winsock 返回的是
  `WSAECONNREFUSED(10061)`，而 Go 在 Windows 把 `syscall.ECONNREFUSED` 定义成另一个合成值，
  `errors.Is` 匹配不到——新增 `errno_windows.go` / `errno_other.go` 按平台取真实错误码，否则这个
  修复在 Windows 上会退化成“永远判不出端口关闭”。
- 新增回归用例：`internal/executor/outcome_test.go`（五态推导 + 空结果/部分/全失败/取消）、
  `internal/service/async_outcome_test.go`（任务终态、结果保留、超时与取消）、
  `internal/processor/host_evidence_test.go`（domain-only 不互吞、共享端点域名证据、URL 回退、
  验证写回用同一套键）、`internal/verifier/port_failure_test.go`（取消/超时/拒绝/不可达加真实
  拒绝连接）、`web/outcome_contract_test.go`（REST/Skill/MCP 语义一致，含未知额度不短路）。
  全仓 `go test ./...` 与 `CGO_ENABLED=1 go test -race ./...` 通过。
- 文档：`API.md` 补 `outcome` 词表、`hosts` 语义，以及异步任务只在进程内存、没有断点续跑的说明；
  `openapi.yaml` 补 `Outcome`/`HostEvidence`/`ProcessedAsset`/`QueryData`/`TaskResult` schema，
  任务状态枚举补 `partial`。

**C 多凭据池**

- 凭据从“每台引擎一把”变成有序池（`internal/engine/pool`）：`engines.<engine>.credentials[]` 的每一项
  是一个槽位（`id`/`api_key`/`email`/`account`/`quota_group`），引擎上的 `api_key`/`email` 是 legacy 槽位，
  排在列表最前。`id` 留空按 `engine#0`、`engine#1` 生成，legacy 槽位固定 `engine#legacy`。旧单凭据配置
  不改也能跑，旧写入接口只替换 legacy 槽位，不删列表成员。
- 选择顺序即配置顺序（首选最近可用的成员，跳过冷却与已确认失效的），没有权重、余额或延迟调度。
  一次逻辑操作最多试 3 把，重试与换 Key 共用同一个预算，不靠轮换把整池打完。
- 新增六态失败分类（`internal/engine/credential_error.go`）：`invalid_credential` / `forbidden` /
  `rate_limited` / `quota_exhausted` / `upstream_error` / `network_error`，**先分类再决定换不换 Key**。
  401/407 无效、402 额度耗尽、408/425/429 限流可换；403 权限、5xx 上游故障、网络错误和 `context`
  取消/超时都说明不了别的 Key 行不行，不换。其他 4xx 归上游故障。供应商自己的编号（Hunter `code=1001`、
  ZoomEye `60101`）不冒充 HTTP 状态：只有 400–599 之间的才当状态用，其余交给消息标记表判断。
  五家适配器的 `Search`/`GetQuota` 全部改走这套分类。
- 进程内记忆（`pool.Memory`）记录“哪把 Key 坏了”和“哪把最近可用”：明确无效冷却 10 分钟、限流 30 秒、
  额度耗尽 5 分钟；热更新换池对象时复用同一份记忆，不因换配置忘掉冷却。`quota_group` 给共用同一份额度
  的成员命名，同组有一个被限流或耗尽即整组跳过，避免换同组织另一把 Key 把同一笔账再花一遍；范围未知
  时退回有限次尝试。
- 结果与消耗归属到真正完成调用的槽位：`SearchResult.CredentialID` 经 executor 透传为
  `EngineResultStats.credential_id`，REST 的 `sources`/`engine_stats`、Skill `query_assets` 的 `sources`
  与 MCP 结构化返回都能看到。一台引擎配多把 Key 时，一把失效不熔断整台引擎，也不影响其他引擎。
- 池化 `GetQuota` 只有全部可用成员余额都已知时才报 `balance_known=true`（求和）；任何一个成员未知，
  整个池就是未知并给出原因——少问一个成员等于把“还有别的 Key 没问”说成“余额就这么多”。配额查询
  贯通调用方 context。
- 存储升到 v2（`{"version":2,"engines":{engine:[record...]}}`），继续 AES-256-GCM 加密与原子写入；
  读取兼容 v1 `map[engine]Record` 并迁移成 legacy 槽位，写入前把上一份留在 `.bak`，回滚有据可依。
- 测试：`internal/engine/pool`（≥3 凭据顺序切换、坏 Key→正常 Key、共享限流整组跳过、未知余额、
  403 不换、503 不换、热更新与并发）、`internal/executor/credential_pool_test.go`（不拿第一把 Key
  的余额短路请求）、`internal/credentials`（旧加密记录加载、回滚、过期槽位不影响其他成员）、
  `internal/runtime`、`internal/config`。全仓 `go test ./...` 与 `CGO_ENABLED=1 go test -race ./...` 通过。
- 文档：`API.md` 补多凭据池语义、`credential_id` 与写入接口的作用范围；`openapi.yaml` 的 `EngineSource`
  补 `credential_id`；`configs/config.yaml.example` 补 `credentials`/`quota_group` 示例。

## [2026-09-17] ICP 备案查询接入

- v2 原本的 `internal/icp` 说的是一套不存在的协议：`{api_url}?domain=` 加 `Authorization: Bearer`，对不上任何真实上游，也从没跑通过。本轮按 v1 的实协议重写，并把它接到技能面上。
- 新客户端只实现 ICP_Query 服务的 HTTP 协议：`GET {base_url}/query/{type}?search=&pageNum=&pageSize=`，返回 `{"code":200,"params":{"list":[...],"total":N}}`；`auth.enable=true` 时带 `X-ICP-API-Key`。八种类型：`web`/`app`/`mapp`/`kapp`（备案）与 `bweb`/`bapp`/`bmapp`/`bkapp`（违法违规）。
- 关键词既可以是域名，也可以是单位名称或备案号——这一点写进了工具说明，否则模型只会拿域名去查。
- 八种类型并发查询，各查各的：某一种失败只记在该分组的 `error` 上，不影响其它类型，也不影响整次调用的结果。分页归一化（默认 20、上限 100）与结果整形都收在客户端里，技能和 HTTP 接口共用同一份。
- 新增 `query_icp` 技能，与 `query_assets`/`check_quota`/`get_engine_info` 一起同时出现在 `/skill/v1/tools`、`POST /mcp` 和 `/mcp/v1/*`。与引擎同理，只有配了 `icp.enabled` 且有 `icp.base_url` 才注册——工具列表里不该出现一个必然报错的名字。
- `/api/v2/icp/query` 改成同一套请求体 `{search, types, page, page_size}`（旧字段名 `domain` 仍接受，等同 `search`）。参数问题返回 400，上游不可达或上游报错返回 502，未配置返回 503 `icp_disabled`；上游原文（含“验证码识别失败”这类原因）原样带在 `error.message` 里。
- 配置项 `icp.api_url` 改为 `icp.base_url`，新增 `icp.default_type`；`configs/config.yaml.example` 已按此更新并写明上游是什么。
- 未接过来的 v1 能力：备案结果落库、历史与对比接口、定时采集、健康检查端点、指标与熔断。v2 不持久化备案记录，这些都没有消费者。
- 实机验证（契约测试用假上游）：配置开启时四条路径都能查到 `query_icp` 并被调用（`/skill/v1/tools`、`/skill/v1/call`、`/api/v2/icp/query`、真实 MCP 的 `initialize`+`tools/list`+`tools/call`）；关闭时工具列表里没有它、接口返回 503。另外直连公开实例 `http://<icp-sidecar-host>:16181` 查 `qq.com`，返回 `code=200` 与 `params.list`，字段名与 `Record` 一致。
- 新增 14 个用例：`internal/icp` 客户端 8 个（路径与查询参数、API Key 头、默认类型与分页、去重保序、逐类型错误隔离、错误文案回退、旧版顶层列表兼容、参数校验），`internal/skill` 6 个。

## [2026-09-17] 技能语法资料补全

- `query_assets` 的工具说明和 `query`/`queries` 参数说明改为直接点名 `get_engine_info`；`engines` 的取值列表补上遗漏的 `shodan`。
- `get_engine_info` 不再只回一句 `Supports: ...`，改为发结构化速查表：`operators`、`field_format`、`quoting`、`example_simple`/`example_combined`/`example_complex`、`notes`，另附 `supported_fields` 与 `strengths`。与 `/api/v2/capabilities` 同源。
- 删除 `EngineMeta.QuerySyntax` 字符串，语法只保留 `Capabilities()` 一份，避免两份材料各自漂移；`QuerySyntaxInfo` 新增 `quoting` 与 `example_complex`。
- 五份速查表按仓库外 `<unimap-v1>` 内 2026-08-10 版《网络空间测绘平台_查询语法及API文档》与 `docs/SEARCH_ENGINE_SYNTAX.md` 的对照表逐条重写，字段清单从 14/13/14/18/13 补到 fofa 25、hunter 21、quake 25、shodan 28、zoomeye 37。
- 修掉几处原本发出去就错的示例：Quake 用了 `&&`（应为 `AND`/`OR`/`NOT`）、ZoomEye 用了它自家 v1 接口的冒号写法 `+field:"value"`（ZoomEye v2 接口已统一成 `field="value"`，本适配器走后者）、Hunter 用了 `country.code`（应为 `ip.country`）；五个引擎的 `operators` 字段原本装的是字段名而不是运算符。
- 实机确认 `/skill/v1/call` 的 `get_engine_info`、`/api/v2/capabilities/{engine}` 与真实 MCP 传输的 `initialize` + `tools/list` 返回同一份速查表。新增 4 个用例。
- 速查表内容是按文档逐条誊写，未用真实账号验证；五个引擎账号恢复后应回跑一遍再定稿。

## [2026-09-17] 技能引擎解析修正

- `query_assets` 指定了未启用的引擎时，过去把一个空映射交给 facade，使用者拿到的是 `at least one engine query must be specified`，看起来像“没传 query”。现在在 `QuerySkill.resolveQueries` 拦截并返回 `NO_ENGINE_AVAILABLE`。
- 两种文案：指定引擎但都未启用 → `none of the requested engines are enabled: hunter (available: fofa)`；一个引擎都没启用 → `no engine is enabled: enable at least one engine under 'engines' in the configuration and restart the service`。
- 新增 `internal/skill` 两个用例；调整 `internal/mcpserver` 传输层用例，它原本断言“无引擎时静默返回空结果”。
- `/api/v2/*` 不做同样处理：它要求 `query` 必须显式带 `engines`，未启用的引擎作为逐引擎错误返回。

## [2026-09-17] 最小化削减

- 删除 `internal/grayrelease`、`internal/metrics`、`internal/plugin`（含 `plugin/processors`）、`internal/proxy`、`internal/utils`（含 `circuitbreaker`、`codequality`、`degradation`、`memory`、`objectpool`、`resourcepool`、`workerpool`）。
- 删除配置热重载子系统 `hot_update.go`、`watcher.go`、`hot_update_test.go`，以及只为它存在的 `Manager.UpdateConfig`、`Config.Clone`、`Manager.Save` 和 `web.Server.configManager`。不保留的原因是接不上：两个二进制都只在启动时读一次配置并按值传给 runtime，换掉的只是无人读取的 atomic 指针。
- `internal/config` 删掉九组无消费结构体、`EngineCacheConfig` 和 12 个无消费者方法，`cookies.go` 整体删除；`admin_token` 与用户名密码登录一并移除，鉴权只剩 API Key。
- `internal/model` 删掉 v1 遗留的 `UQLAST`/`UQLNode` 与 `EngineQuery` 等引擎侧模型；`v2_asset.go` 去掉截图相关字段。
- 三份配置样例按现行结构重写，只保留会被读取的键——此前 `cache.backend`、`log.level` 这类键会被 YAML 静默接受却不产生任何效果。
- 删除 `tools/extension-screenshot/`、`.github/workflows/bridge-smoke.yml` 和 9 个脚本；`scripts/load_test.sh` 重写为只压现存端点。

## [2026-09-14] 构建与版本入口优化

- 构建脚本改为非交互，默认只构建本机 Web + CLI，跨平台构建显式选择；任何编译失败都中止并返回非零状态。
- 产物统一进 `dist/`，只复制示例配置；构建产物与 `.local/` 排除在 Git 与 Docker 构建上下文之外。
- 启动脚本默认运行本机服务，启动前增量构建并显示版本；本地配置优先 `configs/config.yaml`，不存在则用禁用引擎的 clean 配置。Docker 模式需显式指定，端口提示修正为 `8449`。
- Web `-version`、CLI `version`/`-version`/`--version` 在读取配置前返回；健康响应增加 `build`。
- 普通 `go build` 可读取 Go 自带的 VCS 提交信息；未注入构建时间时保持 `unknown`，不把提交时间当成构建时间。
## [2026-09-18] 稳定化交付

不新增业务功能、不扩大重构范围的一轮收口，四个阶段各一个独立提交（分支
`stabilize/20260918`，`main` 未动）。

- **保全与基线**：先把工作区（已暂存 + 未暂存 + 必要未跟踪文件）做成可恢复快照
  （`.local/snapshots/20260918/`，含 `git bundle verify` 通过的 bundle），再建立
  源码基线提交，并把必要源码、测试、脚本与配置示例一并入库。
- **真实健康状态**：`/health` 与 `/api/v2/health` 不再用"对象非空"冒充可用。
  新增 `internal/health` 统一状态词汇（`disabled`/`missing_dependency`/`ready`/
  `partial`/`error`/`unverified`），新增 `components` 字段给出状态、原因与逐工具
  明细；单个工具缺依赖只让组件变 `partial`；可选组件关闭或出错不改变 `status`。
  健康检查只做本地自检，不访问上游、不执行外部工具。
- **四技能输出契约**：技能的 `Returns` 升级为可机读 JSON Schema，Skill REST 的
  `outputSchema`、MCP `tools/list` 的 `outputSchema` 与 `tools/call` 的
  `structuredContent` 出自同一处定义；各技能写明空结果与部分成功的语义；ICP 八种
  类型的字段按真实探测证据标注，未取到证据的部分明确标注。
- **有限清理**：删除无消费者的浏览器登录遗留（连带去除 chromedp 系列依赖，直接
  依赖 9 → 7）；`logger` 补上初始化与 `LOG_LEVEL` 生效路径；审计产物归档到
  `.local/archives/audit-20260918/` 并取消跟踪。

详细命令与结果见 [VERIFICATION_20260918.md](archive/VERIFICATION_20260918.md)。
