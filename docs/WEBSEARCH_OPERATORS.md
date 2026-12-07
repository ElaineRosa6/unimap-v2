# websearch 通道的算子支持与定向查询写法

记录日期：2026-09-20（Asia/Shanghai）。本文回答一个问题：**调用方的搜索能力支持哪些
语法，怎么查才有意义**。它不描述本服务的执行——服务端永远不发搜索请求。

## 边界

- 本服务不抓 `google.com/search`、不抓 `github.com/search` 网页、不买 SERP、不使用合成 UA
  或代理轮换去绕搜索引擎。搜索只发生在调用方（AI 客户端自带的 websearch，或调用方自己
  装的搜索类 MCP）。
- 服务端能给的只有"查什么"（`internal/dork` 的语料）与"命中怎么回填"
  （`record_search_evidence`）。
- 因此本文的每一条结论都是**某个具体通道上的实测**，不是对所有搜索引擎的保证。

## 本机默认通道：DuckDuckGo MCP

本机给 Codex 挂的搜索通道是 `duckduckgo-mcp-server`（`~/.codex/config.toml` 的
`mcp_servers.ddg_search`），实现方式是向 `https://html.duckduckgo.com/html` 发 POST，
带浏览器 UA 与 `Accept-Language`，**不带 Cookie、不带登录态**（这个通道本来就没有登录态）。

该 server 的 `_is_search_block()` 把三种情况都判成"被拦"：HTTP 202、403、以及 200 但响应体
为空。三种情况对外都渲染成同一句 `No results were found ... could be due to DuckDuckGo's
bot detection or the query returned no matches`。**所以在这条通道上，"被拦"与"确实零结果"
在返回值层面分不开**——这条限制直接决定了本项目的取证口径（见下）。

它还有一个可选的 Chrome TLS 指纹伪装后端（`curl_cffi`），本机**未安装**，因此下面所有
"空结果"都发生在没有指纹伪装的前提下。

## 实测矩阵（2026-09-20，本机通道）

判定标准：结果 URL / 标题是否真的服从算子约束；只看"返回了几条"不算通过。

| 算子 / 写法 | 实测结论 | 证据 |
|---|---|---|
| 纯关键词 | **稳定可用** | 7 次查询 7 次返回结果 |
| 单条 `"引号短语"` | **稳定可用**，且约束被遵守 | `"nginx.org" login` 返回 4 条，全部围绕该主机名 |
| `site:` | **抖动**：同一查询时好时坏 | 10 条探针里只成功 2 次。成功的那次 `login site:nginx.org` 返回 4 条且全部来自 `*.nginx.org`，同一查询复跑即变成空结果 |
| `-site:` | 疑似可用（样本太少） | `autoindex nginx -site:github.com` 4 条里没有 github.com |
| `intitle:` | **被静默忽略** | `intitle:zzzzqqq nginx` 返回 3 条泛结果，标题里没有 `zzzzqqq`；`intitle:autoindex nginx` 返回的标题里也没有 `autoindex` |
| `filetype:pdf` | **被遵守** | `filetype:pdf autoindex nginx` 4 条结果全部是 `.pdf` |
| `filetype:env` / `.bak` / `.log` / `.yml` / `.json` / `.txt` | **整个查询被判废** | `filetype:env nginx configuration` 空结果。DuckDuckGo 官方语法页列出的支持集合只有 pdf、doc(x)、xls(x)、ppt(x)、html |
| `inurl:` | **不可用** | `nginx inurl:autoindex`、`nginx inurl:zzzzqqq`、`iana inurl:domains` 三次全是空结果 |
| `intext:` | **不可用** | `nginx intext:autoindex` 空结果；官方语法页里根本没有这个算子 |
| 两条以上引号短语 | 未定论 | `"nginx.org" "Index of /"` 空结果，与"确实没有"无法区分 |

原始探针共 28 次，覆盖上表每一行；控制组（纯关键词）在探针序列中间穿插执行，每次都能
返回结果，所以上表的失败不是"通道整体被限流"造成的。

## 口径：空结果按"不确定"处理

把上面的矩阵合成一条可执行的规则：

1. 查询里出现 `site:` / `-site:` / `inurl:` / `intitle:` / `intext:` / `filetype:` 时，
   **空结果不能读成"没有这个东西"**。它可能是算子不被支持、被静默忽略、或整条查询被拦。
2. 只有"纯关键词 / 单条引号短语"的查询，空结果才具备接近"确实没有"的强度——但即使这样，
   也只能说明该通道的索引里没有，不能说明目标不存在。
3. 拿不到结果时，**换写法重试**比"再搜一次同样的查询"有用：把算子换成引号精确串。

这条口径与 `internal/recon` 的 ICP 阶段是同一个约定：上游不可用导致的空结果一律进
`uncertain`，不写成"确实没有备案"。

## 定向查询怎么下

### 不要用泛词

`weixin`、单位全名、品牌简称这类**泛词**查出来的东西没有指向性：一个字符串同时是域名、
产品名和公众号名，结果里混着同名无关站点与被索引的聚合页，无法判断哪一条与目标有关。
本服务不在语料里预置这类查询，也不建议调用方用单位名当 target。

### 用已经发现的具体资产

定向查询的输入必须是**上一阶段已经确认过的东西**：某个具体主机名、某条完整 URL、证书里的
名字、某个内部路径。写法只有三种，都来自上面的矩阵：

1. **引号精确串 + 关键词**（最稳，任何后端都能跑）：
   `"{asset}" login`、`"{asset}" 登录`、`"{asset}" api`
2. **引号精确串 + 受支持的 filetype**：
   `"{asset}" filetype:pdf`
3. **引号精确串 + 站点约束**（`site:` 被后端丢掉时仍然成立）：
   `"{asset}" login site:{host}`

这三条就是 `internal/dork` 里 `targeted` 分组的全部形态，有测试强制"每条 web 模板都必须
含引号精确串"——理由是把算子丢掉的风险转成"退化成精确串 + 关键词"，而不是"退化成泛搜"。

### 一条查询的生命周期

1. 从上一阶段（ICP 备案、DNS、测绘引擎）拿到具体资产，不要从单位名开始。
2. 用 `list_dorks` 取 `targeted` 分组，`target` 填那个资产（主机名用裸主机，URL 用完整串）。
3. 用调用方自己的搜索能力逐条执行，注意 `operators` 字段声明了每条查询依赖什么。
4. 命中通过 `record_search_evidence` 回填：带上查询语句与时间。
5. 空结果按"不确定"回填，不要写成"已排除"。

## 跨后端差异

不同 AI 客户端与搜索 MCP 的后端不一样，同一句查询的表现也会不一样。已核实的官方口径：

- **DuckDuckGo 官方语法页**（`duckduckgo.com/duckduckgo-help-pages/results/syntax/`）列出：
  `"短语"`、`~"短语"`、`-词`、`+词`、`filetype:`（仅限 pdf/doc(x)/xls(x)/ppt(x)/html）、
  `site:`、`-site:`、`intitle:`、`inurl:`。该页自己注明**部分高级语法并非在所有查询上都
  正常工作**。
- **Google 官方帮助页**（`support.google.com/websearch/answer/2466433`）现在只保证
  `"短语"`、`site:`、`-词`、`filetype:`、`before:` / `after:`。`inurl:` / `intitle:` /
  `intext:` 已不在官方文档里。

也就是说，本语料里依赖 `inurl:` / `intitle:` / `intext:` 的模板，在**两个主流后端上都不
被承诺支持**。它们保留下来是因为在确实支持这些算子的后端上仍然更精确，但调用方必须知道
这些模板的空结果不可信——`list_dorks` 的 `operators` 字段与 `caveat` 就是为这件事准备的。

## 未验证

- 其他通道没有实测：Claude Code 的 `WebSearch`、其他搜索类 MCP、以及任何带登录态的搜索
  接口，它们的算子支持度只能各自按本文的方法重跑一遍（控制组 + 算子组交替执行）。
- `-site:` 只有一次样本，是否稳定未定论。
- 装上 `curl_cffi`（Chrome TLS 指纹伪装）之后矩阵会不会变，没有测过。
- 本机通道是否对查询频率有限制，没有测过：本次 28 次探针没有触发整体限流，但不足以说明
  高频下的行为。
