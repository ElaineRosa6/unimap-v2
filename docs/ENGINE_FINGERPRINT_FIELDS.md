# 七台测绘引擎的指纹字段：返回、查询与格式的三张不对齐的表

记录日期：2026-10-13；正文 / Banner 2026-10-26 更新（Asia/Shanghai）。本文回答一个问题：**"按指纹找相同资产"这条
能力，在七台引擎上各自成立到什么程度**。它是 `WEBSEARCH_OPERATORS.md` 的同类文档——
记录某个通道的实测行为，而不是描述设计意图。

## 边界

- 本文只谈**空间测绘引擎**（FOFA / Hunter / Quake / ZoomEye / Shodan / Censys /
  DayDayMap），不涉及 websearch 通道（那份在 `WEBSEARCH_OPERATORS.md`）与 GitHub 代码
  搜索。
- 所有结论都落到代码上：某个字段是否被请求、是否被解析、是否进了 `asset.Extra`。
  "上游有这个字段"不等于"本服务拿得到"——本文记录的正是这段差距。
- 验证方式是**用各引擎自己的字段名构造报文喂给适配器**，不是读文档。字段名取自
  `Capabilities().SupportedFields` 与已抓包的 fixture（`quake_search_test.go` 等）。

## 核心结论：三张表互不对齐

一台引擎要支撑"按指纹扩面"，需要同时满足三件事：

1. **查询侧**：能力表声明了这个字段可以当筛选条件（否则 AI 不知道能这么查）；
2. **返回侧**：适配器把上游发来的指纹解析进 `asset.Extra`（否则拿不到指纹值）；
3. **格式侧**：这个指纹的表示方式与别的引擎可比（否则跨引擎的相同资产判不出来）。

七台引擎在这三张表上的实际状态（2026-10-13 第二轮复核，接收端已修）：

| 引擎 | 查询侧有指纹字段 | 返回侧进了 Extra | 格式 |
|---|---|---|---|
| FOFA | ✅ `icon_hash`、`cert` | ✅ 全量档请求并写入 Extra；降档后两列不存在 | mmh3 整数 / 字符串 |
| Hunter | ✅ `cert`（无图标字段） | ✅ `cert` 进 Extra | 字符串 |
| Quake | ⚠️ `cert` 在能力表，`favicon_hash` 不在 | ✅ `favicon_hash` 与 `cert` 都落到 Extra | mmh3 有符号整数 / `cert` 未核实 |
| ZoomEye | ✅ `iconhash`、`ssl.cert.fingerprint` | ✅ 两个都进 Extra（`ssl.cert.fingerprint` 提升成扁平 `cert`） | mmh3（2026-11-04 文档依据，未实测） |
| Shodan | ✅ `http.favicon.hash`、`ssl.cert.fingerprint` | ✅ 两个都进 Extra（分别提升成 `favicon` / `cert`） | mmh3（2026-11-04 文档依据，未实测） |
| Censys | ⚠️ 只声明了证书 `subject.common_name` | ✅ `fingerprint_sha256` 提升成扁平 `cert` | sha256 |
| DayDayMap | ✅ `cert`、`web.icon` | ✅ `cert` + `icon_md5` 扁平写入，上游新加的键也扁平并进来 | MD5 十六进制 |

**七台的返回侧现在都通了。** 修完之后，"能查不能返"这类差距在代码层面已经闭合；剩下
没闭合的是格式侧（见下）与"上游到底发不发"的取证（见下一节的保留意见）。

**上表两列的证据强度不同，需要分开读。** "查询侧"一列来自 `Capabilities().SupportedFields`，
是本服务自己声明的，可靠。"返回侧"一列证明的是**v2 现在收得到**：报文是构造的，证明的是
"上游真发了就能进 `Extra`"。至于上游到底发不发，只有四台有证据——FOFA（v1 的
`fofaFieldSets` 全量档实测能返回 `cert`+`icon_hash`）、Quake（`favicon_hash` 有抓包 fixture
钉住）、DayDayMap（`cert`+`icon_md5` 有结构体与 Extra 写入）；Hunter / ZoomEye / Shodan /
Censys 四台**仍然没有真实报文证明上游会在搜索响应里带指纹**，v1 那边也没有。修好接收端
不等于数据已经在流——这条待办继续开着。

**2026-10-13 复核过一次，改动两处。** 用构造报文把七台重跑了一遍（每台的报文带它自己的
字段名），实测的 Extra 键如下：

| 引擎 | 构造报文里带了什么 | Extra 实际剩下 |
|---|---|---|
| FOFA | `icon_hash` / `cert` 各一列 | 只有 `city`/`country`/`region` 三键，多给的列被按 `fofaFields` 列序吃掉 |
| Hunter | `cert` / `icon_hash` | 九个键，两个指纹都不在 |
| Quake | `favicon_hash` / `cert` | **两个都在**（`favicon_hash=-1234`、`cert=quakecert`） |
| ZoomEye | `ssl.cert` / `iconhash` | 六个键，两个都被闭结构体丢掉 |
| Shodan | `http.favicon.hash` / `ssl.cert` | 十个键，两个都被丢掉 |
| Censys | `tls.certificates.leaf.fingerprint_sha256` | 只有嵌套的 `censys_service`（`tls` 还是指针），`correlationFingerprints` 明确拒绝嵌套值 |
| DayDayMap | `cert` / `icon_md5` / 一个未声明字段 | `cert` 与 `icon_md5` 扁平写入，未声明字段进 `unknown` |

两处修正：**Quake 的证书指纹本来就能到关联阶段**（`cert` 键名命中 `correlationFingerprints`
的关键词，之前写成"上游未返回"是错的，那只是当时的探针报文里没带 `cert`）；**FOFA 比原先
写的更死一层**——`parseResults` 的 `Extra` 是写死的三键，就算把 `icon_hash` 加进
`fofaFields`，值也不会自己进 `Extra`，要显式写一行。

**同日第二轮：接收端已按上表修完，再跑一遍同样的构造报文。** 这次每台的 Extra 里都有
指纹了（同样的报文，同样的探针，只是适配器换了）：

| 引擎 | 修好后 Extra 里出现的指纹键 | 怎么到的 |
|---|---|---|
| FOFA | `icon_hash`、`cert` | 全量档请求这两列，`parseResults` 显式写入；撞权限错降档后两键不存在（不是空值） |
| Hunter | `cert` | `UnmarshalJSON` + `rawUnknown` 收未声明的键 |
| Quake | `favicon_hash`、`cert` | 本来就在（本轮未改） |
| ZoomEye | `iconhash`、`cert` | `iconhash` 原样收；`ssl.cert.fingerprint` 提升成扁平 `cert` |
| Shodan | `favicon`、`cert` | `http.favicon.hash` 与 `ssl.cert.fingerprint` 分别提升 |
| Censys | `cert` | `tls.certificates.leaf.fingerprint_sha256` 提升成扁平 `cert`；未声明的服务级键同时扁平并进来 |
| DayDayMap | `icon_md5`、`cert` | 本来就在；未声明的键现在扁平并进来，原来只埋在嵌套 `unknown` 里 |

"提升"是必要的，不是装饰：`correlationFingerprints` 明确拒绝嵌套值（见下），所以
`ssl.cert.fingerprint` 这种藏在两层下面的值，不提出来照样等于没发。

## 这对"找相同资产"意味着什么

`internal/recon/correlate.go` 的三种关联推断读 `recon.Asset` 的三个字段，而这三个字段
由 `internal/runtime/recon.go:194` 的 `correlationFingerprints()` 从 `asset.Extra` 里按键名
关键词提取（键名含 `icon`/`favicon` 归图标，含 `cert`/`fingerprint` 归证书，且值必须是
扁平标量——嵌套 map 明确拒绝）。

按上表逐台走一遍这条链路（修好接收端之后）：

| 引擎 | 图标指纹能到关联阶段 | 证书指纹能到关联阶段 |
|---|---|---|
| FOFA | ✅ `icon_hash`（仅全量档；降档后没有这一列） | ✅ `cert`（同上） |
| Hunter | —（无图标字段） | ✅ `cert` |
| Quake | ✅ `favicon_hash` | ✅ `cert` |
| ZoomEye | ✅ `iconhash` | ✅ `cert` |
| Shodan | ✅ `favicon` | ✅ `cert` |
| Censys | —（无图标字段） | ✅ `cert` |
| DayDayMap | ✅ `icon_md5` | ✅ `cert` |

所以 `same_certificate` 现在在除 Hunter 之外的所有引擎上都可能触发（Hunter 没有图标字段，
证书有），`same_icon_hash` 在六台上可能触发。**但两者都仍然只在单引擎内有效**——跨引擎
判不出来，原因见下一节，那是格式问题，不是传输问题。

`same_title_across_hosts` 依然是唯一在所有引擎上都能触发的一路——而它恰好是置信度最低的
一路（0.3）。

这不是"功能没做"：`correlate.go` 的逻辑、置信度分档、caveat 文案都是完整的，能力表
（`engine/precision.go`）还把 `icon_hash`/`cert` 列为**高精度字段**，FOFA 的语法备注写着
"icon_hash= 找同款图标"。**服务端告诉 AI 这是最可信的字段，现在也真的把它返回了。**

## 格式不一致：比"没传上来"更深的一层

即使把七台的传输都修好，`recon.Asset.Icon` 是单个字符串、`Correlate` 用字符串相等比对，
而各引擎的图标指纹至少有两种互不相通的表示：

- **mmh3 有符号整数**（FOFA `icon_hash`、Quake `favicon_hash`，实测值形如 `-1234`）；
- **MD5 十六进制**（DayDayMap `icon_md5`，实测值形如 `iconmd5xyz`）；
- ZoomEye `iconhash` 与 Shodan `http.favicon.hash`：**2026-11-04 按公开资料核实，与上面第一族
  同算法——mmh3 对 base64 编码后的 favicon 内容取有符号 32 位整数**。Shodan 有官方博客
  （[deep dive: http.favicon](https://blog.shodan.io/deep-dive-http-favicon)）与社区资料
  （[Andrea Fortuna, 2025-04-29](https://andreafortuna.org/2025/04/29/digital-breadcrumbs-tracking-threat-actors-through-favicon-hashes)、
  [FavHash](https://github.com/giriaryan694-a11y/FavHash)）一致；ZoomEye 没有官方文档页钉住，
  依据是社区资料与工具链惯例，置信度低一档。**这是文档依据不是实测**——两台当前都没有可用
  Key，真实报文到位后把这条升级成"实测"。

证书侧同样不统一：FOFA/Hunter/Quake/DayDayMap 的 `cert` 是什么形状未核实，Censys 明确是
`fingerprint_sha256`，ZoomEye/Shodan 是 `ssl.cert.fingerprint`。

**结论：跨引擎的相同图标/相同证书，即使都拿到了值也不会被判为相同。** 关联推断在今天
的模型下只在单引擎内有效，而"找相同资产"最有价值的场景恰恰是跨引擎（一台引擎没收录的
资产，另一台有）。

## body 与 Banner：接收端已于 2026-10-26 接通

七台引擎现在都会把上游返回的正文片段写进 `asset.Extra["body"]`，把服务指纹写进
`model.Asset.Banner`。正文和 Banner 都统一按 UTF-8 安全截断到 **4096 字节**；空值不写
`Extra["body"]`，也不造一个空 Banner。字段来源如下：

| 引擎 | 正文来源 | Banner 来源 |
|---|---|---|
| FOFA | `body` 列（需要正文权限，见下） | `header` 列 |
| Hunter | `web_body` > `body` > `web.body` | `banner` |
| Quake | `service.http.body` > `service.response` > `response` | `service.banner` |
| ZoomEye | `portinfo.http.body` > `portinfo.body` | `banner` 或 `portinfo.banner` |
| Shodan | `http.html` | `data` |
| Censys | 首个端点的 `http.body` | 由 `http.protocol` / `status_code` / `status_reason` / headers 组装 |
| DayDayMap | `body` > `web_body` > `web.body` | `banner` |

这改变的是**接收端能力**：上游发了就能收、能截断、能随资产返回。它与指纹一样受证据边界限制——
Hunter / ZoomEye / Shodan / Censys 仍没有真实搜索响应证明上游会下发这些字段，构造报文只能
证明适配器不丢。不能用测试 fixture 代替真实报文。

`query_assets` 与 `expand_entity` 的对外形状不同，调用方不要混读：

- 通用 `query_assets` / `model.UnifiedAsset`：正文在 `extra.body`，Banner 在 `body_snippet`
  （处理后资产的 `BodySnippet` 再由执行层映射成 `model.Asset.Banner`）。
- `expand_entity`：资产顶层新增 `body` 与 `banner`，直接从 `extra.body` 和 `body_snippet` 映射，
  空值按 `omitempty` 省略。两个字段都最多 4096 字节，不是完整网页归档。
- 合并同一资产时只补空值：先到来源的非空正文 / Banner 不会被后到来源覆盖；先到的是空字符串或
  `nil` 时，后到的非空值会补上。

## 逐台细节与修复成本

`internal/engine/extra.go` 的 `rawUnknown` 与 `mergeExtra` 是共同的底座，2026-10-13 那一轮
从 v1 移植。v1 在 `<unimap-v1>` 的 `internal/adapter/*.go`，判据沿用本项目
既有的那条：「unimap 第一版是对的，对照 unimap 核就行」。

**v1 的统一防线是 `UnmarshalJSON` + `rawUnknown` + `applyExtras`**：每台引擎的 item 结构体
把上游发来但自己没声明的键全收进 `Extra`，再原样并进资产。所以 v1 不需要为每个字段维护白名单，
上游发什么就有什么。Hunter / ZoomEye / Shodan / DayDayMap 四台在 v1 里都是这个形状
（`applyExtras(asset, it.Extra)`），Quake 是三层各收各的。

七台的接收端已全部按这个形状落地（下表"现状"列是 2026-10-13 修完之后）：

| 引擎 | 差在哪（修之前） | 怎么修的 | 现状 |
|---|---|---|---|
| Hunter | `hunter.go` 的 Extra 是手写白名单，`cert` 没进去 | `hunterRecord` 加 `Extra` + `UnmarshalJSON`，九键白名单与 `Extra` 合并 | ✅ |
| ZoomEye | `zoomEyeV2Item` 是闭结构体，`ssl.cert.fingerprint` / `iconhash` 被静默丢弃 | 同上；另把 `ssl.cert.fingerprint` 提升成扁平 `cert` | ✅ |
| Shodan | 同上，`http.favicon` / `ssl.cert` 未声明 | 匿名 match 结构提名为 `shodanMatch`（匿名结构挂不了 `UnmarshalJSON`），再加 `Extra`；`ssl` 在结构体里用 `json.RawMessage` 保留原结构，落进 Extra 前解成 map（与 ZoomEye 同形态），两个指纹分别提升 | ✅ |
| DayDayMap | `cert`/`icon_md5` 有，但上游加字段仍会丢，未声明的键只埋进嵌套 `unknown` | `mergeFlatUnknown` 把未声明的键解码后扁平并进 Extra，嵌套那份保留作留痕 | ✅ |
| Censys | `fingerprint_sha256` 已解析但埋进嵌套 map | 同上（服务级）；另把 `tls.certificates.leaf.fingerprint_sha256` 提升成扁平 `cert` | ✅ |
| FOFA | 请求列表不含 `icon_hash`/`cert`，且 `parseResults` 的 Extra 是写死三键 | **权限降级阶梯**（见下），并在 `parseResults` 里显式写入两个指纹列 | ✅ |
| Quake | 返回了 `favicon_hash` 但能力表没声明它可查 | 本轮未动 | ⚠️ 仍待核实上游收不收这个筛选条件 |

**FOFA 不能只加字段，这是七台里唯一一个"看起来便宜其实不便宜"的。** FOFA 按请求的字段列表
返回列，而 `icon_hash` 需要额外权限（错误码 820001）。v1 因此维护了四档字段集：全量（含
`cert` + `icon_hash`）→ 无 `icon_hash` 的全量 → 实测可用的 14 字段 → 权限不足时的 6 字段基础集，
每撞一次「没有权限 / 820001」就降档重试。直接把 `icon_hash` 加进 v2 的单一份 `fofaFields`，
会让没有该权限的 Key **每一次搜索都失败**——那是把 FOFA 现在能用的状态弄坏。

**v2 现在做四档**：`fofaFieldsFull`（基础 10 项 + `body` + `icon_hash` + `cert`）→
`fofaFieldsBody`（基础 + `body`）→ `fofaFieldsFingerprints`（基础 + `icon_hash` + `cert`）→
`fofaFieldsBase`（基础 10 项）。每遇一次字段权限错误就后移一档，并把生效档位记在适配器上，
后续搜索不再重发已经证明无权限的档位。

之所以不是"全量 → 基础"两档：`body` 与指纹是两类独立权益。只有正文权限的 Key 应停在正文档，
而不是连正文一起丢掉；只有指纹权限的 Key 应停在指纹档。两个中间档都通过构造报文回归测试
覆盖（`TestFofaSearchDegradesThroughBodyAndFingerprintTiers`）。

v1 每次搜索都从第一档重新走一遍，v2 把结论记在适配器上；降档只在业务响应报字段权限错误时
发生，HTTP 403 不降。

另外 v2 的字段表同时是解析时的列序依据（`fofaColumns` 按字段名取值），所以生效的字段集要
从 `searchWithAPIKey` 一路穿到 `parseResults`；加字段本身是安全的，要一起搬的是**降档
阶梯**与那一行显式写入。

**降档只在业务响应上发生。** HTTP 403 说的是"这把 Key 根本不能调用"，换字段集救不了它，
重发一次只是把同一个失败再撞一遍，还会让池子以为多试了一次。所以判据是 `Status == 0`
（`BusinessFailure` 的形状）加上错误分类或错误码 820001。

**Censys 是唯一一台 v1 也没解决的**，所以它没有"照抄 v1"这条捷径：`CensysTLSCertLeaf` 只
声明了 `Subject`，且只用它给 `Host` 兜底。指纹是这一轮新决定怎么从 `censysService.TLS`
平铺出来的。

## 修好传输之后还剩什么

把七台的字段都接进 `Extra` 只解决问题的一半。剩下两件事都不能靠改适配器解决：

1. **跨引擎归一化。** `recon.Asset.Icon` 是单个字符串、`Correlate` 用字符串相等比对，
   而各引擎的图标指纹至少有三种互不相通的表示（见上一节）。需要一个归一化层，把
   mmh3 整数、MD5 十六进制、sha256 各自规整成可比形态，否则修好传输也只在单引擎内有效。
2. **`Correlate` 的比对方式。** 今天是精确相等。真实场景里同一站点在不同引擎收录的指纹
   可能有大小写、前缀（`sha256:`）、前导零差异，需要按指纹类型分别归一后再比。

这两件事的优先级高于"再多接一台引擎"：不归一化，第七台引擎接上来也只是多一份彼此不
相通的指纹。

## 口径：拿到指纹之后怎么用

沿用本项目既有的取证口径，指纹的价值等级与 ICP 阶段一致：

1. **指纹相同是线索，不是归属结论。** `correlate.go` 已经为三种关联各写了置信度与
   caveat（证书 0.5 / 图标 0.35 / 标题 0.3），修好传输之后这些数字应当用真实数据校准，
   而不是继续当启发式起点。
2. **跨引擎指纹不一致时不能读成"没有"。** 一台引擎返回空指纹，可能是没解析、没请求、
   上游没给，三者在今天的返回值里分不开。
3. **图标指纹的误报率天然高于证书。** `relationRules` 里已经写明原因（站点模板、CMS 主题、
   开源框架大量复用 favicon），修好传输不会改变这个事实。

## 待办

按"先取证、再施工"排。第一条是其余全部的前提：

- [ ] **抓真实报文确认上游在搜索响应里到底发不发指纹**（Hunter / ZoomEye / Shodan / Censys
      四台没有证据）。修好接收端不等于数据已经在流——构造报文只能证明"发了就能收"。
      Quake 的 `cert` 与 DayDayMap 的两项已有证据，不必再抓；FOFA 有 v1 的全量档实测记录。
- [x] ~~把接收端接进 `asset.Extra`~~：七台已全部落地（见上一节表格），每台各有一条回归
      测试，外加一条 `correlationFingerprints` 的键名覆盖测试。
- [ ] 核实 Quake 上游是否接受 `favicon_hash` 作为筛选条件，据此补能力表或从 Notes 里删掉。
- [x] ~~核实 ZoomEye `iconhash` 与 Shodan `http.favicon.hash` 的算法~~：2026-11-04 按公开资料
      核实——与 FOFA `icon_hash` / Quake `favicon_hash` 同属 mmh3-of-base64（有符号 32 位整数）；
      DayDayMap `icon_md5` 是 MD5，另一族。依据见上文"格式不一致"一节的来源清单，**没有实测**
      （两台当前没有可用 Key）。
- [ ] 设计跨引擎指纹归一化，并让 `Correlate` 按指纹类型归一后再比。**2026-11-04 更新前提**：
      当年"mmh3、MD5、sha256 互不相通"的理由现在只对 DayDayMap（MD5）与 Censys（sha256 证书）
      成立——四台主力（FOFA/Quake/ZoomEye/Shodan）的图标指纹是同一算法，同族比较就是值相等，
      不需要转换框架。维持原决定还是重开仍由使用者定夺，但重开的成本比 2026-10-13 估的低。
- [x] ~~七台正文 / Banner 回传~~：2026-10-26 已接通，正文进 `extra.body`、Banner 进
      `model.Asset.Banner`，统一 4096 字节截断；`query_assets` 与 `expand_entity` 的字段位置差异
      见上文。**保留边界**：上游是否真的在搜索响应里下发这些字段，仍需真实报文确认；本次没有
      使用真实账号或发起真实查询。测试与未验证边界见
      [VERIFICATION_20261026.md](archive/VERIFICATION_20261026.md)。
