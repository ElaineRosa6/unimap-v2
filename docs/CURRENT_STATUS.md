# UniMap v2 当前工程状态

核对日期：2026-09-19（Asia/Shanghai）。本文件是工程状态入口；账号、引擎和部署的历史验证不替代实时检查。

最近一轮（稳定化交付）的逐项命令与结果见 [VERIFICATION_20260918.md](VERIFICATION_20260918.md)。

能力缺口核实与实施规划见 [GAP_ANALYSIS_20260918.md](GAP_ANALYSIS_20260918.md) 与
[PLAN_NEXT_20260918.md](PLAN_NEXT_20260918.md)；其中被批准为下一轮范围的 A/B/C 三段见
[UNIMAP_V2_FINAL_DECISION_f81ed37_20260918.md](UNIMAP_V2_FINAL_DECISION_f81ed37_20260918.md)，
已实施在分支 `fix/20260918-trustworthy-query` 上（逐条结果见 CHANGELOG 的 2026-09-18 与
2026-09-19 条目），尚未合并；两份规划里 A/B/C 之外的条目仍是待办。

按日期记录的历次改动见 [CHANGELOG.md](CHANGELOG.md)；本文件只描述当前状态。

## 代码基线

- `main` 与 `origin/main` 仍停在 `a6355d59806e4566e2ad34083112c422d99d665e`（2026-09-03）。
- 2026-09-14 与 2026-09-17 两轮改动，连同 2026-09-18 的稳定化交付，已全部提交在分支
  `stabilize/20260918` 上（`a6355d5 → c2038c7 → ed8b6ab → 48ffcac → 1af6f3e → f81ed37`）。
- 2026-09-18/19 的可信查询交付（决议 A/B/C，含 Go 工具链与依赖安全升级）提交在以上分支之上新建的
  `fix/20260918-trustworthy-query`（`f81ed37` 之上，逐条改动见 CHANGELOG）。该分支已在 2026-09-19 推送为
  [PR #6](https://github.com/ElaineRosa6/unimap-v2/pull/6)（对 `main`）且 CI 全绿；两个分支都未合并到
  `main`，是否合并由使用者决定。
- 2026-09-18 稳定化交付后的规模统计（该轮口径，未在新分支上重算）：生产 Go 代码 12379 行、测试 6318 行，`internal` 顶层包 20 个，直接依赖 7 个，`go.sum` 107 行，`^func Test` 计 287 个。
- 统一 Runtime、Skill 多引擎原生查询和标准 MCP Streamable HTTP `/mcp` 已合入。
- 2026-09-17 最小化削减后：生产 Go 23176 → 13620 行，全部 Go 37915 → 20693 行；`internal` 顶层包 24 → 19；直接依赖 13 → 9，间接依赖 30 → 23，`go.sum` 152 → 126 行。
- v1 保留 Web UI、浏览器自动化等职责；v2 为纯 API/CLI/Agent 执行服务，没有 GUI 构建目标。

## 2026-09-19 企业查询（风鸟）与爱企查页面解析

两条新通道：企业工商与风险数据走风鸟（Riskbird）的 API，爱企查公司详情页走已登录的浏览器。
分工写死为"空间搜索引擎只保留 API 通道，需要登录态的只做爱企查页面"。

- `internal/fengniao`：模糊搜索定主体 + 逐维度取数，11 个维度（工商 B1–B5、法律诉讼 C2–C4、
  经营风险 D1/D2/D11）。`dimension` 也吃上游关键词表的说法（股东、股权结构、董监高、老赖、限高）
  与尽调方案（`due_diligence`/`尽调` 一次定主体、按顺序查完 11 个维度，个别失败记在 `failures`，
  不丢其它维度）。多把 Key 共用同一账号日额度，只有凭据级失败（被拒或额度耗尽）才换下一把。
- `internal/aiqicha` 与技能 `fetch_company_page`：只接受 `aiqicha.baidu.com/company_detail_<pid>`，
  读页面内嵌的 `window.pageData.result`（名称、信用代码、法定代表人、注册资本、成立日期、状态、
  地址、经营范围、行业四级分类、电话邮箱官网、简介、疑似最终受益人）。页签后面的股东、主要人员、
  对外投资、变更记录要点击才加载，契约里写明拿不到。搜索页在 headless 下必然撞百度安全验证，
  直接拒绝。
- **入口**：`unimap-cli company dimensions|query|page`、`POST /api/v2/company/query`、
  技能 `query_company` 与 `fetch_company_page`（都是配好凭据或可用 profile 才注册）。
- **浏览器抓取补了回退**：带 `--virtual-time-budget` 的那次卡住时，退回不带预算的抓取并标记
  `budget_skipped`；两次尝试各自拿预算，避免第一次吃光整条链路的时间。
- **真机验证**：尽调方案对真实上游一次跑通 11 个维度（B1/B2 ok，B3 5 条，B4 上游总数 36、返回
  5 条并标出截断，B5 总数 34，D1/D2/D11/C2/C3/C4 empty）；简称"腾讯"命中 5 家时返回 `ambiguous`；
  真实爱企查详情页抓取 + 解析成功（305KB DOM，两次尝试共 36.5 秒）。
- **未做**：风鸟 Web 端不做（只用 API）；爱企查页签后面的数据不做（需要点击）；风鸟带
  `penaltyAm` 单位换算之类的展示层转换不做，只如实回传上游字段。

## 2026-09-19 浏览器抓取（渲染后 DOM）

`internal/browser` + `unimap-cli browser`：给"数据在登录态之后、由前端异步渲染"的页面用
（爱企查这类）。登录态留在一个专门的 Chrome 用户数据目录里，v2 只发一条本地进程命令，不接收
也不写任何 Cookie 明文。

- 入口只有 CLI：`browser status`（只检查配置与路径）与 `browser capture --url <url> [--out file]`。
  `browser.profile_dir` 为空或不存在时直接拒绝——空 profile 等于无凭据请求。
- 驱动方式是 `--headless=new --dump-dom --virtual-time-budget`，没有 WebSocket、没有调试端口，
  因此**没有新增依赖**。代价是不能点击/滚动/等待元素。
- 真机验证：真实 Chrome 抓本地页面，内容由 800ms 后的定时器写入，`integration` 标记下通过；
  另有走完整 CLI 路径的用例（它抓出了 timeout 为 0 时上下文立即过期的 bug，已修）。
- 爱企查的页面解析规则与对外入口已由上一节补上（`internal/aiqicha`、技能 `fetch_company_page`、
  `unimap-cli company page`）：解析规则是对着真实页面写的，需要本机先做一次登录。
## 2026-09-19 Mode 9.3 可达性验证

`internal/reachability` 落地参考包 Mode 9 的 9.3–9.5：DNS 解析、HTTP(S) 可达、页面类型与重点标签。
参考包走的是已登录 Chrome 逐页导航，v2 直接走 DNS + HTTP(S)——不需要浏览器、不需要登录态，
而且能拿到 Chrome 层面看不到的证据：状态码、`Server`、TLS 校验结果和 PTR 反查。

- 入口：`POST /api/v2/reachability/check`（`api:execute`，请求体 `{domains}`，单次上限 200）与技能
  `check_reachability`。两者共用同一个探测器和同一个 `BuildReport`，响应结构一致。
- 不需要凭据也不查引擎，所以不消耗额度，也没有开关：技能永远注册，接口永远可用。
- 证书校验失败仍取回页面，同时报 `tls_verified: false` 与 `tls_error` 原文；`independent_segment`
  只在批次内相对判定，跨批次不成立；单域名探测永远不打这个标签。
- 分级、页面类型、标签的判定规则和字段含义写在 `docs/API.md` 的"域名可达性验证"一节。
- 未做：爱企查股权穿透本身（页面解析规则与对外接口）尚未实现，驱动层已就位（见上一节）。`docs/PLAN_NEXT_20260918.md` 与
  `docs/GAP_ANALYSIS_20260918.md` 里"不内置企查类爬虫、股权数据走外部输入"的结论尚未被推翻，
  路线待定（付费开放平台 API 还是浏览器登录态解析）。
## 2026-09-19 空间搜索引擎只保留 API 通道

五家空间搜索引擎（FOFA/Hunter/ZoomEye/Quake/Shodan）现在只有官方 API Key 一条通道，Cookie/浏览器
登录态通道按决议整体移除；登录态驱动的能力只保留给爱企查股权穿透与 Mode 9.3 可达性验证（Mode 9.3 与浏览器抓取层已实现，爱企查解析规则未做）。

- 适配器侧的 `NewXxxAdapterWithCookie` / `NewXxxAdapterWithBrowserCookies`、网页版 API 查询、
  `Channels()`/`GetAuthMode()`、`cookieJar` 与 `CookieConfig` 全部删除。
- `internal/engine/fallback.go` 与 `SearchResult.Source/Degraded/DegradedReason`、
  `executor.EngineResultStats` 的同名字段、`processor.EngineRawResult` 的对应透传字段一并删除。
- 配置面：四台引擎的 `cookies`、fofa 的 `web_url`/`use_web_api` 从 `internal/config` 删除；历史磁盘上
  的非 `api_key` 槽位在读取时直接丢弃。
- 接口面：`POST /api/v2/auth/{engine}/cookies` 路由删除，`GET /api/v2/auth/status` 回到
  `engine` + `authenticated`，`GET /api/v2/quota` 不再输出 `is_browser_logged`。
- 与登录态无关的成果保留未动：`credentials` 备用槽位、`precision_tiers`、`keyword_confidence`、ICP 限流。
## 2026-09-19 工具链与依赖安全升级

- `go.mod` 声明的 Go 版本从 `1.25.7` 升到 `1.25.13`，`golang.org/x/net` 从 `v0.52.0` 升到 `v0.56.0`
  （连带 `golang.org/x/sys` 到 `v0.46.0`）。升级前 `govulncheck ./...` 报 16 个可达的标准库漏洞，
  `Fixed in` 最高要求 `go1.25.13`；`golang.org/x/net` 另有模块级条目要求 ≥ `v0.55.0`，升到 `v0.55.0`
  后还暴露一条要求 ≥ `v0.56.0` 的条目。升级后同一条命令报 0 个可达漏洞、0 个模块级待办。
- 新工具链上 `go build ./...`、`go vet ./...`、`CGO_ENABLED=1 go test -count=1 ./...` 与
  `CGO_ENABLED=1 go test -race -count=1 ./...` 全部通过。此前 1.25.7 工具链缺 `covdata` 导致全量
  覆盖记录失败的问题随之消失：`go test -coverprofile=... ./...` 全量通过，语句覆盖率 60.5%。
- `Dockerfile` 保持浮动的 `golang:1.25-alpine`：镜像内的 Go 若低于 `go.mod` 声明，`GOTOOLCHAIN=auto`
  会在构建阶段自行取用 1.25.13，浮动在 1.25 线上也能持续拿到安全补丁。本机没有 Docker，镜像构建与
  容器运行仍未实跑，Docker 状态仍按未验证处理。CI 用 `go-version-file: go.mod`，随 `go.mod` 自动切换。

## 2026-09-19 验证范围与遗留问题

已验证（2026-09-19，提交 `86cf3b7`）：

- 本机（Windows，go1.25.13）：`go build ./...`、`go vet ./...`、`CGO_ENABLED=1 go test -count=1 ./...`、
  `CGO_ENABLED=1 go test -race -count=1 ./...`、`go test -coverprofile=... -covermode=atomic ./...`
  （语句覆盖率 60.5%）全部通过；干净 LF 检出上 `gofmt -l .` 输出为空、
  `GOOS=linux/darwin go build ./...`（CGO_ENABLED=0）通过；`govulncheck ./...` 报 0 个可达漏洞。
- GitHub Actions（PR #6，提交 `86cf3b7`，run 35374022096）：Build / Lint / Test 的 ubuntu-latest 与
  macos-latest 六个 job 以及 Security Scan 全部通过；Docker Build & Push 按发布门禁跳过。

未验证与遗留问题（未解决前，相关结论一律按未验证处理）：

- 真实上游：五家测绘引擎与 ICP 都没有用真实账号跑过，失败分类与轮换结论目前只基于本机 HTTP 上游的真实
  报文形状。
- Docker：本机没有 Docker CLI，本分支的镜像构建与容器运行都没有实跑过；仓库里最近一次通过的实跑记录是
  2026-08-02 的旧修订（[VERIFICATION_20260802.md](VERIFICATION_20260802.md)）。
- 非 Windows 运行：CI 已在 ubuntu-latest 与 macos-latest 上跑通构建、vet、gofmt 与 `-race` 测试，但没有
  在这两个系统上以二进制或容器形式启动过服务；本机只做了交叉编译。
- `golangci-lint`：28 条命中未清理（CI 里是 `continue-on-error`）。26 条在既有文件里，2 条是本分支新增的
  `internal/credentials/store_test.go:105` 与 `:124` 的 `govet` shadow；另有 3 条 `gofmt` 命中是 Windows
  工作区 CRLF 造成的误报（干净 LF 检出上 `gofmt -l .` 为空）。本机版本 v1.64.8；CI 已改为固定
  v1.64.8 + `install-mode: goinstall` —— 默认下载的预编译包由 go1.24 构建，加载 go1.25.13 的模块会直接
  退出，加上 `continue-on-error` 就是连续若干轮空转（见 [CHANGELOG.md](CHANGELOG.md) 2026-09-19 条目）。
- 验证深度：`mode` 的 quick/full/deep 与验证深度仍然无关，本分支只删掉了一个无人读取的字段；做成真实的
  分级验证是一次行为变更（active 模式会失去 `service`/`version`/`banner`），需要单独一轮。`CrossVerify`
  同样没有消费者，本分支未处理。
- 备用凭据槽位没有真实上游验证：池子的换 Key 规则都在假上游（httptest）上覆盖，参考包里的 FOFA 明文日卡\n  已经过期，“备用 Key 被真正选中”没有被真实引擎确认过。

## 2026-09-19 备用凭据与查询精度分级

这一轮处理参考包（`自动化信息收集Skills/`，未入库）里可吸收的部分，并补上 API 通道的回退。
逐项改动见 [CHANGELOG.md](CHANGELOG.md) 的同日条目，可落地的作业约定见
[RECON_PLAYBOOK_20260919.md](RECON_PLAYBOOK_20260919.md)。

- **备用凭据**：`configs/config.yaml.example` 的 `fofa.credentials` 里现在有一条备用槽位
  （`id: fofa#legacy-daycard`），内容是参考包里那张 2026-07-19 到期的 FOFA 日卡。它排在 legacy 槽位
  之后，只有主凭据出现凭据级失败才会轮到。生产仍推荐加密存储（`./data/engine_credentials.enc`）。
- **查询精度分级**：`/api/v2/capabilities` 与 `/api/v2/capabilities/{engine}` 新增
  `precision_tiers`，五家引擎各给出 high/medium/low 三档与依据。语法说“怎么写”，分级说“写对之后
  值不值得信”。
- **模糊查询置信度**：`/api/v2/query` 与 `/api/v2/search` 对正文/裸词这类模糊查询逐引擎输出
  `keyword_confidence`（唯一 IP 数 + 标题命中比例）。字段缺席表示“这次没有模糊查询”。
- **登录态通道已移除**：本轮一度加上的浏览器会话回退与 `channels` 通道状态，同日晚些按决议整体删除，
  现状见上面「空间搜索引擎只保留 API 通道」一节。

## 2026-09-18 稳定化交付

不新增业务功能、不扩大重构范围的一轮收口，五步各自独立提交，全部验证命令与结果
记录在 [VERIFICATION_20260918.md](VERIFICATION_20260918.md)。

- **保全与基线**：`main` 之上建立保全分支，工作区先做可恢复快照
  （`.local/snapshots/20260918/`，bundle 通过 `git bundle verify`），再提交源码基线；
  未入库的必要文件（`internal/skill/icp.go`、`scripts/build.ps1`、`.gitattributes`、
  若干测试、`docs/CURRENT_STATUS.md`、`docs/CHANGELOG.md`）全部补齐。
- **真实健康状态**：`/health` 与 `/api/v2/health` 过去用"对象非空"冒充 ICP/PDTools
  可用（`s.icpClient != nil`、`s.pdTools != nil`），v2 健康接口还上报了并不存在的
  `database`/`cache` 组件。现在统一由 `internal/health` 表达状态：`disabled`、
  `missing_dependency`、`ready`、`partial`、`error`、`unverified`。顶层 `icp`/`pdtools`
  等于组件 `usable`，另有 `components` 给出原因与逐工具明细；单个工具缺依赖只让组件
  变 `partial`；可选组件关闭或出错都不改变 `status`。两个状态方法都只做本地自检
  （配置完整性、`LookPath`），健康检查不消耗任何查询额度。
- **四技能输出契约**：`Returns` 升级为可机读 JSON Schema，`DescribeSkill` 同时产出
  `inputSchema` 与 `outputSchema`；Skill REST、MCP `tools/list` 与 `tools/call` 的
  `structuredContent` 出自同一处定义。空结果与部分成功的既有语义写进各自的 schema
  描述；ICP 八种类型的字段按真实探测证据标注，违法违规四类没有样本的部分明确标注
  为"字段未经证实"。
- **有限清理**：删除 `internal/auth/browser_login.go` 与 `v2_auth.go`（互相引用、无其它
  消费者、无测试），`go mod tidy` 后 chromedp 系列依赖全部退出（直接依赖 9 → 7）；
  `logger` 补上 `InitFromEnv` 并由 `cmd/unimap-web` 调用，`LOG_LEVEL` 才真正生效；
  审计产物归档到 `.local/archives/audit-20260918/` 并取消跟踪；`pyghidra_mcp_projects/`
  加入 `.gitignore`。

## 2026-09-17 ICP 备案查询接入

v2 的 `internal/icp` 此前说的是一套不存在的协议（`{api_url}?domain=` + `Authorization: Bearer`），对不上任何真实上游，也从没被跑通过，而且完全没有出现在技能面上。现在按 v1 的实协议重写，并作为第四个技能接进来。

上游是独立的 ICP_Query 服务（`D:\Project\Go_project\ICP_Query`）：它要逆向工信部政务服务平台并解滑块验证码，所以单独跑一个进程。协议只有一条：

```
GET {base_url}/query/{type}?search=<关键词>&pageNum=<页>&pageSize=<每页>
→ {"code":200,"params":{"list":[...],"total":N}}
```

八种类型：`web`/`app`/`mapp`/`kapp`（备案）与 `bweb`/`bapp`/`bmapp`/`bkapp`（违法违规）。关键词可以是域名、单位名称或备案号。上游 `auth.enable=true` 时才需要 `X-ICP-API-Key`，默认关闭。

### 落地方式

- `internal/icp/client.go` 重写：八种类型并发查询，逐类型隔离错误（某一种失败只记在该分组的 `error` 上），分页归一化（默认 20、上限 100）与结果整形都收在客户端的 `Search` 里。技能与 HTTP 接口都调它，不各写一份响应。
- 新增 `internal/skill/icp.go`（技能名 `query_icp`）。工具说明写明八种类型与三种关键词形态——不写，模型就会只查 `web`、只拿域名去查。
- `runtime.BuildSkillRegistry` 多收一个 ICP 客户端：只有 `icp.enabled` 且 `icp.base_url` 非空时才注册这个工具。与引擎同一个道理，工具列表里不该出现一个必然报错的名字。
- `/api/v2/icp/query` 与新客户端对齐：请求体 `{search, types, page, page_size}`（旧字段名 `domain` 仍接受），参数问题 400、上游失败 502、未配置 503 `icp_disabled`。上游原文（“验证码识别失败”这类）原样带在 `error.message` 里，而不是压成一句“查询失败”。
- 配置项 `icp.api_url` → `icp.base_url`，新增 `icp.default_type`（默认 `web`）；`icp.base_url` 与 `icp.api_key` 支持 `${ENV}` 展开。

### 没有接过来的 v1 能力

备案结果落库、历史与对比接口（`/icp/history`、`/icp/compare`）、定时采集、健康检查端点、指标与熔断。v2 不持久化备案记录，这些在 v2 里都没有消费者；真要用历史对比，应该由调用方（或 agent）自己存。

### 实机验证

用假上游（真的 HTTP 服务，真的走协议）跑通四条路径：`/skill/v1/tools` 列出 `query_icp`、`/skill/v1/call` 调用成功且失败类型只影响自己那一组、`/api/v2/icp/query` 返回同样的分组结构、真实 MCP 传输 `initialize` + `tools/list` + `tools/call` 一致。上游实际收到的是 `/query/web?pageNum=1&pageSize=5&search=…`，路径与参数名与协议一致。把 `icp.enabled` 改成 false 重启后，工具列表里没有 `query_icp`，接口返回 503。

`internal/icp` 另有 15 个契约用例（httptest 假上游），语句覆盖率 93.6%。

公开实例 `http://132.232.231.41:16181` 直连查 `qq.com`：`code=200`、`params.list` 一条，字段名（`domain`/`unitName`/`mainLicence`/`serviceLicence`/`natureName`/`updateRecordTime` 等）与 `Record` 一致。注意这是别人的部署，只做了这一次只读探测；正式使用请自建实例或指向自己的地址。

## 2026-09-17 最小化削减

判定口径：一个类型、字段、方法或脚本，若在定义它的包之外找不到消费者，且删掉后不影响任何能跑起来的路径，即视为死代码。每条都在改后由编译器或实机复核。

### 删除的包

`internal/grayrelease`、`internal/metrics`、`internal/plugin`（含 `plugin/processors`）、`internal/proxy`、`internal/utils`（含 `circuitbreaker`、`codequality`、`degradation`、`memory`、`objectpool`、`resourcepool`、`workerpool`）。

`internal/utils` 的 `MemoryCache`/`QueryCache` 经 `git grep` 在 HEAD 上确认从未被生产代码构造过，删除不改变运行时缓存行为——真正的查询缓存在 facade 内。

### 配置面削减

`internal/config` 删掉 `Screenshot`、`Cache`、`Distributed`、`Alerting`、`Backup`、`Scheduler`、`Network`、`System`、`Log` 九组结构体、`EngineCacheConfig` 以及 12 个无消费者方法，`cookies.go` 整个文件删除。仍在读取的活配置只剩 `engines` / `web` / `icp` / `pdtools` / `proxy` / `persistence`。

被删的这些键过去会被 YAML 静默接受但不产生任何效果（例如 `cache.backend: redis`、`log.level: debug`），是最小化前最容易误导使用者的地方。`admin_token` 与用户名密码登录一并移除，鉴权只剩 API Key 一种（`internal/auth.AuthMiddleware`）。

### 热重载子系统删除

删除 `hot_update.go`（278 行）、`watcher.go`（108 行）、`hot_update_test.go`（633 行、33 个测试），以及只为它存在的 `Manager.UpdateConfig`、`Config.Clone`（含 `cloneCookies`/`cloneStringSlice`）、`Manager.Save` 和 `web.Server.configManager` 字段；`web.NewServer` 因此由三参改为两参。

不保留的原因不是"暂时没接上"，而是**接不上**：两个二进制都只在启动时调用一次 `GetConfig()`，把配置**按值**交给 runtime，`s.config` 只在 `Start()` 里读一次。即使把 `HotUpdateManager` 启动起来，换掉的也只是 manager 内部那个 atomic 指针，运行中的引擎注册表、限流器和 CORS 已经各自捕获了启动时的值。原设计里的 30 秒轮询、SHA-256 校验和比对、10 版历史、自动回滚定时器，全都作用在这个无人读取的指针上。要让配置真正热更新，得先让各组件改成按次读取配置——那是另一件事。

运行时因此没有行为损失：配置变更一直需要重启进程。`Manager.Save`（把当前配置写回文件）同样没有任何调用方——没有 CLI 命令或接口会写配置。

### 数据模型削减

`internal/model/unimap.go` 101 → 24 行，删 `UQLAST`/`UQLNode`（v1 UQL 遗留，项目自身的优化文档已否掉该方向）与 `EngineQuery`/`EngineResult`/`EngineAdapter`/`FieldMapping`/`EngineConfig`/`MergeResult`；`v2_asset.go` 去掉 `ScreenshotInfo` 与 `Asset.Screenshot`，删 `SearchRequest`/`SearchResult`/`SearchStats`。`GeoInfo` 经编译器判定仍被 `Annotation.Geo` 使用，保留。

### 配置样例与文档

`configs/config.clean.yaml`、`configs/config.docker.yaml`、`configs/config.yaml.example` 三份按现行结构重写，只保留会被读取的键；README 修正了指向不存在键的示例。

### 死脚本与 CI 清理

删除 `tools/extension-screenshot/`（浏览器扩展，只打已删的 `/api/screenshot/bridge/*`）与 `.github/workflows/bridge-smoke.yml`（作业对象已消失），以及 9 个脚本：`bridge_e2e.ps1`、`day15_distributed_e2e.{ps1,sh}`、`rollback_extension_to_cdp.{ps1,sh}`、`rollback-closure.ps1`、`cleanup.sh`、`cleanup2.sh`、`verify_docs.sh`。其中 `verify_docs.sh` 还会断言 `MaxConcurrent`/`CacheTTL` 等已删配置项必须存在，留着会把后来人往反方向推。

`scripts/load_test.sh` 保留并重写：原来 6 个阶段里 4 个打的是已删路由，默认端口也是过期的 8448；现在只压本地端点（`/health`、`/api/v2/engines`、`/api/v2/capabilities`、`/openapi.yaml`），端口 8449，需要鉴权的阶段用 `UNIMAP_API_KEY` 传入。

## 2026-09-17 技能引擎解析修正

`query_assets` 指定了未启用的引擎时，过去会把一个空的查询映射交给 facade，使用者拿到的是 `at least one engine query must be specified`——看起来像"没传 query"，实际是"指定的引擎一个都没开"。现在在 `QuerySkill.resolveQueries` 里就拦截，返回 `NO_ENGINE_AVAILABLE`：

- 指定了引擎但都未启用：`none of the requested engines are enabled: hunter (available: fofa)`
- 一个引擎都没启用：`no engine is enabled: enable at least one engine under 'engines' in the configuration and restart the service`

新增 `internal/skill` 两个用例，并调整 `internal/mcpserver` 的传输层用例（它原本断言"无引擎时静默返回空结果"，现在断言明确报错）。`/api/v2/*` 不需要同样处理：它要求 `query` 必须显式带 `engines`，未启用的引擎会作为逐引擎错误记录返回。

上述两个错误文案在实机上确认过：fofa 启用、hunter 未启用时分别触发两种分支。

## 2026-09-17 技能语法资料补全

v2 的前提是「AI 负责生成引擎原生查询」，但服务交给 AI 的语法材料只有每个引擎一句 `Supports: ...` 加四条单条件示例，而且 `query_assets` 的工具说明和参数说明都没有指向它——模型不问，就等于没有。更糟的是几处发出去的示例本身是错的：Quake 的组合示例用了 `&&`（Quake 只认 `AND`/`OR`/`NOT`），ZoomEye 用了 v1 的冒号写法 `field:"value"`（v2 已弃用），Hunter 用了 `country.code`（实际是 `ip.country`），五个引擎的 `operators` 字段里装的其实是字段名而不是运算符。

### 改了什么

1. `query_assets` 的说明和 `query`/`queries` 参数说明都直接点名 `get_engine_info`；`engines` 的取值列表补上遗漏的 `shodan`。
2. `get_engine_info` 改发结构化速查表：`operators`、`field_format`、`quoting`、`example_simple` / `example_combined` / `example_complex`、`notes`，另附 `supported_fields` 与 `strengths`，与 `/api/v2/capabilities` 同源。
3. 删掉 `EngineMeta.QuerySyntax` 字符串：语法只留 `Capabilities()` 一份，否则两份材料必然各自漂移。`QuerySyntaxInfo` 新增 `quoting` 与 `example_complex`。
4. 五份速查表按 `D:\Project\Go_project\unimap` 里 2026-08-10 版的《网络空间测绘平台_查询语法及API文档》逐条重写，并参考同仓库 `docs/SEARCH_ENGINE_SYNTAX.md` 的对照表（分隔符、引号、AND/OR/NOT、分组、取值域）。字段清单同步补齐：fofa 14→25、hunter 13→21、quake 14→25、shodan 18→28、zoomeye 13→37。

最容易被写错的三件事现在都写在材料里：分隔符（FOFA / Hunter / ZoomEye 用 `=`，Quake / Shodan 用 `:`）、连接符（符号 `&&` / 英文词 `AND` / Shodan 只能空格并列）、引号规则。Shodan 那一条还写明它没有括号、没有跨字段 OR，跨字段的"或"只能拆成多条查询。

### 验证

实机跑通三条路径并确认返回同一份速查表：`/skill/v1/call` 调 `get_engine_info`、`/api/v2/capabilities/{engine}`，以及真实 MCP 传输的 `initialize` + `tools/list`（后者的工具说明已指向 `get_engine_info`）。新增 4 个用例覆盖这次改动，其中 `internal/engine/capabilities_test.go` 会拦下"示例里用了别的引擎的连接符"和"速查表缺字段"这两类回归。

## 未决事项

- 日志开关在 2026-09-18 恢复了一条真实路径：`logger.Init` 过去从未被调用，现在由
  `cmd/unimap-web` 通过 `logger.InitFromEnv` 调用，`LOG_LEVEL`（debug/info/warn/error）
  生效，未知值回落 `info`；没有恢复 `log.file` 等文件输出旋钮。
- 其余三个旋钮（`system.max_concurrent`、`system.retry_attempts`、`system.user_agent`）
  仍因无读取方而缺失：executor 的并行执行（`executeParallel`）按引擎数直接起 goroutine，
  没有并发上限；查询缓存 TTL 硬编码为 `service.DefaultQueryCacheTTL`（5 分钟）。若要恢复，每项约三行。
- 五个引擎的语法速查表与字段清单来自仓库内 2026-08-10 版的语法核对文档，本轮没有真实账号可对照，属于"按文档逐条誊写"而不是"实机验证"。Hunter 那份文档自己就注明帮助页需要登录态，少见字段尤其不确定；拿到账号后应拿真实查询回跑一遍再改。
- 未入库文件问题在 2026-09-18 的基线提交中已解决：`.gitattributes`、`scripts/build.ps1`、
  `docs/CURRENT_STATUS.md`、`docs/CHANGELOG.md` 以及 `internal/skill/icp.go` 等测试文件
  都已进入版本库，干净检出已实测可构建、可测试、可启动。
- `pyghidra_mcp_projects/` 是与本项目无关的残留目录，2026-09-18 起加入 `.gitignore`，
  文件原地保留。
- `main` 尚未合并 `stabilize/20260918`；真实引擎账号、Docker 与跨平台验收仍未完成，
  逐项状态见 [VERIFICATION_20260918.md](VERIFICATION_20260918.md)。

## 2026-09-14 工程优化（构建与版本入口）

- 构建脚本改为非交互，默认只构建本机 Web + CLI；跨平台构建显式选择。任何编译失败均中止并返回非零状态。
- 产物统一进入 `dist/`，只复制示例配置；构建产物和本机归档 `.local/` 均排除在 Git 与 Docker 构建上下文之外。
- 启动脚本默认运行本机服务，启动前增量构建并显示版本。使用本地配置时优先 `configs/config.yaml`，不存在则使用禁用引擎的 clean 配置。
- Docker 启动需显式选择，使用 `docker compose`；端口提示修正为 `8449`，不把启动命令成功当作健康验收。
- Web `-version`、CLI `version`/`-version`/`--version` 在读取配置前返回；健康响应增加 `build`。统一显示版本、提交、构建时间及源码修改标记。
- 普通 `go build` 可读取 Go 自带的 VCS 提交信息；未注入构建时间时保持 `unknown`，不把提交时间误标成构建时间。

## 本机目录

`Go_project` 顶层的 UniMap 系列只保留 `unimap` 和 `unimap-v2`。其他项目未改动。

原 `unimap-v2-artifacts`、`unimap-v2-rollback-check` 已可逆移入本仓库 `.local/archives/`，历史归档的关键文件哈希已复核。未删除历史材料，因此此次目录整理不释放这部分磁盘空间。

旧记录中的绝对路径仍保留历史原文；读取时将其前缀映射到新的归档目录。旧回滚脚本默认针对当时分支，不应直接用于当前 `main`。

## 常用命令

从仓库根目录执行：

```powershell
.\build.bat
.\dist\unimap-web.exe -version
.\dist\unimap-cli.exe version
pwsh -File .\scripts\start.ps1
# Docker 模式：pwsh -File .\scripts\start.ps1 -Mode Docker
```

脚本以前默认 Docker，2026-09-14 起改为本机前台运行。需要原先容器启动行为时必须显式指定 Docker 模式。

## 验证范围

2026-09-17 这轮：`go build ./...` 与 `go vet ./...` 通过，`go test ./...` 全绿（`^func Test` 计 259 个，本轮新增 14 个）。实机验证用 `configs/config.clean.yaml` 启动服务，`/health` 与 `/openapi.yaml` 返回 200，`/api/v2/*` 无 Key 返回 401、带 Key 返回 200，`/skill/v1/tools` 返回 200；重写后的 `load_test.sh` 实跑 1599 请求、100% 成功。三份 YAML 均通过加载与校验。语句覆盖率总计 48.6%（`go test -cover` 在 `cmd/unimap-web` 与 `internal/error` 上报 `no such tool "covdata"`，是本地工具链问题，不影响测试结果）。热重载删除后重跑了 build/vet/test 与上述实机探测。

2026-09-14 这轮的逐项命令和结果保存在本机 `.local/maintenance/20260914/verification.json`。

本机没有 Docker CLI，容器部署未验收；跨平台发布矩阵也不等同于在各目标操作系统实际运行。真实引擎账号本轮未调用。历史证据见带日期的验收文档。2026-09-19 的可核对结果与仍未验证的部分见本文件「2026-09-19 验证范围与遗留问题」一节。
