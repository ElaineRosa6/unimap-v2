# UniMap v2 API Reference

> Base URL: `http://localhost:8449`

`GET /health` 与 `GET /openapi.yaml` 是公开的运行探针和规范端点；其余 `/api/v2`、`/skill/v1`、`/mcp`、`/mcp/v1` 路由按下述 API Key scope 鉴权，不再叠加遗留 Admin Token。

## 认证与权限

请求使用以下任一 Header：

```http
Authorization: Bearer <API_KEY>
X-API-Key: <API_KEY>
```

| 权限 | 路由类别 |
|---|---|
| `api:read` | 健康、引擎、能力、配额、认证状态、工具列表 |
| `api:execute` | 查询、资产验证、ICP 与 PDTools 执行 |
| `api:write` | 引擎 API Key 更新 |
| `admin` | 全部权限 |

## v2 路由

### 查询与资产

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | `/api/v2/query` | `api:execute` | 多引擎原生语法查询 |
| POST | `/api/v2/query/sync` | `api:execute` | 同步查询 |
| POST | `/api/v2/search` | `api:execute` | 按工作流模式执行查询、处理与标注 |
| POST | `/api/v2/verify` | `api:execute` | 真实 TCP 端口与协议验证 |
| POST | `/api/v2/query/async` | `api:execute` | 创建异步查询任务 |
| GET/DELETE | `/api/v2/query/tasks/{id}` | `api:execute` | 查询状态/进度或取消任务 |
| GET/POST | `/api/v2/route/preview` | `api:read` | 不访问远端的执行计划预览 |

查询示例：

```bash
curl -X POST http://localhost:8449/api/v2/query \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"queries":{"fofa":"title=\"login\"","shodan":"http.title:login"},"page_size":50}'
```

查询参数与分页：

| 参数 | 含义 |
|---|---|
| `page_size` | 上游页宽（各引擎的 `size`/`pagesize`/`limit`），按引擎自身上限截断；默认 50 |
| `page` | 1 基的上游页码（续页位置），默认 1；同一次请求里的所有引擎都取这一页 |
| `max_assets` | 本次结果预算：既限制一页最多抓多少，也限制最终返回多少资产 |
| `mode` / `verify_alive` / `min_reliability` | 与 `/api/v2/search` 相同的工作流选项 |

一次调用对每台引擎只取一页，**不会自动翻页**；要下一页就显式传 `page`。响应里每台引擎
都带分页证据（`/api/v2/search` 在 `engine_stats` 的 `pagination` 里，`/api/v2/query` 另在
`sources` 里给出同一份）：

| 字段 | 含义 |
|---|---|
| `page` / `page_size` | 本次实际请求的页号与页宽 |
| `returned_count` | 这一页返回了多少条 |
| `upstream_total` / `upstream_total_known` | 上游报的匹配总数；`known` 为 false 时那个 0 是“未知”，不是“没有匹配” |
| `has_more` / `has_more_known` | 是否还有下一页；`known` 为 false 时完整度未知，不能说“已经查完” |
| `truncated` | 确实还有匹配没取回；完整度未知时它是 false，判断以 `stop_reason` 为准 |
| `stop_reason` | `complete`（这一页就是全部）/ `page_limit`（还有下一页，本次只取了一页）/ `unknown`（上游没给总数） |

消耗证据在每台引擎的 `sources[].cost` 里（`/api/v2/search` 给同一份，在 `engine_stats` 的
`cost` 里）：

| 字段 | 含义 |
|---|---|
| `known` | 上游是否真的在这次响应里给了消耗计数。`false` 是“未知”，不是“免费”，也不是 0 |
| `upstream_report` | 上游自己的计数字段照抄，键名与上游一致、数值不换算（目前只有 Hunter 在搜索响应里给 `consume_quota` / `rest_quota`） |
| `source` | 这些计数来自哪个响应，便于核对；`known` 为 false 时为空 |

响应里没有“本次扣费”这类字段：五家引擎里只有 Hunter 在搜索响应里回自己的计数，其余四家
不返回任何账单数据，服务因此既不编造金额，也不把 `len(assets) × 配置单价` 当成已扣费。
`/api/v2/capabilities` 的 `cost_model` 是配置的价目表，不是账单。

每台引擎的 `sources` 还带 `credential_id`：这次调用真正用的是哪一把凭据（`fofa#legacy` 或配置里的
`id`）。一台引擎只配一把凭据时不输出这个字段。多凭据池的选择与换 Key 规则见“凭据管理”。

模糊关键词查询（正文、Banner、裸词）另带一份 `keyword_confidence`（`/api/v2/query` 在顶层，
`/api/v2/search` 在 `engine_stats.<engine>` 里），按引擎分别计算：

| 字段 | 含义 |
|---|---|
| `level` | `high` / `medium` / `low`。判定规则：不同 IP 少于 2 个一律 `low`；≥3 个 IP 且一半以上标题带关键词为 `high`；标题命中比例 ≥25% 为 `medium`；其余 `low` |
| `unique_ips` / `total_assets` | 结果里不同 IP 的数量与总条数 |
| `title_hit_ratio` | 有标题的结果里，标题包含关键词的比例；没有标题时不参与计算 |
| `reason` | 这条判定为什么是这个档位 |

只有模糊关键词查询会输出这个字段（带字段的查询精度由能力表的 `precision_tiers` 描述）；
字段整体缺席表示**这次没有模糊查询**，不是“判定为低置信度”。低置信度不等于结果无效，
但它不能直接计入产出：先按“本次查询不可信”处理，再逐条人工确认。

一次运行的 `outcome`：`/api/v2/query` 与 `/api/v2/search` 的响应顶层、Skill `query_assets`、
MCP `tools/call` 的结构化返回、以及异步任务的终态，用的是同一套词表。

| outcome | 含义 |
|---|---|
| `succeeded` | 请求的每台引擎都答了，包括答“没有匹配”。`assets: []` 且 `total_count: 0` 就是这种成功 |
| `partial` | 至少一台引擎答了、至少一台没答。答了的资产照常返回，没答的原因在 `errors` 与 `sources[].error` 里 |
| `failed` | 没有任何一台引擎答话（引擎不存在或未启用、认证失败、额度耗尽、上游错误）。这时响应里的资产不构成目标的证据 |
| `canceled` | 调用方取消 |
| `timed_out` | 运行超过当前工作流模式的超时 |

取消与超时优先于逐引擎统计：被中断的运行里“全部引擎失败”是中断的产物，不是对引擎的判断。
`outcome` 不是 Go error，也不改 HTTP 状态码——逐引擎失败时调用本身仍是 200，细节在 `errors`
和 `sources` 里。判断“这次查到什么”应看 `outcome` 与 `total_count`，不要只看 `errors` 是否为空，
也不要把空 `assets` 直接读成失败。

共享端点的 `hosts`：同一 IP:port 上有多个 hostname 时（一个端点承载多个站点），资产只合并成
一条，但每个 hostname 和报出它的引擎都留着。只有一个 hostname 时不出现这个字段——它已经在
资产的 `host` 里。

| 字段 | 含义 |
|---|---|
| `hosts[].host` | 观测到的 hostname（小写） |
| `hosts[].sources` | 报出这个 hostname 的引擎 |

没有 IP 的记录（上游只给域名或 URL）按 hostname 去重：两个不同域名是两条记录，不会像过去那样
被并成 `{IP: "", Port: 0}` 的一条。

异步查询任务：`POST /api/v2/query/async` 立即返回任务对象，用 `GET /api/v2/query/tasks/{id}` 轮询。
`status` 除 `queued`/`running` 两个中间态外就是同一套 outcome 词表，`progress` 到 100 即终态。
任何终态都保留 `result`（资产、`errors`、`sources`、`outcome`），失败与中断不会只留下一个空任务。
任务只存在于进程内存：进程重启后任务 ID 失效，也没有“从断点续跑”的能力——当前的持久化
（`persistence.enabled`）只保存查询结果快照，不保存执行阶段、页码或预算。

资产验证示例：

```json
{
  "assets": [
    {"ip": "192.0.2.10", "port": 443}
  ]
}
```

响应包含 `status`、`confidence`、`response_time_ms`、`service`、`version` 和 `verified_at`。单次最多验证 1000 项。

### 引擎、能力与配额

| 方法 | 路径 | 权限 |
|---|---|---|
| GET | `/api/v2/engines` | `api:read` |
| GET | `/api/v2/capabilities` | `api:read` |
| GET | `/api/v2/capabilities/{engine}` | `api:read` |
| GET | `/api/v2/quota` | `api:read` |
| GET | `/api/v2/quota/{engine}` | `api:read` |
| GET | `/api/v2/health` | `api:read` |

配额响应：`GET /api/v2/quota` 返回 `{quotas: [...], total: N}`，`GET /api/v2/quota/{engine}`
返回单个条目。字段含义：

| 字段 | 含义 |
|---|---|
| `engine` | 引擎名 |
| `has_api_key` | 是否配置了 API Key |
| `api_key_balance` | 上游报出的余额；只有 `balance_known` 为 `true` 时才有意义 |
| `balance_known` | 上游是否真的报了余额。`false` 表示余额未知（本次查询失败或从未查询），此时 `api_key_balance` 只是零值，**不得读成“额度耗尽”** |
| `last_check_time` / `expires_at` | 上次检查时间、凭据过期时间（Unix 秒） |
| `error` | 仅在余额未知时出现，说明本次为什么没查到 |

聚合查询里某台引擎查不到配额不会让整个请求失败：它仍出现在 `quotas` 里，带
`balance_known: false` 与 `error`，不会被静默丢弃。`check_quota` 技能是同一语义。

`GET /api/v2/capabilities/{engine}` 的 `precision_tiers` 与语法速查表并列，回答的是另一个问题：
语法说“怎么写”，分级说“写对之后结果值不值得信”。每台引擎三档：

| `tier` | 含义 |
|---|---|
| `high` | 字段命中结构化索引（IP、端口、域名、证书），结果与查询对象直接相关 |
| `medium` | 标题、组件名、响应头、备案号：命中“用了这套系统”，不一定是“属于这家单位” |
| `low` | 正文、Banner 与裸词：命中的是页面文本，必须过上面的 `keyword_confidence` 再决定能不能当资产用 |

`fields` 是落在这一档的字段名（引擎自己的写法），`note` 说明这一档的证据来源和已知失效场景。

### 健康与可选组件状态

`GET /health`（公开）与 `GET /api/v2/health`（`api:read`）都只做本地检查：不访问
上游、不执行外部工具，因此**不会消耗任何付费查询额度**。

`status` 只表示服务本身是否存活。可选组件没启用、缺依赖或出错都不会把它变成
失败状态——那是配置问题，不是进程故障，容器编排不该因此重启服务。组件实况在
`components` 里：

```json
{
  "status": "ok",
  "engines": {"fofa": true},
  "icp": true,
  "pdtools": false,
  "components": {
    "icp": {"state": "unverified", "detail": "configured for http://127.0.0.1:16181; upstream not probed (a probe would issue a real filing query)"},
    "pdtools": {"state": "missing_dependency", "detail": "1 enabled tool(s), none found in PATH",
                "tools": {"subfinder": {"state": "ready", "binary_path": "..."},
                          "nuclei": {"state": "missing_dependency", "detail": "binary \"nuclei\" not found in PATH"}}}
  }
}
```

`state` 取值与含义：

| state | 含义 |
|---|---|
| `disabled` | 配置里关闭了，不参与调用 |
| `missing_dependency` | 已启用但依赖不满足（二进制不在 PATH、`icp.base_url` 为空） |
| `ready` | 本地就绪：配置完整且本地检查通过 |
| `partial` | 同一组件内部分工具就绪、部分缺依赖；组件仍可用 |
| `error` | 本地检查得到确定的失败原因 |
| `unverified` | 本地就绪但没有运行时证据（ICP 上游未被探测） |

顶层 `icp` / `pdtools` 布尔值等于 `components` 里对应组件的 `usable`：`ready`、
`partial`、`unverified` 为 `true`，其余为 `false`。ICP 不在这里探测上游，所以
配置完整时只能得到 `unverified`——要拿到 `ready` 级别的证据必须发一次真实查询。

### 凭据管理

| 方法 | 路径 | 权限 |
|---|---|---|
| GET | `/api/v2/auth/status` | `api:read` |
| POST | `/api/v2/auth/{engine}/apikey` | `api:write` |

API Key 请求：

```json
{"api_key":"ENGINE_API_KEY","email":"fofa-account@example.test"}
```

`email` 仅官方 `fofa.info` API 必填；兼容的第三方 FOFA API 只需 `api_key`。端点由 `engines.fofa.base_url` 决定。写入成功后，凭据使用 AES-256-GCM 加密保存，并原子热替换对应引擎适配器。
这个写入接口只替换该引擎的 legacy 槽位（`{engine}#legacy`），不会动配置里 `credentials` 列表的其他成员。

凭据文件由 `web.auth.credential_store` 与 `web.auth.credential_key_file` 配置。生产环境可通过 `UNIMAP_CREDENTIAL_KEY` 提供 Base64 编码的 32 字节主密钥。

**认证状态**

`GET /api/v2/auth/status` 逐台引擎返回 `engine` 与 `authenticated`。空间搜索引擎只有 API Key
一条通道，所以这里没有通道级明细：`authenticated` 为 `false` 就表示这台引擎当前没有可用凭据。
**多凭据池**

一台引擎可以配多把凭据。`engines.<engine>.api_key` 是 legacy 槽位，等同列表里的第一项；`credentials`
里的每一项按书写顺序排在它后面：

```yaml
engines:
  fofa:
    api_key: "${FOFA_API_KEY}"        # legacy 槽位，id 固定为 fofa#legacy
    quota_group: "org-a"              # 可选：legacy 槽位所属的额度组
    credentials:
      - id: "fofa-backup"             # 可选；留空时按 fofa#0、fofa#1 生成
        api_key: "${FOFA_API_KEY_2}"
        email: "ops@example.test"     # 官方 fofa.info 必填
        account: "ops"                # 可选，仅作说明
        quota_group: "org-a"          # 可选，见下
      - api_key: "${FOFA_API_KEY_3}"
```

选择顺序就是配置顺序，没有权重、余额或延迟排序：

- 上游明确拒绝这把凭据（401、`授权失败` 这类业务错误）、限流或余额耗尽时，池子按顺序换下一把。
  403 权限不足、5xx 上游故障和网络错误**不换 Key**：这些结论说明不了别的凭据行不行。
- 进程内记住哪把凭据最近可用、哪些正在冷却（限流 30 秒、明确无效 10 分钟、额度耗尽 5 分钟）。
  冷却只是“这个进程暂时不再用它”，到期自动重新给机会，进程重启即忘。
- 一次逻辑操作最多尝试 3 把凭据，重试与换 Key 共用这一个预算，不会把整池挨个打一遍。
- `quota_group` 给“共用同一份额度”的凭据命名。同组里有一个被限流或被判额度耗尽，整组一起跳过——
  那是同一笔账，换同组另一把 Key 只是重复消耗。留空表示范围未知，池子退回有限次尝试。
- 池里所有成员都在冷却时报 `no usable credential`；这是这台引擎这一次没答上来，其他引擎照常。
- 完成查询的那把凭据记录在 `sources[].credential_id`（`/api/v2/query`）与
  `engine_stats.<engine>.credential_id`（`/api/v2/search`）里，取值是 `fofa#legacy` 或配置里的 `id`；
  没有池的单适配器部署不输出这个字段。

配置里的 `credentials` 在进程启动时装进池子，改配置需重启生效；上面的写入接口只作用于 legacy 槽位，
写入后立即热替换适配器，不影响列表里的成员。池里的凭据全部不可用只让这台引擎这一次没有答案，其他引擎
照常执行。

### ICP 与 ProjectDiscovery

| 方法 | 路径 | 权限 |
|---|---|---|
| POST | `/api/v2/icp/query` | `api:execute` |
| GET | `/api/v2/pdtools/tools` | `api:read` |
| POST | `/api/v2/pdtools/subfinder` | `api:execute` |
| POST | `/api/v2/pdtools/naabu` | `api:execute` |
| POST | `/api/v2/pdtools/httpx` | `api:execute` |
| POST | `/api/v2/pdtools/nuclei` | `api:execute` |
| POST | `/api/v2/pdtools/workflow` | `api:execute` |

`/api/v2/icp/query` 与 `query_icp` 技能走同一个客户端，请求体与返回结构一致，只是外层多一层 API 信封。
关键词既可以是域名，也可以是单位名称或备案号。`icp.enabled` 或 `icp.base_url` 没配时返回 503 `icp_disabled`。

```json
{
  "search": "example.com",
  "types": ["web", "app"],
  "page": 1,
  "page_size": 20
}
```

`search` 为必填（旧字段名 `domain` 仍接受，等同 `search`）；`types` 省略时查配置里的 `icp.default_type`，
取值 `web`/`app`/`mapp`/`kapp`（备案）与 `bweb`/`bapp`/`bmapp`/`bkapp`（违法违规）。

`search` 是字符精确匹配：完整单位名、根域名或主备案号才有结果，品牌简称或公司名缩写通常查不到。
用完整单位名查询会返回该主体的**全部**备案记录（`total` 可达上千），要翻页收集。

`page_size` 默认 20，上限 40（当前上游实测的单页上限）。请求值超过上限时会被收敛到 40，
实际生效值在 `page_size`，原始请求值在 `requested_page_size`，两者不同时 `page_size_note` 说明原因；
正常返回里 `page_size_note` 不出现。翻页必须沿用上一次返回的 `page_size`，否则会出现重叠或漏页。

参数问题返回 400，上游不可达或上游返回错误返回 502（原因原样带在 `error.message` 里）。
八种类型各查各的，某一种类型失败只记在该分组的 `error` 上，不影响其它类型，也不影响整次调用的状态码。

每个分组带一个机器可读的 `outcome`：

| outcome | 含义 |
|---|---|
| `ok` | 上游返回了记录 |
| `empty_unverified` | 上游以成功响应返回零条记录。这既可能是确实没有备案，也可能是上游限流/验证码失败被吞掉的结果，两者无法区分——**不得据此断言"没有备案"** |
| `rate_limited` | 上游限流或拦截（HTTP 429，或文案指向调用过频、验证码失败） |
| `timeout` | 上游超时 |
| `canceled` | 调用方取消 |
| `upstream_error` | 其它上游或协议错误 |

成功空页同样落在 `empty_unverified`，不代表枚举结束；上游报告的总数保留在 `total`，不要当成 0 条。

### 企业查询（风鸟）

| 方法 | 路径 | 权限 |
|---|---|---|
| POST | `/api/v2/company/query` | `api:execute` |

`/api/v2/company/query` 与 `query_company` 技能走同一个风鸟（Riskbird）客户端，请求体与返回结构
一致，只是外层多一层 API 信封。`fengniao.enabled` 没打开、或没有可用的 api key 时返回 503
`company_query_disabled`。

```json
{
  "company": "腾讯云计算（北京）有限责任公司",
  "dimension": "B2"
}
```

`company` 是中文企业简称或全称，也可以换成 `entid`（上一次返回里的主体 id）。企业名称和统一社会
信用代码都不被上游接受，所有维度查询都只认 `entid`。上游只索引中文名：英文关键词永远匹配不到。
`dimension` 接受四种写法：

- 版本号：`B1`/`B2`/`B3`/`B4`/`B5`（工商）、`C2`/`C3`/`C4`（法律诉讼）、`D1`/`D2`/`D11`（经营风险）
- 上游工具 id：`biz_basic_info`、`risk_executed` 等
- 中文名：`企业基本信息`、`被执行人` 等
- 上游关键词表里的说法：`股东`、`股权结构`、`董监高`、`老赖`、`限高`、`工商变更`、`罚款` 等

`dimension` 还可以写成 `due_diligence`（或 `尽调`）：那是一次定主体、按顺序查完 11 个维度，
逐个结果放在 `dimensions` 数组里（工商 B1–B5 → 经营风险 D1/D2/D11 → 法律诉讼 C2/C3/C4），
个别维度失败记在 `failures` 里，不丢其它维度的结果。整次只做一次主体消歧。

返回里的 `outcome` 只表达"问过上游之后的结论"：

| outcome | 含义 |
|---|---|
| `ok` | 上游返回了这个维度的记录（方案查询里表示至少一个维度成功） |
| `empty` | 上游明确回了成功，但这个维度没有记录 |
| `no_match` | 模糊搜索没有匹配到任何企业。上游用 `code=3000000`（暂时没有找到相关数据）表达这件事，它属于"问到了，没有"，不是故障 |
| `ambiguous` | 模糊搜索命中多家，`candidates` 带 `entid`/`name`/`status`/`match_type`，调用方必须确认一家再用 `entid` 重查 |

`ambiguous` 与 `no_match` 是**成功返回**：它们要求调用方选主体，不是服务端故障。凭据被上游拒绝
（`auth_error`）、账号当日额度用尽（`quota_exhausted`）、上游故障则返回 502 `company_query_failed`，
`details.outcome` 带机器可读判定——把额度问题读成"这家公司没有数据"是错的。多个 Key 共用同一账号的
每日额度：只有凭据级失败（被拒或额度耗尽）才会换下一把，其余失败换 Key 只是把同一笔账再花一遍。

`candidates[].match_type` 是上游命中的字段（`公司名称`/`股东`/`企业别名`/`统一社会信用代码`）：
只有 `公司名称` 表示命中的就是这家企业本身。

记录字段名沿用上游，逐维度不同。判断"有没有风险"看 `upstream_total`（上游的 `totalCount`），
不要看记录条数：一个维度单次最多返回 5 条、分页参数无效，`upstream_total > record_count` 时
`records_truncated` 为 `true`。逐维度的字段要点与怪癖（`execMoney` 单位是万元而 `penaltyAm`
单位是元、D2 的数据在 `data.SERILLEGAL` 而不是 `data.apiData`、D1 的 `outState` 语义与字段名相反、
B1 的 `apiData` 是对象且 `totalCount` 固定为 0）由 `unimap-cli company dimensions` 一并打印。

### 域名可达性验证

| 方法 | 路径 | 权限 |
|---|---|---|
| POST | `/api/v2/reachability/check` | `api:execute` |

对应参考包 infogather 的 Mode 9（DNS 子域名验证与可达性确认），也就是 9.3 的域名验证、
9.4 的分级与 9.5 的重点标签：把一份候选域名清单变成"解析到了什么、HTTP 通不通、页面是
什么、值不值得先看"的可核对证据。它不需要凭据、不查任何引擎、不消耗额度，直接走
DNS + HTTP(S)，因此能拿到浏览器层看不到的证据：状态码、`Server`、TLS 校验结果和 PTR 反查。

```json
{
  "domains": ["vpn.example.com", "https://admin.example.com/portal"]
}
```

`domains` 必填，单次上限 200，空白项会被丢弃；去重由调用方负责，因为每一条都是一次真实的
DNS 查询加一次真实的 HTTP 请求。裸域名先试 HTTPS、失败再试 HTTP；写了协议就只试写的那个。
每个域名的总预算是 10 秒，并发 8，请求带固定 User-Agent 表明来源，全程不做任何登录。

响应形如 `{checked, counts, priority, results}`：`counts` 五个分级都会出现（值为 0 也写出，
缺一个键和"这一档是零"是两回事），`priority` 是带重点标签或独立 IP 段的域名（按输入顺序），
`results` 与输入等长且同序。

| `grade` | 判定 |
|---|---|
| `invalid` | 输入既不是域名也不是 URL，这次没有探测任何东西 |
| `unresolved` | 没有解析出任何地址 |
| `unreachable` | 有 DNS 记录，但两个协议都没拿到 HTTP 响应 |
| `responding_error` | 拿到了响应，但状态码是 5xx |
| `public` | 拿到了响应且状态码小于 500 |

`page_kind` 从响应本身读出：`not_found`(404)、`error`(5xx)、`forbidden`(403)、
`login`(401，或标题与表单结构指向登录页)、`api_doc`(swagger/redoc/openapi)、
`admin`(管理后台/管理平台/控制台)、`normal`、`unknown`(无标题且正文不是 HTML)。
顺序是刻意的：状态码优先于内容特征（404、5xx、403 上挂的往往是站点自己的错误页），
登录优先于管理后台（"XX管理后台登录"的真实性质是登录页）。每个非 `normal` 的判定都
在 `page_kind_reason` 里给出命中的原文。

TLS 校验失败时仍会跳过校验把页面取回来，同时保留 `tls_verified: false` 与 `tls_error`
原文——两个事实一起报，不把证书问题藏起来。

重点标签（9.5）分域名规则和标题规则，都带命中的原文：

| 标签 | 命中条件 |
|---|---|
| `test_env` | 域名词段或标题含 uat / poc / dev / test / stage / sit / pre / beta / demo / sandbox / canary / 联调 / 测试 |
| `object_storage` | 域名词段含 minio / s3 / oss / obs / cos / ceph / swift / storage |
| `sso` | 域名词段或标题指向统一认证 / 单点登录 / sso / cas / oauth / oidc / iam / idp / auth / login / passport / account |
| `sensitive_business` | 域名词段含 hr / oa / erp / crm / finance / fin / invoice / fp / salary / pay / mail / mailbox / webmail / vpn |
| `independent_segment` | 该域名的第一个公网 IPv4 与本批基线的 /24 不同（批内至少两个域名落在基线才判定） |

域名词段按 `.`、`-`、`_` 切开后整段比对，或"关键词 + 纯数字"（`uat01`、`dev2`）；不做子串
匹配，所以 `device`、`develop` 不会被认成 `dev`。`independent_segment` 是批内相对判定，不查
外部 IP 归属数据：同一个域名在不同批次里可能被标，也可能不被标。

`error` 只在这次探测没拿到 HTTP 结果时出现（输入不合法、DNS 失败、连接失败）。拿不到的字段
留空或缺席，不填推测值：PTR 反查不到就不写 `cloud_hint`，`tls_verified` 只有在真的握过手时才有意义。

## Skill API

主路由为 `/skill/v1/`，`/mcp/v1/` 保留兼容映射，均要求 `api:execute`。

| 方法 | 路径 |
|---|---|
| GET/POST | `/skill/v1/tools` |
| GET | `/skill/v1/tools/{name}` |
| POST | `/skill/v1/execute` |
| POST | `/skill/v1/call` |
| GET | `/skill/v1/schema` |
| GET | `/skill/v1/schema/{name}` |

### 工具输出契约

七个工具（`query_assets`、`check_quota`、`get_engine_info`、`query_icp`、`check_reachability`、
`query_company`、`fetch_company_page`）共用同一份描述符——最后两个只在配好凭据（风鸟）或
配好浏览器 profile（爱企查）时才注册：
`GET /skill/v1/tools` 里的 `outputSchema`、标准 MCP `tools/list` 的 `outputSchema`、以及
`tools/call` 的 `structuredContent`，都来自技能里那一处 `Returns` 定义，不存在 REST 说一套、
MCP 说另一套的情况。没有 `Returns` 定义的技能不发 `outputSchema`，而不是发一个空壳。

成功、空结果、部分成功的既有语义写进了各自的 schema 描述，调用方不必猜：

| 技能 | 空结果 | 部分成功 | 整次失败 |
|---|---|---|---|
| `query_assets` | `assets: []` 且 `total: 0` 仍是成功 | 单个引擎失败进 `errors`，其余引擎的资产照常返回 | 请求非法、请求的引擎一个都没启用、配额短路或全部引擎不可达 |
| `check_quota` | — | 某个引擎查不到配额不影响其它引擎：它仍带 `balance_known: false` 和 `error` 留在 `status` 里 | 指定引擎取配额报错 |
| `get_engine_info` | 没有启用任何引擎时 `info` 为空对象 | — | 指定了不存在的引擎 |
| `query_icp` | 某类型 `results: []` 且无 `error`，表示该类型确无匹配 | 某类型失败只写进该组的 `error`，其余类型照常返回 | 关键词非法、上游不可达或未配置 |
| `check_reachability` | 域名一个都没解析出来时 `counts.unresolved` 等于总数，`results` 仍与输入等长——这是"查不到"的证据，不是空结果 | 单个域名失败只影响它自己那条（`grade` 加 `error`），其余照常返回 | 输入为空、超过 200 个域名，或技能没有装配探测器 |
| `query_company` | `outcome: empty` 是"上游答了这个维度没有记录"；`no_match` 是"没有一家企业匹配这个名字"；两者都不该读成故障 | 方案查询（`dimension: due_diligence`）里失败的维度逐条进 `failures`，其余维度照常返回 | 维度不合法、既没给 `company` 也没给 `entid`、凭据被拒、额度用尽、上游故障 |
| `fetch_company_page` | 字段为空表示页面上没有这一项（页面用 `-` 占位），不代表现实里没有 | — | URL 不是公司详情页、浏览器 profile 没配或不可用、撞上百度安全验证、页面结构变了 |

`fetch_company_page` 是唯一走登录态浏览器的工具：它用 `browser.profile_dir` 指向的已登录浏览器
profile 渲染页面，再读页面自己内嵌的 `window.pageData.result`。因此它只接受
`https://aiqicha.baidu.com/company_detail_<pid>`——搜索页 `/s?q=` 在 headless 下必然撞上百度
安全验证。股东、主要人员、对外投资、变更记录都在页签后面，只有点击才发 XHR，这个工具不返回它们；
契约里写明这点，否则调用方会把"没有这个字段"读成"这家公司没有股东"。详情页的这批字段是公开数据，
匿名也能看到，所以返回里的 `logged_in` 只说明这次渲染带没带登录态，不是数据可用的前提。

`query_assets` 另外返回 `sources`：逐引擎的 `total_assets`、`duration_ms`、`error` 与同一份
`pagination` 证据（`engine_stats` 是它的条数视图，保留是为了兼容既有调用方）。只有一页
被取回时，`pagination.stop_reason` 会如实写成 `page_limit` 或 `unknown`，调用方不该把
`has_more_known: false` 读成“已经查完”。

`query_icp` 的字段按实测证据标注：`web` 返回 `domain`；`app`/`mapp`/`kapp` 返回
`serviceName` + `serviceType` 且没有 `domain`，所以拿域名去查 APP 备案必然查不到。违法违规
四类（`bweb`/`bapp`/`bmapp`/`bkapp`）在试过的关键词上都没有返回记录（部分关键词上游直接
返回 `code=500`），**字段未经证实**——调用方应把它们报告成"没有取到数据"，不要表述为
"不存在违规记录"。`licence`、`cityName`、`updateRecord` 三个字段在任何类型上都未被观测到，
保留它们是因为上游载荷契约里有。

## 标准 MCP

标准 MCP Streamable HTTP 端点为 `/mcp`，由官方 MCP SDK 提供。它从同一个启用 Skill Registry 发布工具描述和 JSON Schema，并将工具调用交给对应 Skill；因此 `/mcp`、Skill REST 与 CLI 共享查询 facade、配额、缓存和引擎执行路径。

`/mcp` 的所有请求要求 `api:execute`。客户端应使用支持 Streamable HTTP 的 MCP 客户端连接该端点；工具列表包含当前启用的 Skill。工具执行失败会作为工具结果返回，协议层错误仍由 MCP 传输层处理。

写查询前应先调 `get_engine_info`：它按引擎返回语法速查表（`operators`、`field_format`、`quoting`、`example_simple` / `example_combined` / `example_complex`、`notes`）、`supported_fields`、`strengths`、`rate_limit` 和 `cost_model`，与 `/api/v2/capabilities` 同源。`queries` 要求引擎原生语法，五家互不通用：FOFA / Hunter / ZoomEye 是 `field="value"` 配 `&&` `||`，Quake 是 `field:value` 配 `AND` `/` `OR` `/` `NOT`，Shodan 没有布尔符号、只能用空格并列过滤器并且取反写 `-filter:value`。`query_assets` 的工具说明与参数说明都直接指向 `get_engine_info`。它只列当前已启用的引擎。

`query_assets` 除 `query`/`queries`/`engines`/`max_assets` 外还接受三个执行参数，它们会原样传给共享的 Executor：

| 参数 | 含义 |
|---|---|
| `mode` | 工作流模式，默认 `passive`；`active`/`aggressive` 会做端口验证与风险标注 |
| `verify_alive` | 在 `passive` 模式下也做端口存活探测 |
| `min_reliability` | 丢弃低于该可靠性等级的资产（0-3）。大于 0 时需要验证：否则未验证资产恒为 `L0`，会被整体过滤掉 |

返回的 `assets` 是服务端处理后的资产，序列化后的 JSON 与 `/api/v2/search` 一致，含 `reliability`（`L0`-`L3`）、`source_count`、`sources`、`hosts`、`verified`、`verification`、`annotations`。同一查询在 API 与 Skill 之间复用同一 facade 缓存。

`/mcp/v1/*` 继续提供旧版 Skill REST 映射，用于现有集成迁移；它不是标准 MCP 传输端点。

## 结果持久化

启用 `persistence.enabled` 后，每次非缓存查询都会在 `persistence.directory` 写入权限受限的 JSON 快照。`retention_days` 控制保留时间，`max_records` 控制文件总数。

## 统一响应

成功：

```json
{"success":true,"data":{}}
```

失败：

```json
{"success":false,"error":{"code":"invalid_request","message":"invalid JSON body"}}
```

## OpenAPI

规范源文件为 [`docs/openapi.yaml`](openapi.yaml)，服务同时在 `GET /openapi.yaml` 提供编译进二进制的 OpenAPI 3.1 文档，覆盖 v2、标准 MCP、Skill 与 MCP 兼容路由、权限和错误信封。
