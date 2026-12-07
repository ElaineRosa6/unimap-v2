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
| `api:execute` | 查询与 ICP 查询（不发主动流量） |
| `api:scan` | 资产验证、域名可达性、PDTools 执行（会向目标发主动流量） |
| `api:write` | 引擎 API Key 更新 |
| `admin` | 全部权限 |

密钥与启动约束：`UNIMAP_HMAC_SECRET_FILE` 在启动预检中强制要求为可读的非目录文件且长度 ≥ 32 字节（不存在时以 `0600` 自动创建），严禁回退至空密钥；`RotateKey` 拒绝已吊销或过期密钥；`unimap-cli apikey` 在密钥落盘失败时非零退出。HTTP 服务通过 `web.cors.exposed_headers` 控制跨域暴露的响应头。

## v2 路由

### 查询与资产

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | `/api/v2/query` | `api:execute` | 多引擎原生语法查询 |
| POST | `/api/v2/query/sync` | `api:execute` | 同步查询 |
| POST | `/api/v2/search` | `api:execute`（`mode=active/aggressive` 或 `verify_alive=true` 需 `api:scan`） | 按工作流模式执行查询、处理与标注 |
| POST | `/api/v2/verify` | `api:scan` | 真实 TCP 端口与协议验证（默认拒绝私网/回环/CGNAT/ULA/元数据 IP） |
| POST | `/api/v2/query/async` | `api:execute`（`mode=active/aggressive` 或 `verify_alive=true` 需 `api:scan`） | 创建异步查询任务 |
| GET/DELETE | `/api/v2/query/tasks/{id}` | `api:execute` | 查询状态/进度或取消任务（按 `owner_id` 隔离，`admin` 全局可读，有主任务拒绝无 key ID 请求） |
| GET/POST | `/api/v2/route/preview` | `api:read` | 不访问远端的执行计划预览 |

查询边界：`queries` 最多 20 台引擎、单条最长 4096 字符；`page_size` 上限 1000、`max_assets` 上限 10000、异步 `timeout_seconds` 上限 1800。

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

响应里没有“本次扣费”这类字段：七台空间引擎里只有 Hunter 在搜索响应里回自己的计数，其余六台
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

响应包含 `status`、`confidence`、`response_time_ms`、`service`、`version` 和 `verified_at`。单次最多验证 1000 项；无 IP/不可解析 IP 标记为 `invalid_ip`，私网/受限 IP 标记为 `blocked_private_ip` 且 `/api/v2/verify` 直接返回 400 `invalid_asset`。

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

`query_syntax.provenance` 回答的是第三件事：这张语法表本身是怎么来的、有多可信。FOFA / Hunter /
Quake / Shodan / ZoomEye 五台基础引擎的表誊写自 unimap 仓库 2026-08-10 版的语法对照文档，没有
用真实账号回跑验证过；Censys 按 IP 查主机这条路实测过，搜索路径仍是推断；DayDayMap 实测过一条
查询（`ip="8.8.8.8"`）。三种措辞不同，是因为可信度不同。共同点是：**查询报语法错时
先怀疑这张表，退成“单条件 + 双引号”再试，仍不行以上游帮助页为准；不要把语法错当成“这个目标
没有资产”。**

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
| POST | `/api/v2/pdtools/subfinder` | `api:scan` |
| POST | `/api/v2/pdtools/naabu` | `api:scan` |
| POST | `/api/v2/pdtools/httpx` | `api:scan` |
| POST | `/api/v2/pdtools/nuclei` | `api:scan` |
| POST | `/api/v2/pdtools/workflow` | `api:scan` |

PDTools 接口安全与输入约束：
- 以上 5 个端点均要求传入非空 `scope` 数组，所有目标必须落在 `scope` 声明范围内（支持精确域名、子域名、`*.domain` 通配符、IP 与 CIDR），且拒绝 `localhost`、私网/受限 IP（含 `0.0.0.0/8`、`198.18.0.0/15`、`240.0.0.0/4` 等保留网段单 IP）、十进制/十六进制/八进制/简写等非规范 IPv4 字面量、带或无协议的 `@` userinfo、无协议 `host/path` 私网目标及重叠受限网段的超网/未掩码 CIDR。
- `/api/v2/pdtools/nuclei` 传入自定义 `templates_path` 时，必须在配置中显式设置 `pdtools.nuclei.templates_dir`（支持 `${VAR}` 环境变量展开），禁止远程 URL 与目录/符号链接穿越；各 PDTools Runner 均校验 `Ports` / `Servers` / `Paths` / 公网 `CIDR` 与目标参数以防旗标或本地文件注入，并为子进程设置 `WaitDelay`。
- 校验类错误返回 HTTP `400` `invalid_request`；单次命令输出上限默认为 10 MiB（可通过 `pdtools.max_output_bytes` 调整），超限截断并在结果中置 `truncated: true`。
- `workflow` 现支持独立请求 `httpx` / `nuclei`（不强制依赖前置阶段）、汇总 Nuclei 漏洞严重级别计数，且不再返回未写入磁盘的 `files` 占位路径。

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
| POST | `/api/v2/reachability/check` | `api:scan` |

对应参考包 infogather 的 Mode 9（DNS 子域名验证与可达性确认），也就是 9.3 的域名验证、
9.4 的分级与 9.5 的重点标签：把一份候选域名清单变成"解析到了什么、HTTP 通不通、页面是
什么、值不值得先看"的可核对证据。它不需要凭据、不查任何引擎、不消耗额度，直接走
DNS + HTTP(S)，因此能拿到浏览器层看不到的证据：状态码、`Server`、TLS 校验结果和 PTR 反查。

```json
{
  "domains": ["vpn.example.com", "https://admin.example.com/portal"]
}
```

`domains` 必填，单次上限默认 200（配置 `reachability.max_domains`），空白项会被丢弃；去重由调用方负责，因为每一条都是一次真实的
DNS 查询加一次真实的 HTTP 请求。裸域名先试 HTTPS、失败再试 HTTP；写了协议就只试写的那个。
每个域名的总预算默认 10 秒（`reachability.timeout_seconds`），并发默认 8（`reachability.concurrency`），请求带固定 User-Agent 表明来源，全程不做任何登录。

探测只面向公网地址：域名解析到私网、回环、链路本地、CGNAT（含 `100.64.0.0/10`）、保留前缀（`0.0.0.0/8`、`198.18.0.0/15`、`240.0.0.0/4`）、未指定、组播或 IPv6 ULA 地址时，
不发 HTTP、不做 PTR 反查，直接判 `unreachable` 并在 `error` 里写明拒绝原因（`private_resolution=true`）。
重定向的每一跳都会用同一套规则重新校验，且拨号前按实际 IP 再校验一次，防止 DNS rebinding。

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

主路由为 `/skill/v1/`，`/mcp/v1/` 保留兼容映射，均要求 `api:execute`（其中 `check_reachability`、主动模式的 `query_assets` 及启用主动探测工具时的 `expand_entity` 另需 `api:scan`；`expand_entity` 中第三方来源 `crt.sh` 的单次返回域名上限由 `recon.external_sources.crt_sh.max_names` 控制）；已禁用的技能会在工具查询、Schema 获取与调用端点中被拒绝（返回 404 或错误）。

| 方法 | 路径 |
|---|---|
| GET/POST | `/skill/v1/tools` |
| GET | `/skill/v1/tools/{name}` |
| POST | `/skill/v1/execute` |
| POST | `/skill/v1/call` |
| GET | `/skill/v1/schema` |
| GET | `/skill/v1/schema/{name}` |

### 工具输出契约

十四个工具（`query_assets`、`check_quota`、`get_engine_info`、`query_icp`、`check_reachability`、
`query_company`、`fetch_company_page`、`list_dorks`、`record_search_evidence`、`search_github`、
`github_rate_limit`、`expand_entity`、`parse_company_search`、`self_check`）共用同一份描述符。其中七个是条件注册的——
工具列表里没有它，说明这次部署不具备那个能力，不是工具坏了：
`query_icp`（ICP 已配置并启用）、`query_company`（风鸟已配置并启用）、`fetch_company_page`
（浏览器 profile 可用）、`record_search_evidence`（配了持久化目录）、`search_github` 与
`github_rate_limit`（GitHub 通道已启用）、`expand_entity`（ICP、DNS、企业数据、空间引擎至少一类
通道可用；企业数据还要同时打开 `recon.equity_enabled` 与风鸟通道）。
`list_dorks`、`check_reachability` 与 `parse_company_search` 不发上游请求，永远注册。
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
| `check_reachability` | 域名一个都没解析出来时 `counts.unresolved` 等于总数，`results` 仍与输入等长——这是"查不到"的证据，不是空结果 | 单个域名失败只影响它自己那条（`grade` 加 `error`），其余照常返回 | 输入为空、超过域名数上限（默认 200，配置 `reachability.max_domains`），或技能没有装配探测器 |
| `query_company` | `outcome: empty` 是"上游答了这个维度没有记录"；`no_match` 是"没有一家企业匹配这个名字"；两者都不该读成故障 | 方案查询（`dimension: due_diligence`）里失败的维度逐条进 `failures`，其余维度照常返回 | 维度不合法、既没给 `company` 也没给 `entid`、凭据被拒、额度用尽、上游故障 |
| `fetch_company_page` | 字段为空表示页面上没有这一项（页面用 `-` 占位），不代表现实里没有 | — | URL 不是公司详情页、浏览器 profile 没配或不可用、撞上百度安全验证、页面结构变了 |
| `parse_company_search` | `outcome: no_entries` 表示这一页没有能认出来的条目——真的没匹配、版面变了、抓早了这三种在返回值层面分不开，所以是"不确定"而不是"没有" | — | URL 不是 `/s?q=` 搜索页、内容是空的、抓到的是百度安全验证页（`outcome: anti_bot`） |
| `list_dorks` | 它不下发搜索结果，所以没有"上游零命中"这一档；`total: 0` 只可能是 `groups` 过滤到了空 | — | `target` 含引号、花括号或控制字符，`groups`/`channel` 取值不合法 |
| `record_search_evidence` | — | 单条缺 `query` 或 `url` 只进 `rejected[]`，其余照常入库；`found_at` 读不懂时按入库时间存并进 `warnings[]` | `hits` 为空、超过单次上限，或持久化存储没配 |
| `search_github` | `outcome: empty` 才是上游确认零匹配 | — | 任何非回答（`auth_required`、`rate_limited`、`forbidden`、`timeout`、`upstream_error`、`canceled`）都带空 `items` 返回，不能读成"没有" |
| `github_rate_limit` | — | — | `outcome` 不是 `succeeded` 表示配额没读到，不等于额度已耗尽 |
| `expand_entity` | `equity: []` 只说明"这次没有读到边"，不是"这个集团没有子公司"；某家公司的两个方向都由上游答 `empty`，才表示上游确认"这一维度没有记录"，不是故障 | 品牌简称定不下主体、股权树到公司数上限、上游行读不出公司名、维度列表被截断、预算或截止时间先到一步、subfinder / dnsx 不可用或执行失败、subfinder / dnsx 成功但空结果、dnsx 缺地址，都会写进 `uncertain[]`（结构化条目：`kind` / `count` / `sample` / `detail`，按 `kind` 分类而不是解析文案；列表类只内联至多 5 个样本，完整清单在配置了持久化目录时落盘并从 `detail` 引用），返回的是部分结果加原因；预算或运行期限造成的截断另会把 `truncated` 标成 `true`，工具故障或空结果本身不能读成"没有子域 / 没有地址"。`next_steps[]` 是按这次结局给出的建议动作（抬上限 / 修凭据 / 对 DNS-only 资产做可达性检查），是提示不是授权 | 种子非法、名单解析失败，或技能没装配 |
| `self_check` | — | `unverified`（本地正常但从没跟上游验证过）、`partial`（子项取不到）、`disabled`（有意关掉）都不让 `ready` 变假 | 自检来源没配置 |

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

`query_assets` 的资产正文在 `extra.body`，Banner 在 `body_snippet`；两者都是 UTF-8 安全截断后的
最多 4096 字节，空值省略。**被截断的样本会带显式标记**：`extra.body_truncated: true`（Banner 为
`extra.banner_truncated: true`）——把截断样本当全文引用（比如引用页面声明、判断业务性质）是读侧
的真实风险，标记就是为这个加的。`expand_entity` 的资产另有顶层 `body` 与 `banner`，分别从这两个位置
映射而来；两种出口的字段位置不同，不要混读。

`expand_entity` 的 DNS 阶段先用系统解析器解析根域。`pdtools.subfinder.enabled` 打开时按根域
枚举子域，`pdtools.dnsx.enabled` 打开时批量解析 subfinder 新发现的合法子域；根域不会交给
dnsx 重复查询。配置了但不可用、执行失败、成功但返回空结果、dnsx 对部分主机没有返回地址，
以及 DNS 预算在批处理前截断，都会进入 `uncertain[]`。这些状态都不能读成“没有子域”或“没有
地址”。dnsx 显式使用 `-retry 1`，预算按逻辑主机名计 1 次。

`query_icp` 的字段按实测证据标注：`web` 返回 `domain`；`app`/`mapp`/`kapp` 返回
`serviceName` + `serviceType` 且没有 `domain`，所以拿域名去查 APP 备案必然查不到。违法违规
四类（`bweb`/`bapp`/`bmapp`/`bkapp`）在试过的关键词上都没有返回记录（部分关键词上游直接
返回 `code=500`），**字段未经证实**——调用方应把它们报告成"没有取到数据"，不要表述为
"不存在违规记录"。`licence`、`cityName`、`updateRecord` 三个字段在任何类型上都未被观测到，
所以 `expand_entity` 的备案号递归以 `mainLicence` 为基号、必要时从 `serviceLicence` 上切掉末尾的
服务序号，不依赖 `licence` 这一列。

`expand_entity` 的 ICP 阶段会顺着备案号递归。上游对关键词按字符严格匹配，所以单位名和单位级基号
都查不出同一主体名下的其它网站，只有把服务序号（`青ICP备05001236号-1`、`-2` …）逐个试过去才会
出现。默认每个基号试 5 个变体（基号本身加 `-1` … `-5`）、单次运行最多 20 次探测，两个上限
（`max_icp_licence_variants`、`max_icp_licence_probes`）由单次请求在部署配置值之内选；上游已经返回过的号码不再
重探，每次探测只读一个号码的一页，并和翻页共用同一份 HTTP 预算与节流。停在探测上限、探到
"未经验证的空列表"、限流或超时，都会写进 `uncertain[]` 并把该阶段标成 `partial`、整次运行标成
`truncated: true`——**没探到的号码是未知，不是"这个号下没有网站"**。

`expand_entity` 的股权阶段（`recon.equity_enabled` 与 `fengniao.enabled` 同时打开才执行，默认关闭）
做两件事：把只有品牌简称的种子落成完整企业名，再顺着 `对外投资`（B4，比例字段 `funderRatio`）与
`股东`（B2，比例字段 `fundedRatio`）两个方向走有限的层数，每条边返回层级、母/子、关系原值、
持股比例原值、维度号与来源（`equity[]`，共 `equity_count` 条），新确认的公司同时成为新的种子。
比例原值照抄（`51%`、`>51%` 各写各的），不用来推断控制关系；每条边都带 `source: fengniao`。

定主体是这一步唯一会"猜错"的地方，所以规则写得死：候选只有一家、或有一家与关键词一字不差时才
采信，命中类型不是"公司名称"的候选（上游 `highlightNameType` 说明关键词落在股东、别名这类关联字段
上）先剔除；调用方自己给的完整单位名只认一字不差的名字，上游的近似命中不替调用方改写主体。定不
下来时种子保持 `needs_resolution`、不进 ICP 枚举，候选名字列进 `uncertain[]`——**这不是"这家公司
没有备案"**。`equity_rounds` 默认 1 层、可往上调到部署硬上限（`equity_rounds_max`），
`max_equity_companies` 默认 5 家、含种子本身、由单次请求在部署配置值之内选；被上限挡住的行仍然记成关系并写进
`uncertain[]`。

股权阶段有三处"知道还有没拿到的部分"，都会把运行标成 `truncated: true`：一个维度单次最多回 5 条
（分页参数无效），总数更多时这棵树只是抽样；B4 行的公司名字段没有实测证据，认不出的行按行内真实
字段名报进 `uncertain[]`，而不是当成"没有这家公司"；公司数到上限。股东行里的自然人（按名字形态
判断，上游没有类型字段）只记关系、不查询企业——拿人名去查只会白花额度再换回一个分不清是"确实没有"
还是"被限流"的空结果。凭据被拒、额度用尽或调用方取消时整条链停下，并把队列里没展开的公司数写进
`uncertain[]`。

`expand_entity` 的引擎阶段按**两类对象**发查询：根域名与单位名。股权阶段新发现的子公司常常只有
单位名没有域名，只查域名的话它们一条引擎查询都发不出去。org 查询的语法每台引擎一个模板
（`fofa org=`、`hunter ip.org=`、`quake org:`、`zoomeye organization=`、`shodan org:`），
DayDayMap 没有 org 类字段、Censys 只有 AS 名（那是网络运营商而不是资产归属方），这两台自动跳过。
**只对已确认的主体查 org**：品牌简称（`needs_resolution`）不上引擎，上游是字符精确匹配，拿简称去查
正是高误报的那一类。org 查询的产出率没有实测过，计划里不预设结论。

`expand_entity` 的回灌由 `recursion_rounds`（配置 `recon.max_recursion_rounds`，默认 0 = 关闭）控制：
每一轮把上一轮资产里新出现的根域名当成新种子再查一轮。每轮只查新域名，不重查已经查过的；各轮共用
同一份引擎查询、HTTP 与资产预算，所以多轮是扩面而不是抬上限。回灌进来的种子在 `subjects[]` 里带
`source: engine_feedback`，让产出一眼看得出哪些种子是顺着结果摸到的。产出有限：引擎返回的主机名
大多归回已经查过的根域，真正的新域名主要来自跨根的证书/org 命中。

只从 `Host` / `URL` 取根域，而且 IP 不参与回灌——引擎在只有 IP、没有主机名时会把 URL 拼成
`scheme://<ip>:<port>`，而归一规则取末两段会把 `203.0.113.10` 变成 `113.10`，那是个查不出任何
东西却会占掉一个根域名配额的假根域。取消、运行期限到了或引擎搜索配额用完，回灌就地停下并在
`uncertain[]` 里说明停在哪，不会把剩下的每一轮都开成一个"查了但没答上来"。

### 搜索通道：服务端不买 SERP，也不发搜索请求

`list_dorks` 下发"查什么"，`record_search_evidence` 收起命中，两者之间那一步——真正发搜索请求——
永远在调用方手里（AI 客户端自带的 websearch，或调用方自己装的搜索类 MCP）。这是一条决定，不是
当前实现状态：本服务不抓 `google.com/search` 或 `github.com/search` 网页、不购买 SERP、不使用合成
UA 或代理轮换去绕搜索引擎，所以代码里不存在"打开某个开关就开始抓网页搜索"的适配器。已有的可查上游
只有测绘引擎（FOFA/Hunter/ZoomEye/Quake/Shodan/Censys/DayDayMap）与走 REST API 的 GitHub。

由此有两条调用方必须遵守的口径：

- **空结果按"不确定"处理。** 后端不支持的算子可能被静默忽略（返回一堆泛结果），也可能让整条查询
  被拒（返回空集），两种情况都不带错误码。`list_dorks` 每条模板的 `operators` 字段声明了它依赖哪些
  算子，本机通道的实测算子支持矩阵写在 [`docs/WEBSEARCH_OPERATORS.md`](WEBSEARCH_OPERATORS.md)。
- **定向查询用上一阶段已确认的具体资产，不要用单位名或品牌简称。** 泛词会把同名无关站点与聚合页
  混进结果；`targeted` 分组的每条 web 模板都含引号精确串，这一点有测试强制。

GitHub 是唯一由服务端直连的搜索通道（`search_github`、`github_rate_limit`）：它走官方 REST API，
不抓网页；代码搜索必须鉴权，配额按账号计，所以"换一个同账号的 token"并不能扩容。

## 标准 MCP

标准 MCP Streamable HTTP 端点为 `/mcp`，由官方 MCP SDK 提供。它从同一个启用 Skill Registry 发布工具描述和 JSON Schema，并将工具调用交给对应 Skill；因此 `/mcp`、Skill REST 与 CLI 共享查询 facade、配额、缓存和引擎执行路径。

`/mcp` 的所有请求要求 `api:execute`；调用 `check_reachability`、主动模式的 `query_assets`（`mode=active/aggressive` 或 `verify_alive=true`，含 `async: true` 异步提交）或启用主动探测工具时的 `expand_entity` 另需 `api:scan`（入队前预检并向异步上下文透传鉴权信息）。`get_task` 按 API Key 归属隔离（`admin` 可读取全部任务）；异步任务池默认最多保留 200 条记录，满容时自动淘汰最早的已完成任务（仅全部槽位均在运行中才拒单），可通过 `mcp.async_timeout_seconds`、`mcp.task_ttl_seconds` 与 `mcp.max_tasks` 调整。客户端应使用支持 Streamable HTTP 的 MCP 客户端连接该端点；工具列表包含当前启用的 Skill。工具执行失败会作为工具结果返回，协议层错误仍由 MCP 传输层处理。

写查询前应先调 `get_engine_info`：它按引擎返回语法速查表（`operators`、`field_format`、`quoting`、`example_simple` / `example_combined` / `example_complex`、`notes`）、`supported_fields`、`strengths`、`rate_limit` 和 `cost_model`，与 `/api/v2/capabilities` 同源。`queries` 要求引擎原生语法，七台互不通用：FOFA / Hunter / ZoomEye 是 `field="value"` 配 `&&` `||`，Quake 是 `field:value` 配 `AND` `/` `OR` `/` `NOT`，Shodan 没有布尔符号、只能用空格并列过滤器并且取反写 `-filter:value`，Censys 用 `host.<字段>: <值>` 与 `and` / `or` / `not`，DayDayMap 用带命名空间的 `field="value"` 配 `&&` `||`。Censys 搜索还要求当前凭据具备 Starter 及以上档位；具体以 `get_engine_info` 返回的能力表为准。`query_assets` 的工具说明与参数说明都直接指向 `get_engine_info`。它只列当前已启用的引擎。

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
