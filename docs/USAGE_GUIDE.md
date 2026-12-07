# UniMap v2 使用指南

## 概述

UniMap v2 是 AI Agent 的网络空间资产侦察 Skill：通过各引擎官方 API 查询网络空间资产，并把结果归一化后交给 Agent。

## 快速开始

### 1. 安装

```bash
# 克隆项目
git clone https://github.com/ElaineRosa6/unimap-v2.git
cd unimap-v2

# 构建
go build -o unimap ./cmd/unimap-web
```

### 2. 配置

```bash
# 复制配置文件
cp configs/config.yaml.example configs/config.yaml

# 编辑配置文件
vim configs/config.yaml
```

### 3. 运行

```bash
# 启动服务
./unimap

# 或者直接运行
go run ./cmd/unimap-web
```

## 认证模式

七台空间搜索引擎（FOFA、Hunter、ZoomEye、Quake、Shodan、Censys、DayDayMap）都只走官方 API
Key/PAT 一条通道：Cookie/浏览器登录态通道按决议移除，写进配置也不会生效。Censys 搜索还要求
当前凭据具备 Starter 及以上档位；按 IP 查资产详情受 Free 档限制。

```yaml
engines:
  fofa:
    enabled: true
    api_key: "your_api_key"
    email: "your_email"     # 官方 fofa.info 必填；第三方兼容 API 可留空
  hunter:
    enabled: true
    api_key: "your_api_key"
```

一台引擎可以配多把 Key：`credentials` 列表里的槽位按书写顺序排在 `api_key` 之后，只有前一把出现
凭据级失败（无效、被限流、额度耗尽）才轮到它们。规则见 [API.md](API.md) 的“多凭据池”。
## API 接口

### 通用调用（CLI `call`，跑任意已注册技能）

技能表只有一份（服务端注册表），CLI 不再为每个工具各写一个子命令：

```bash
unimap-cli call self_check
unimap-cli call query_assets -args '{"query":"title=login","engines":["fofa"]}'
unimap-cli call query_company -args '{"company":"某某有限公司","dimension":"B1"}'
unimap-cli call query_assets -args '{"query":"title=login"}' --out ./snapshots
```

`--out <目录>` 写 `<目录>/snapshots/<tool>-<ts>-<rand>/{raw.json,manifest.json}`，
manifest 里是 `raw.json` 的 sha256。可用工具名见 `unimap-cli doctor` 的"已注册技能"。

### 异步与快照（MCP / REST 两条通道同样支持）

- `async: true`：`query_assets`、`query_icp`、`query_company`、`check_reachability`、
  `search_github`、`expand_entity` 立刻返回 `{task_id, state:"running"}`；亚秒级工具会
  明确报错。拿 `get_task`（MCP 工具）或 `GET /api/v2/query/tasks/{id}`（异步查询）轮询。
  默认保留 30 分钟、同时最多 200 条（跑着的不回收），可通过 `mcp.{async_timeout_seconds,task_ttl_seconds,max_tasks}` 覆盖。
- `persist: true`：服务端把技能返回值原样写成 `raw.json` + `manifest.json`，位置在
  `_meta.snapshot`。`persistence.enabled=false` 时该参数显式报错，不会悄悄写到临时目录。

### 引擎真实结局（`unimap-cli engines`）

凭据槽位只说明"配上了"，不等于"上游认"。每次真实查询的结局会写进
`<persistence.directory>/engine_status.json`，`engines` 末尾多一张表：
`LAST OK / LAST ERROR / FAILS / 上次错误原文`。没有记录时它明确写"没查过"，
而不是把空白读成"可用"。

### 主动扫描需要 `api:scan` 与 `scope`

`/api/v2/verify`、`/api/v2/reachability/check`、`/api/v2/pdtools/{subfinder,naabu,httpx,nuclei,workflow}`、主动模式（`mode=active/aggressive` 或 `verify_alive=true`）的查询，以及 Skill/MCP 的 `check_reachability`、主动 `query_assets`（含 `async: true`）与启用主动探测工具时的 `expand_entity` 均需要 `api:scan` 权限；其中 `/api/v2/pdtools/*` 还要求请求体携带非空 `scope`（对谁发流量），缺 scope 返回 `400 missing_scope`、缺权限返回 `403`。

### 搜索引擎查询

```bash
# 使用原生查询语法
curl -X POST http://localhost:8449/api/v2/query \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{
    "queries": {
      "fofa": "title=\"login\"",
      "hunter": "title=\"登录\""
    },
    "page_size": 100
  }'
```

### ICP 备案查询

需要先配置 `icp.enabled: true` 与 `icp.base_url`（指向独立的 ICP_Query 服务），否则接口返回 503、
`query_icp` 技能也不会出现在工具列表里。

```bash
# 只查网站备案（默认类型）
curl -X POST http://localhost:8449/api/v2/icp/query \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{"search": "example.com"}'

# 同一个关键词查多种类型：完整单位名、根域名、主备案号都行（字符精确匹配，简称查不到）
curl -X POST http://localhost:8449/api/v2/icp/query \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{"search": "深圳市腾讯计算机系统有限公司", "types": ["web", "app", "mapp"], "page_size": 10}'
```

返回按类型分组，每种类型自带 `total` 与 `results`；某一种类型失败时在该分组带 `error`，其它分组照常返回。
每个分组还带 `outcome`：`ok` 表示有记录，`empty_unverified` 表示上游成功返回零条——这既可能是真的没有备案，
也可能是上游限流被吞掉，不能据此断言"没有备案"；其余取值（`rate_limited`/`timeout`/`canceled`/`upstream_error`）
说明该类型本身没答上来。`page_size` 上限 40，超出会收敛并在 `page_size_note` 说明；翻页请沿用返回的 `page_size`。

### 域名可达性验证

不需要任何凭据，也不查引擎，所以不消耗额度。对应参考包 Mode 9.3–9.5：DNS 解析、HTTP(S) 可达、
页面类型与重点标签。

```bash
curl -X POST http://localhost:8449/api/v2/reachability/check \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{"domains": ["vpn.example.com", "https://admin.example.com/portal"]}'
```

返回 `{checked, counts, priority, results}`：`counts` 按分级计数（五个分级都会出现，0 也写出），
`priority` 是带重点标签或独立 IP 段的域名（按输入顺序），`results` 与输入等长且同序。裸域名先试
HTTPS、失败再试 HTTP；默认单次上限 200 个域名，每个域名 10 秒，并发 8——这三个数由配置
`reachability.max_domains` / `timeout_seconds` / `concurrency` 决定，改配置即改这里的行为，
技能描述与越限提示会跟着变成配置后的值。

拿不到的字段留空或缺席：没有 `cloud_hint` 说明 PTR 反查没认出云厂商，不代表它不在云上；
`tls_checked: false` 表示这次根本没握过手（目标是 http），此时 `tls_verified` 没有意义。证书校验失败时仍会把页面取回来，
`tls_verified: false` 与 `tls_error` 原文一起给出——两个事实一起报。

`independent_segment` 只在批内相对判定：多数域名落在同一个 /24 才构成基线，单域名探测永远不打这个标签。
判定规则与字段含义见 [API.md](API.md) 的"域名可达性验证"一节。

### 浏览器抓取（渲染后 DOM）

给"数据在登录态之后、且由前端异步渲染"的页面用（爱企查这类）。抓取交给本机浏览器，Cookie
留在浏览器的用户数据目录里；v2 不接收、也不写任何 Cookie 明文，只发一条本地进程命令。

```bash
# 1. 用一个专门的用户数据目录启动浏览器，并在里面登录目标站点（只需要做一次）
chrome.exe --user-data-dir="C:\unimap-chrome-profile"

# 2. 在配置里指向同一个目录
#    browser:
#      enabled: true
#      profile_dir: "C:\unimap-chrome-profile"

# 3. 确认能力可用（不会启动浏览器，只检查配置与路径）
unimap-cli browser status

# 4. 抓取渲染完成后的 DOM
unimap-cli browser capture --url "https://example.com/company/xxx" --out page.html
```

`profile_dir` 为空或目录不存在时抓取直接拒绝：新建一个空 profile 去请求目标站点，等于发一次
不带 Cookie 的请求，这是明令禁止的那件事。`--timeout` 可以临时覆盖 `browser.timeout`（秒）。

能力边界：一次只抓一个 URL；不能点击、不能滚动、不能等待某个元素出现——只等"加载完成 + 虚拟
时间预算（`browser.virtual_time_budget_ms`）跑完"，需要交互才出数据的页面抓不到。DOM 超过
`browser.max_output_bytes` 时报错而不是截断，截断的 HTML 解析出来是错的。

`capture` 没有 HTTP 接口，只有 CLI：它能把宿主机上任意 URL 经登录态取回来。按用途暴露的入口是
下面两个（`fetch_company_page` 技能与 `unimap-cli company page`，只接受爱企查公司详情页），
不是一个通用的 URL 取回器。

### 爱企查公司详情页

```bash
# 只接受 /company_detail_<pid>：搜索页在 headless 下必然撞上百度安全验证
unimap-cli company page --url "https://aiqicha.baidu.com/company_detail_66737550276977"
unimap-cli company page --url "https://aiqicha.baidu.com/company_detail_66737550276977" --format summary
```

它复用上面那条浏览器通道，读回页面自带的 `window.pageData.result`：企业全称、统一社会信用代码、
注册号、法定代表人、注册资本、成立日期、经营状态、注册地址、经营范围、行业四级分类、电话邮箱官网、
企业简介、疑似最终受益人、页面刷新时间。页签后面的股东、主要人员、对外投资、变更记录要点击才加载，
这个入口拿不到；返回里字段为空只说明页面没显示这一项（页面用 `-` 占位），不代表现实里没有。
详情页的这批字段是公开数据，匿名也能看到，所以 `logged_in: false` 只是说明这次渲染没带登录态。
技能名是 `fetch_company_page`，没配 `browser.enabled` 或 profile 目录不可用时它不注册。

### 爱企查搜索页（按品牌词找同系公司）

搜索页 `/s?q=<关键词>` 在 headless 下必然撞百度安全验证，所以这个入口**自己不发请求**：你用本机已登录的可见浏览器把页面抓回来，它只做解析。搜品牌词或简称比搜单位全名效果强得多——一次能带出一批同系公司，而详情页一次只回答一家。

```bash
# 1. 用你的浏览器抓搜索页（Chrome MCP：chrome_navigate 打开，chrome_get_web_content 取渲染后的内容）
#    把内容存成文件，例如 search.html

# 2. 解析并列出命中的公司
unimap-cli company search --url "https://aiqicha.baidu.com/s?q=传胜供应链" --content search.html

# 只打一行摘要
unimap-cli company search --url "https://aiqicha.baidu.com/s?q=传胜供应链" --content search.html --format summary

# 只打 subjects[] 数组：那就是 recon --list 的输入格式，可以直接接上
unimap-cli company search --url "https://aiqicha.baidu.com/s?q=传胜供应链" --content search.html --format subjects > subjects.json
unimap-cli recon --list subjects.json
```

只收名字里带公司形态（有限公司 / 股份有限公司 / 分公司 / 集团 / 事务所）的条目，品牌、项目、人物条目会被丢掉。读 `outcome` 再读名单：`ok` 表示解出了条目；`no_entries` 表示这一页没有能认出来的条目——真的没匹配、版面变了、抓早了这三种在返回值层面分不开，所以是不确定而不是没有；安全验证页以 `anti_bot` 失败，不会假装成空结果。这份名单是模糊的相关性命中，不是确认的集团：同一个关键词也会带进碰巧含这些字的不相关公司，把它当成一个主体之前要用独立证据（同一法定代表人、同一邮箱域名或真实股权关系）确认。技能名 `parse_company_search`，无依赖，始终注册。

### 企业查询（风鸟）

企业工商与风险数据走风鸟（Riskbird）的接口，只认中文企业名：先模糊搜索定主体，之后所有维度都用
同一个 `entid` 查。

```bash
# 列出可查维度（版本号、中文名、字段要点、逐维度怪癖）与尽调方案
unimap-cli company dimensions

# 用工商全称查基本信息——只有全称才可能自动定主体
unimap-cli company query --company "腾讯云计算（北京）有限责任公司" --dimension B1

# 简称命中多家时返回候选；确认后用 entid 继续，不要按简称猜
unimap-cli company query --company "腾讯" --dimension B2
unimap-cli company query --entid "757HLcSHedY" --dimension B2

# 维度也可以写中文名或上游关键词表的说法
unimap-cli company query --company "腾讯云计算（北京）有限责任公司" --dimension 股东

# 尽调：一次定主体、按顺序查完 11 个维度
unimap-cli company query --company "腾讯云计算（北京）有限责任公司" --dimension 尽调 --format summary
```

HTTP 与技能是同一份客户端：`POST /api/v2/company/query`（见 [API.md](API.md) 的"企业查询（风鸟）"），
技能名 `query_company`。没配 `fengniao.api_key`（或 `fengniao.credentials`）时技能不注册、接口返回 503。

判断"有没有风险"看 `upstream_total`，不要看记录条数：一个维度单次最多回 5 条、分页参数无效，
`upstream_total` 大于 `record_count` 时 `records_truncated` 为 `true`。`outcome` 里 `empty`
（上游答了这个维度没有记录）、`no_match`（没有一家企业匹配这个名字）和 `ambiguous`（命中多家，
必须确认）都不是故障；凭据被拒或当日额度用尽才是错误，会带 `outcome` 回到调用方。

### dork 语料与线索回填

两条工具配套使用。服务端在这条链路上只做两件事：发模板、收线索——**它不发任何搜索请求**，
不抓 `google.com/search`，也不买 SERP。执行搜索的是调用方自己的搜索能力：AI 客户端的
websearch，或你给它挂的搜索类 MCP（本机已挂 DuckDuckGo MCP）。

```bash
# 1. 取模板（给了 target 就直接渲染成可执行的查询；groups 与 channel 可省略）
curl -X POST http://localhost:8449/skill/v1/list_dorks \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{"target": "api.example.com", "groups": ["targeted"], "channel": "web"}'
```

返回 `{target, channel, groups[], total, how_to_run, caveat}`；每个分组里是若干条
`{id, channel, query, operators, note}`。按用途分成七组：`login`（登录入口）、`directory`
（目录列表）、`config`（配置文件）、`api`（API 端点）、`credentials`（暴露的凭据）、
`github_secrets`（仓库里误提交的凭据文件，走 GitHub 代码搜索通道）、`targeted`（定向查询，
见下）。`channel` 取 `web` 或 `github`。

`targeted` 是唯一一组要求把 target 填成**已经发现的具体资产**（主机名、完整 URL、证书里的
名字）的模板。用单位名或品牌词当 target 会退化成同名泛搜，把无关站点混进结果，所以这组
每条 web 模板都带引号精确串做锚点：算子被后端丢掉时，查询最多退化成"精确串 + 几个关键词"，
仍然指向同一个资产。逐条实测与写法见
[WEBSEARCH_OPERATORS.md](WEBSEARCH_OPERATORS.md)。

```bash
# 2. 把搜到的命中回填进来（入库、按 URL 去重、标注来源与时间）
curl -X POST http://localhost:8449/skill/v1/record_search_evidence \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{"hits": [{"query": "\"api.example.com\" login", "url": "https://api.example.com/login", "title": "后台", "found_at": "2026-09-19T10:00:00+08:00", "client": "codex web search"}]}'
```

`hits[]` 的字段是 `{query, url, title?, snippet?, found_at?, client?}`：`query` 与 `url` 必填
（没有 query 就没法追溯来源），`found_at` 用 RFC3339，没给或读不懂就用入库时间并回一条
warning。去重按规范化后的 URL 做（协议与主机小写、去掉默认端口与片段、丢弃 URL 里的
userinfo），同一个 URL 的多次命中各留一条 sighting，所以 `first_seen_at`、`last_seen_at`、
每条 query 与 client 都能查。线索落在 `<persistence.directory>/evidence/leads.jsonl`
（默认 `./data/results/evidence/leads.jsonl`）；没有配 `persistence.directory` 时这个工具
不注册，而不是猜一个落点。

每条线索都带 `source: ai_client_search` 与一句 caveat：**这些结果来自 AI 客户端的搜索，
服务端没有发过这次请求、拿不到原始响应，因此可能不完整、也不可复现**——它是待核实的候选，
不是事实。搜索后端不保证支持 `site:`/`inurl:`/`filetype:` 这类操作符：实测中 `intitle:` 被
静默忽略、`inurl:`/`intext:` 直接返回空集、`site:` 时好时坏，而"被拦"和"确实零结果"在返回值
层面分不开。所以**空结果是不确定，不等于"没有"**；每条模板的 `operators` 字段就是为这件事
准备的，逐条矩阵见 [WEBSEARCH_OPERATORS.md](WEBSEARCH_OPERATORS.md)。

语料是我们自己写的，没有把公开清单拷进仓库（许可未核实）。要用公开清单自己去取：
[GHDB / Exploit-DB](https://www.exploit-db.com/google-hacking-database)、
[GitDorker](https://github.com/obheda12/GitDorker)（里面的 `alldorks.txt`）。

### GitHub 搜索（代码 / 提交 / 仓库 / 用户 / issue）

`search_github` 直连 GitHub REST 搜索 API，不抓 `github.com/search` 网页，也不往请求里塞任何
浏览器 session 或 Cookie。它把上游的鉴权与限额差别如实交回来：

| channel | 端点 | 鉴权 | 配额 |
|---|---|---|---|
| `code` | `GET /search/code` | **必须**（没有 token 时返回 `auth_required`） | 10 次/分钟 |
| `commits` | `GET /search/commits` | 可匿名 | 30 次/分钟 |
| `repositories` / `users` / `issues` | 各自端点 | 可匿名 | 30 次/分钟 |

```bash
# 代码搜索（按组织 + 文件名；代码搜索必须带凭据）
curl -sS -X POST http://localhost:8449/skill/v1/search_github -H "Content-Type: application/json" -H "X-API-Key: $UNIMAP_API_KEY" -d '{"channel": "code", "query": "org:example filename:.env", "per_page": 20}'

# 搜之前先看额度：这个端点不消耗搜索配额
curl -sS -X POST http://localhost:8449/skill/v1/github_rate_limit -H "Content-Type: application/json" -H "X-API-Key: $UNIMAP_API_KEY" -d '{}'
```

上游写死的限制跟着每条结果一起返回（`limits` 字段），它们解释的是**为什么这条线索可能缺**：

- 代码搜索**只搜默认分支**：只存在于其他分支或 tag 的代码翻不到，历史版本的代码只能靠提交搜索匹配提交信息。
- 代码搜索**只索引小于 384 KB 的文件**。
- **提交搜索必须至少有一个检索词**：只由限定词组成的查询（`org:`、`filename:`、`path:`）会被上游以 422 拒绝。代码 / 仓库 / 用户 / issue 四条通道接受纯限定词查询，但空 `q` 每个通道都拒绝。
- 单次查询**最多 1000 条**：页码超过上限时本服务会收敛到最后一页并在 `message` 里说明，而不是把必然报错的请求发出去。
- **匿名调用只看得到公开资源**：那仍然是真结果，只是范围更小。

配额按 **GitHub 账号** 算：同一账号配多把 token 不会把限额变大，所以轮换的单位是换账号；限流时返回 `rate_limited` 并带上 reset 时间，**不会**报成空结果。`attempted_credentials` 记录这次试过哪些槽位（槽位 id，不是密钥）。命中你有权限查看的私库时 `items[].private` 为 `true`，内容只回给调用方，服务端不写日志、也不放进错误信息。

凭据写在 `configs/config.yaml` 的 `github.credentials` 里，`account` 用来判断换下一把有没有意义（同账号共享配额）；它是标识不是密钥，可以出现在报告里。`api_key: "${GITHUB_TOKEN}"` 这种写法在加载配置时展开环境变量，环境变量没设时这一槽位会被当成一把无效 Key（自检里显示为不可用），删掉那一行即可。

### 实体扩展工作流（种子 → 域名 → 资产）

`expand_entity`（CLI：`unimap-cli recon`）把"一个已确认的主体"扩成域名与资产。阶段固定，
每个阶段都带状态、摘要与证据（来源 / 查询 / 时间 / 结局 / 条数）：没有来源的结论不写。
它也是唯一一条可能把种子域名披露给第三方的路径，所以外部来源默认关闭、上限默认取保守值。

| 阶段 | 做什么 | 来源 |
|---|---|---|
| `input` | 归一化种子，判定哪些能查、为什么不能 | 本地 |
| `equity` | 品牌简称 → 完整企业名；`对外投资` / `股东` 两个方向走有限层数，新确认的公司加成种子 | 企业数据通道（默认关闭） |
| `icp` | 完整单位名 / 已确认的备案号 → 备案域名（分页 + 备案号递归 + 节流 + 退避） | ICP 查询服务 |
| `dns` | 根域名 → 地址；可选扩充子域并批量解析 | 系统解析器；可选的 subfinder / dnsx |
| `engines` | 根域名与单位名 → 资产（逐引擎内置的域名与 org 查询模板） | 空间引擎 |
| `external_sources` | 根域名 → 名字（crt.sh 证书透明度） | 第三方，默认关闭 |
| `correlate` | 同证书 / 同 icon / 同标题的本地关联推断 | 本地，不发请求 |

```bash
# 种子：已确认的完整单位名（走 ICP 枚举）或根域名（直接进 DNS 与引擎）
unimap-cli recon --unit-name 深圳市腾讯计算机系统有限公司
unimap-cli recon --domain qq.com --engines fofa,hunter --format summary

# 外部名单优先：把已授权来源的子公司名单直接喂进来（JSON 或 CSV）
unimap-cli recon --list ./subsidiaries.csv --list-format csv --format summary

# 股权穿透（配置里 recon.equity_enabled 与 fengniao.enabled 都打开后）：简称定主体 + 往外多走一层
unimap-cli recon --keyword 腾讯 --equity-rounds 2 --max-equity-companies 5 --format summary

# 回灌（配置里 recon.max_recursion_rounds 先开到 1 以上）：把新发现的根域名当新种子再查一轮
unimap-cli recon --domain qq.com --recursion-rounds 1 --format summary

# 不带参数就是用法说明；--format json 打完整返回体
unimap-cli recon

# 技能出口（MCP client 与 REST 同形）
curl -sS -X POST http://localhost:8449/skill/v1/expand_entity \
  -H "Content-Type: application/json" -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{"root_domains": ["qq.com"], "engines": ["daydaymap"], "include_external_sources": false}'
```

参数与语义（同样写进了工具说明，agent 自己也能读到）：

- 种子四种形态，**外部名单优先**：`subjects[]`（带 `relation` / `stake` 原值，不归一化、
  也不据此扩充授权范围）、`subject_list`（JSON/CSV 文本，列名认中英文别名）、`unit_names`、
  `root_domains`。
- `keyword` 只用于"手上只有品牌简称"：ICP 上游按字符严格匹配，简称本身查不出东西。企业数据通道
  打开时它先被解析成完整企业名（这就是分辨率唯一能落地的地方），通道关着时**必然**返回
  `needs_resolution`、一个请求都不发——这不是空结果。
- **上游限流造成的空结果一律进 `uncertain`**：ICP 的 `unverified empty`（上游 200 空列表，
  与"确实没有备案"无法区分）和 `rate_limited` 是两种不同 outcome，都被读成"备案集合未知"。
  2026-11-04 起条目是结构化的（`kind` / `count` / `sample` / `detail`）：**按 `kind` 分类，不要
  解析文案**——`budget_exhausted` / `deadline_reached` / `rate_limited` / `quota_exhausted` /
  `unverified_empty` / `auth_forbidden` / `invalid_credential` / `tool_unavailable` /
  `execution_failed` / `sampling` / `other`；列表类只内联至多 5 个样本，完整清单在配置了
  持久化目录时落盘到 `recon/artifacts/<run_id>/` 并从 `detail` 引用。运行结果另带
  `next_steps[]`：按这次结局给出的建议动作（是提示不是授权）。
- **DNS 阶段**先用系统解析器解析根域；`pdtools.subfinder.enabled` 打开时按根域枚举子域，
  `pdtools.dnsx.enabled` 打开时批量解析 subfinder 新发现的合法子域。工具缺失、执行失败、
  成功但空结果、以及没有返回地址都进 `uncertain[]`，不会被读成"没有子域"或"没有地址"。
  dnsx 只收当前根域下、过滤掉 IP / URL / 端口 / 通配符 / 域外名字之后的新主机，根域不会重复查。
- **ICP 的翻页上限与顺序不稳定都会写进 `uncertain`**：默认每个主体只翻 5 页 × 20 条；翻到上限而上游仍
  报有记录时阶段是 `partial`，差额直接写成"100 条已枚举、上游报 1691 条、剩 1591 条未知"，整次运行
  `truncated: true`。合并多页时另有一条说明：上游对同一个 `pageNum` 在不同时间会返回不同顺序，所以这份
  域名集合是**抽样**，不是稳定全集。
- **备案号递归**：ICP 阶段拿单位级基号（`mainLicence`）之后，会把服务序号 `-1` … `-N` 逐个试
  过去。上游按字符严格匹配，单位名和基号查不出同一主体名下的其它网站，只有把服务序号试过去才会
  出现——默认每个基号试 5 个变异、单次运行最多 20 次探测，上游已经返回过的号码不再重探，每次探测
  只读一个号码的一页，和翻页共用同一份 HTTP 预算与节流。停在探测上限、探到"未经验证的空列表"、
  限流或超时都会进 `uncertain[]`：**没探到的号码是未知，不是"这个号下没有网站"**。
- **股权穿透**（`equity` 阶段）默认关闭，要 `recon.equity_enabled` 与 `fengniao.enabled` 两处都
  打开才执行，因为它花的是企业数据通道的额度，而且会把企业名发给已配置的企业数据接口。它用简称
  定主体（候选唯一、或有一家与关键词一字不差才采信；命中字段不是公司名的候选先剔除；你给的完整
  单位名只认一字不差的名字），再顺着 `对外投资`（B4）与 `股东`（B2）两个方向走有限层数，每条边
  带层级、母/子、关系原值、持股比例原值（`51%`、`>51%` 照抄，不用来推断控制关系）与维度号，新
  确认的公司加成种子继续走后面的阶段。定不下主体时种子保持 `needs_resolution`、不进备案枚举，
  候选名字列进 `uncertain[]`——**这不是"这家公司没有备案"**；猜主体是把别人家的备案算到这家头上
  最快的方式，所以这一步宁可不做。三处"知道还有没拿到的部分"会把运行标成 `truncated: true`：
  一个维度单次最多回 5 条（列表被截断，这棵树只是抽样）、上游行里认不出公司名字段（按行内真实
  字段名报出来，不当成"没有这家公司"）、公司数到上限（行照记成关系，只是不再进树）。股东行里的
  自然人（按名字形态判断，上游没有类型字段）只记关系、不查询。
- **引擎阶段按两类对象发查询**：根域名与单位名。股权阶段新发现的子公司常常只有单位名没有域名，
  只查域名的话它们一条引擎查询都发不出去。org 语法每台引擎一个模板（`fofa org=`、
  `hunter ip.org=`、`quake org:`、`zoomeye organization=`、`shodan org:`），DayDayMap 没有 org
  类字段、Censys 只有 AS 名（那是网络运营商而不是资产归属方），这两台自动跳过。**只对已确认的
  主体查 org**：品牌简称不上引擎，上游是字符精确匹配，拿简称去查正是高误报的那一类。org 查询的
  产出率没有实测过。
- **回灌**（`recursion_rounds`，配置 `recon.max_recursion_rounds`，默认 0 = 关闭）：每一轮把上一轮
  资产里新出现的根域名当成新种子再查一轮。每轮只查新域名，不重查已经查过的；各轮共用同一份引擎
  查询、HTTP 与资产预算，所以多轮是扩面而不是抬上限。回灌进来的种子在 `subjects[]` 里带
  `source: engine_feedback`。产出有限：引擎返回的主机名大多归回已经查过的根域，真正的新域名主要
  来自跨根的证书/org 命中。只从 `Host` / `URL` 取根域，IP 不参与回灌（`203.0.113.10` 归一之后是
  `113.10`，那是个假根域）；取消、期限到了或搜索配额用完就停下，剩下的轮次不再开。
- `include_external_sources` 要**两把开关同时打开**才生效（配置里
  `recon.external_sources.crt_sh.enabled` + 这次运行显式选择）。打开意味着把种子域名披露给
  第三方接口，请求本身不带任何登录态。
- 上限参数**可升可降，但都夹在部署的配置值上**：`max_subjects`、`max_root_domains`、
  `max_engine_searches`、`max_assets`、`max_http_requests`、`max_dns_lookups`、`deadline_seconds`、
  `max_icp_licence_variants`、`max_icp_licence_probes`、`max_equity_companies`（含种子本身：
  它同时限制"往树里加新种子"和"查哪些公司的两个方向"）、`recursion_rounds`。配置里没写这一项时，
  内置默认值就是天花板，所以想让某次运行跑得更大，先把配置值抬起来——单次请求越不过配置。默认值见
  `recon.DefaultLimits()`（1 个主体 / 5×20 条备案 / 20 个根域名 / 20 次引擎查询 / 100 次 HTTP /
  1000 次 DNS / 2000 条资产 / 0 轮回灌 / 每个基号 5 个服务序号 / 20 次备案号探测 / 1 层股权、
  树内最多 5 家公司 / 600 秒）。达到任何一项就是 `truncated: true` + 部分结果，不会写成"跑完了"。
  DNS 预算按**逻辑主机名**计 1 次：系统解析器每解析一个根域计 1 次，dnsx 按批内每个主机计 1 次；
  recon 显式传 `-retry 1`，避免一次记账对应多次 DNS 报文。
- 三个参数另有**独立的部署硬上限**，可以在配置值与硬上限之间往上调：`max_icp_pages`（翻页深度）、
  `icp_rounds`（扫描轮数）、`equity_rounds`（股权穿透层数，默认 1 层，"孙公司"要 2 层）。三者的
  默认值只取了一小段（实测一个单位名报 1691 条 / 85 页），所以留一个显式加深的口子；三者都夹在
  配置值与部署硬上限之间（`icp_pages_hard_max` / `icp_rounds_max` / `equity_rounds_max`），
  调深不调快：节流、HTTP 预算、候选上限与运行期限照旧约束。
- `relations[]` 是**推断不是事实**：`same_certificate` 0.5 / `same_icon_hash` 0.35 /
  `same_title_across_hosts` 0.3，每条都带 caveat。它用来排优先级、生成待核实线索，
  不构成"属于同一主体"的证据，也不扩充测试授权。
- 运行记录追加到 `<persistence.directory>/recon/runs.jsonl`（默认
  `./data/results/recon/runs.jsonl`）：这是审计材料，第一版**不做断点续跑**。

一次真实小规模运行（2026-09-20，`--domain qq.com`，引擎 censys + daydaymap）的要点：

```
run_id=recon-20260919T171118Z subjects=1 root_domains=1 assets=21 dedupe_rate=0.00 truncated=false
  icp               skipped   ICP query is not enabled in this deployment
  dns               completed 1 of 1 domain(s) resolved
  engines           partial   1 search(es) answered, 1 failed
    - engine_search daydaymap outcome=succeeded count=20
    - engine_search censys    outcome=failed    count=0
  uncertain: engines: censys 403 档位限制（requires an organization ID）
             —— 文案写明"这不是空结果集，那个查询根本没发出去"
```

ICP 启用后（2026-09-20，本机 `configs/config.yaml` 指向自建 ICP_Query 服务）的实测：

```
run_id=recon-20260919T175735Z subjects=1 root_domains=5 assets=31 dedupe_rate=0.03 relations=11 truncated=true
  icp               partial   88 root domain(s) from 1 subject(s)     # 单次只翻 5 页 × 20 条，上游 total=1691
  dns               partial   2 of 5 domain(s) resolved
  engines           partial   5 search(es) answered, 5 failed          # daydaymap 成功、censys 403 档位限制
  uncertain: icp: ... stopped at the page cap of 5 page(s) of 20: 100 record(s) were enumerated,
             1691 the upstream reports, so the remaining 1591 are unknown rather than absent
  uncertain: icp: 5 ICP page(s) were merged and deduped: the upstream returns a different ordering
             for the same pageNum at different times, so this domain set is a sample of the filings

# 域名字典式：可解析的真实域名逐个当种子（上限是每运行 1 个主体，所以一次一个域名）
tencent.cn       assets=16 relations=10  dns completed
weixin.com       assets=16 relations=0   dns completed
wetest.org       assets=4  relations=2   dns completed
wechatlegal.net  assets=10 relations=9   dns completed
gtimg.com        assets=16 relations=0   dns failed（本机解析器 no such host，引擎仍返回主机）
```

同一条命令在不能出网的沙箱里跑过一次：两次上游都是超时，结果同样只落在 `uncertain` 里，
没有被当成"没有资产"。**上游失败与限流都不是"确实没有"**，这条约定在这条链路上有现场证据。

### 子域名发现

```bash
curl -X POST http://localhost:8449/api/v2/pdtools/subfinder \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{
    "scope": ["example.com"],
    "domain": "example.com",
    "all_sources": true
  }'
```

### 端口扫描

```bash
curl -X POST http://localhost:8449/api/v2/pdtools/naabu \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{
    "scope": ["example.com"],
    "target": "example.com",
    "top_ports": 1000,
    "rate": 1000
  }'
```

### HTTP 探测

```bash
curl -X POST http://localhost:8449/api/v2/pdtools/httpx \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{
    "scope": ["example.com", "test.com"],
    "targets": ["example.com", "test.com"],
    "title": true,
    "status_code": true,
    "tech_detect": true
  }'
```

### 漏洞扫描

```bash
curl -X POST http://localhost:8449/api/v2/pdtools/nuclei \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{
    "scope": ["example.com"],
    "targets": ["https://example.com"],
    "severity": "critical,high"
  }'
```

### 自动化工作流

```bash
curl -X POST http://localhost:8449/api/v2/pdtools/workflow \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{
    "scope": ["example.com"],
    "target": "example.com",
    "mode": "active",
    "scenario": "pentest"
  }'
```

## 搜索引擎查询语法

### FOFA

```
# 基础查询
title="login"
ip="1.2.3.4"
port="80"

# 组合查询
title="login" && country="CN"
ip="1.2.3.4" && port="443"
```

### Hunter

```
# 基础查询
title="登录"
ip.ip="1.2.3.4"
port=80

# 组合查询
title="登录" && country.code="CN"
ip.ip="1.2.3.4" && port=443
```

### ZoomEye

```
# 基础查询
app:"nginx"
ip:"1.2.3.4"
port:80

# 组合查询
app:"nginx" && country:CN
ip:"1.2.3.4" && port:443
```

### Quake

```
# 基础查询
service:"HTTP"
ip:"1.2.3.4"
port:80

# 组合查询
service:"HTTP" && country:"CN"
ip:"1.2.3.4" && port:443
```

### Shodan

```
# 基础查询
http.title:"Example"
port:443

# 组合查询
product:nginx country:JP port:443
net:203.0.113.0/24 port:443 after:2026-01-01
```

### Censys

```
# 基础查询
host.ip = 8.8.8.8

# 组合查询
host.services: (protocol = "SSH" and not port = 22)
host.services: (protocol = "HTTP" and port = 443) and host.location.country_code = "US"
```

### DayDayMap

```
# 基础查询
web.title="后台登录"

# 组合查询
ip.country="中国" && web.server="Nginx"
(web.server="Apache" || web.server="Nginx") && ip.tag!="CDN" && ip.port>="80" && ip.port<="1024"
```

## ProjectDiscovery 工具

### 子域名发现 (subfinder)

```bash
# 基础用法
subfinder -d example.com

# 使用所有数据源
subfinder -d example.com -all

# 递归发现
subfinder -d example.com -recursive
```

### 端口扫描 (naabu)

```bash
# 扫描 Top 100 端口
naabu -host example.com -top-ports 100

# 扫描指定端口
naabu -host example.com -p 80,443,8080

# SYN 扫描（需要 root）
sudo naabu -host example.com -s syn
```

### HTTP 探测 (httpx)

```bash
# 基础探测
echo "example.com" | httpx

# 获取标题和状态码
echo "example.com" | httpx -title -status-code

# 技术栈识别
echo "example.com" | httpx -tech-detect
```

### 漏洞扫描 (nuclei)

```bash
# 更新模板
nuclei -ut

# 扫描目标
nuclei -u https://example.com

# 使用特定严重级别
nuclei -u https://example.com -severity critical,high
```

## 工作流场景

### SRC 安全应急响应中心

```json
{
  "target": "example.com",
  "mode": "active",
  "scenario": "src"
}
```

### 红队行动

```json
{
  "target": "example.com",
  "mode": "stealth",
  "scenario": "redteam"
}
```

### 渗透测试

```json
{
  "target": "example.com",
  "mode": "active",
  "scenario": "pentest"
}
```

### Bug Bounty

```json
{
  "target": "example.com",
  "mode": "aggressive",
  "scenario": "bugbounty"
}
```

## 常见问题

### Q: 凭据怎么保存？

A: 通过 `POST /api/v2/auth/{engine}/apikey` 写入的 Key 使用 AES-256-GCM 加密保存到
`web.auth.credential_store` 指定的文件，并原子热替换对应引擎适配器；配置文件里的 Key 保持明文，
改配置需重启生效。

### Q: 支持哪些搜索引擎？

A: 目前支持 FOFA、Hunter、ZoomEye、Quake、Shodan、Censys、DayDayMap 七台，都只支持官方
API Key/PAT。Censys 的搜索端点要求 Starter 及以上档位，Free 档只能按 IP 查资产详情。

### Q: 如何配置代理？

A:

```yaml
proxy:
  enabled: true
  http: "http://127.0.0.1:7890"
  socks5: "socks5://127.0.0.1:7891"
```
## 更多文档

- [架构设计](ARCHITECTURE.md)
- [API 与 Skill/MCP 参考](API.md)
- [历史归档索引](archive/README.md)（含早期 [PDTools 集成方案](archive/PDTOOLS_INTEGRATION_PLAN.md) 等历史资料）
