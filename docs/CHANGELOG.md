# UniMap v2 变更日志

> 本文件按发生日期记录变更，最新在上。条目只代表对应日期的事实，当时的“待办”“未提交”不代表现在；当前状态以 README、API、ARCHITECTURE 和 [CURRENT_STATUS.md](CURRENT_STATUS.md) 为准，更细的清单在后者。

**基线**：本地与远端 `main` 都停在 `a6355d59806e4566e2ad34083112c422d99d665e`（2026-09-03）。2026-09-18 起的
A/B/C 改动提交在分支 `fix/20260918-trustworthy-query` 上（基于 `stabilize/20260918` 的 `f81ed37`），
尚未合并进 `main`；该分支已于 2026-09-19 推送为 PR #6。

---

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
- **参考包吸收的文档部分**：新增 [RECON_PLAYBOOK_20260919.md](RECON_PLAYBOOK_20260919.md)，记录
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
    2026-08-02 的旧修订（[VERIFICATION_20260802.md](VERIFICATION_20260802.md)）。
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
- 实机验证（契约测试用假上游）：配置开启时四条路径都能查到 `query_icp` 并被调用（`/skill/v1/tools`、`/skill/v1/call`、`/api/v2/icp/query`、真实 MCP 的 `initialize`+`tools/list`+`tools/call`）；关闭时工具列表里没有它、接口返回 503。另外直连公开实例 `http://132.232.231.41:16181` 查 `qq.com`，返回 `code=200` 与 `params.list`，字段名与 `Record` 一致。
- 新增 14 个用例：`internal/icp` 客户端 8 个（路径与查询参数、API Key 头、默认类型与分页、去重保序、逐类型错误隔离、错误文案回退、旧版顶层列表兼容、参数校验），`internal/skill` 6 个。

## [2026-09-17] 技能语法资料补全

- `query_assets` 的工具说明和 `query`/`queries` 参数说明改为直接点名 `get_engine_info`；`engines` 的取值列表补上遗漏的 `shodan`。
- `get_engine_info` 不再只回一句 `Supports: ...`，改为发结构化速查表：`operators`、`field_format`、`quoting`、`example_simple`/`example_combined`/`example_complex`、`notes`，另附 `supported_fields` 与 `strengths`。与 `/api/v2/capabilities` 同源。
- 删除 `EngineMeta.QuerySyntax` 字符串，语法只保留 `Capabilities()` 一份，避免两份材料各自漂移；`QuerySyntaxInfo` 新增 `quoting` 与 `example_complex`。
- 五份速查表按仓库外 `D:\Project\Go_project\unimap` 内 2026-08-10 版《网络空间测绘平台_查询语法及API文档》与 `docs/SEARCH_ENGINE_SYNTAX.md` 的对照表逐条重写，字段清单从 14/13/14/18/13 补到 fofa 25、hunter 21、quake 25、shodan 28、zoomeye 37。
- 修掉几处原本发出去就错的示例：Quake 用了 `&&`（应为 `AND`/`OR`/`NOT`）、ZoomEye 用了 v1 的冒号写法（v2 已弃用）、Hunter 用了 `country.code`（应为 `ip.country`）；五个引擎的 `operators` 字段原本装的是字段名而不是运算符。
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

详细命令与结果见 [VERIFICATION_20260918.md](VERIFICATION_20260918.md)。
