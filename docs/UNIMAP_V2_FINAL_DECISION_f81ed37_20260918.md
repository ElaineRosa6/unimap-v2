# UniMap v2：下一轮最终决议与代码复核依据

**复核日期：2026-09-18**  
**审查基线：`f81ed37f91b16e670ce882346079ff839594f7cf`**  
**仓库：`ElaineRosa6/unimap-v2`**  
**本地分支：`stabilize/20260918`**

## 1. 结论与适用范围

下一轮改为一次有明确停止条件的“可信查询与多凭据”交付，不按原计划直接同时铺开七引擎、完整实体扩展、Google 搜索和股权数据。

执行次序：

**A. 修复验证与发布门禁 → B. 修复查询语义、分页及结果证据 → C. 多凭据池。**

完成 A–C 后停止，形成独立候选版本并进行验收。完整 `recon_entity` 属于后续独立交付；其输入、输出与复用边界本文件已经确定，不在本轮混入未经实现的“可恢复全量枚举”承诺。

这是基于实际代码对前面建议的修订，不是新增一轮泛化精简。已经完成的健康状态、四技能输出通道、logger 初始化、浏览器遗留清理与参考资料忽略规则不重做。

本文件针对上述 SHA；源码变化后，应检查相关 diff 再继续使用。前文几版没有绑定源码的决议及相互矛盾的默认预算，不再作为当前执行依据。

## 2. 本次访问与验证记录

通过已上线的 Desktop Commander Remote MCP 读取：

```text
D:\Project\Go_project\unimap-v2
origin = https://github.com/ElaineRosa6/unimap-v2.git
HEAD   = f81ed37f91b16e670ce882346079ff839594f7cf
branch = stabilize/20260918
```

本机 Git 的只读 `git ls-remote --heads origin` 确认：

```text
refs/heads/stabilize/20260918 = f81ed37f91b16e670ce882346079ff839594f7cf
refs/heads/main              = a6355d59806e4566e2ad34083112c422d99d665e
```

这证明所审查本地提交与远端该分支一致，不代表 GitHub 连接器的权限问题已经解决，也不代表其他分支均已审查。开始及结束时，原工作区均干净。

隔离副本：

```text
C:\Users\ljw\AppData\Local\Temp\unimap-review-f81ed37-56e758bb
```

使用 `git clone --local --no-hardlinks --single-branch --branch stabilize/20260918` 创建。未复制用户私有配置及未跟踪运行数据。项目内实际工具链为 Go 1.25.7 / windows/amd64。

| 验证 | 本次实际结果 |
|---|---|
| `go build ./...` | 退出码 0 |
| `go vet ./...` | 退出码 0 |
| `go test -json -count=1 -timeout=120s ./...` | 退出码 0；277 个顶层测试通过、6 个顶层测试跳过；包含子测试共 498 个 pass 事件、0 个 fail 事件 |
| `CGO_ENABLED=1 go test -race -count=1 -timeout=180s ./...` | **退出码 1**；ICP 测试辅助函数出现数据竞争 |
| 临时诊断程序 `go run ./_review` | 退出码 0；复现下文记录的当前行为 |
| 原项目状态 | 干净；未修改源码、配置，未提交、推送或合并 |

普通测试未加 `integration` 构建标签；本次没有调用真实测绘账户、没有访问真实 ICP 查询上游，没有执行外部资产探测。复核只使用内存假适配器、httptest 本地服务与已取消的 loopback 连接上下文。依赖下载与 Git 远端查询不属于业务数据查询。

6 个跳过的顶层测试为 Windows 环境下的 `TestSync`，以及未配置 `UNIMAP_SERVER_URL` 的 5 个 AI/服务联调用例。竞态失败不能被普通测试通过抵消。

临时验证日志保留在隔离副本：`review-tests.jsonl`、`review-race.txt`、`review-probes.txt`；诊断程序位于 `_review/main.go` 和 `_review/quota.go`。这些不在原项目中。

## 3. 已完成事项：从待办中关闭

| 事项 | 已核实依据 |
|---|---|
| 稳定化改动已提交 | `c2038c7 → ed8b6ab → 48ffcac → 1af6f3e → b2a0418 → eed80db`，之后是规划与忽略规则提交 |
| 健康状态不再只看对象非空 | `internal/runtime/runtime.go:114–123` 汇总本地组件状态；`web/server.go:294–307` 使用组件状态 |
| 输出 Schema 与 MCP 结构化返回已经接通 | `internal/mcpserver/server.go:62–63,87–89`；`internal/skill/descriptor.go:26–32` |
| logger 初始化已经接上 | `cmd/unimap-web/main.go:28` |
| 浏览器登录遗留已删除 | 与 main 的 diff 及当前跟踪文件列表确认 |
| 参考 Skills 与 pyghidra 目录已经忽略 | `f81ed37` 与本次 `git check-ignore` 确认 |

但“输出通道已接通”不等于每条语义都正确，“稳定化已提交”也不等于当前可以直接发布。后面的发现针对剩余问题，不否定已完成工作。

## 4. 影响下一轮顺序的真实发现

### F1：race 检测失败，位置在测试辅助函数

`internal/icp/client_test.go:25`：httptest handler 并发向共享切片执行 `append`，没有同步。现有 `TestSearchDeduplicatesTypesPreservingOrder` 在本次 race 运行中失败。

这次证据定位的是测试记录器；不能扩大为“已证实生产 ICP 客户端有同一处竞态”。应改成并发安全的请求记录器，读取时返回受保护的快照，然后重跑完整 race 测试。

### F2：CI 仍引用已删除扩展，发布门禁也需收口

`.github/workflows/ci.yml:117` 仍保留 `extension-scripts`；其中 Node 检查对象为已经不存在的 `tools/extension-screenshot/src/*.js`。当前目录实际不存在。

同文件 `:75` 中两个系统矩阵任务上传同名 `coverage`，与 upload-artifact v4 不能跨任务写入同名 artifact 的要求冲突。[外部依据 1]

同文件 `:163` 的 Docker job 只依赖 `[test, lint, security]`，不包含 extension-scripts；`:191` 在 main/master push 时发布 `latest`。因此，不能把“合并稳定分支”默认为一个没有发布副作用的操作。

本次没有执行 GitHub Actions 或 Docker；以上是工作流静态检查结果，不声称已观察到远端某次 CI 失败或镜像发布。

### F3：ICP 空结果契约与已有实测材料冲突

`internal/skill/icp.go:93,118` 把无 error 的空结果描述为确定没有匹配。附件 `GAP_ANALYSIS_20260918.md` 第 47–56 行却记录：上游限流/验证码失败可能产生 200 空列表，而且无法可靠区分真实无结果。

现有客户端 `searchOne` 只能解释收到的响应；缺乏上游原因时，既不能断言无备案，也不能断言一定限流。应在契约和逐类型结果中表达不确定性，而非给错误解释换个措辞。

### F4：FOFA 配额接口 503 被误报为额度耗尽——已本地复现

`internal/engine/fofa.go:348–399` 的 GetQuota 没有检查该次 HTTP 状态；失败响应可能落入默认零值。

在 httptest 上游只返回 503 的条件下，本次实际得到：

```text
GetQuota error_returned = false
has_api_key            = true
api_key_balance        = 0
查询管线 reported_errors = ["fofa: engine fofa quota exhausted"]
```

`internal/executor/executor.go:215` 随后把这个零值短路成额度耗尽。`internal/engine/shodan.go:288` 还明确在非 200 时返回无错误的零余额状态，属于同类需要修正的分支。

因此必须先区分“余额已知为零”和“余额未知/查询失败”，再开发自动换 Key。否则上游故障会被放大成错误的全池轮换。

### F5：分页、请求条数、最终截断并非一个正确贯通的契约

`internal/executor/executor.go:228` 固定 `Page: 1`；`service.QueryRequest` 没有 page/cursor。适配器自己的 SearchResult 有 Total，但 Executor 没有保留它。

`internal/skill/skill.go:131–135` 将 `max_assets` 实际当成 PageSize；Executor 没有把其 MaxAssets 传给 SearchOptions。FOFA/Hunter 使用 PageSize，Quake/ZoomEye 的 API 实现却使用 MaxAssets 的默认 100 生成 size/pagesize。因此，不能说“设一个 max_assets 就控制了所有引擎的请求量”。

本次假适配器复核：上游 total=1234、返回 2 条；请求最终 MaxAssets=1。观察到：

```text
adapter received Page     = 1
adapter received MaxAssets= 0
response total_count      = 1
engine_stats.probe        = 2
upstream total 1234 未出现在返回值里
没有可继续分页/截断原因的元数据
```

`total_count=1` 本身可以正确表示当前返回条数；问题是缺少上游总数、分页及完整度，调用方不能据此知道是否查完。

### F6：任务“成功”和业务“成功”没有区分；不存在持久断点

`internal/service/async_query.go:110` 仅因 Execute 的 Go error 为 nil 就设 succeeded。但当前 Executor 将逐引擎失败放在 Errors，通常仍返回 nil error。

本次用不存在的引擎复现：

```text
status             = succeeded
engine_error_count = 1
task_error         = ""
```

该行为不能简单改成“零结果一律失败”，应分成功空结果、部分成功、全部来源失败。

`async_query.go:47` 中任务只在 map；新建 Manager 后旧 task ID 不可用。`result_store.go:26` 的接口只是 Save 最终查询快照，不保存执行阶段、页码、预算或恢复状态。任务管理器重建的本地复核与这个实现一致；本次没有声称进行了完整服务器进程崩溃实验。

### F7：现有去重模型会丢实体扩展需要的域名证据——已本地复现

`internal/processor/processor.go:95` 的 key 只有 IP 和 Port。诊断输入：

```text
a.example.test，IP为空，Port=0
b.example.test，IP为空，Port=0
```

两个输入输出仅一条，保留 a.example.test。同 IP:443 的两个不同 Host 也只保留一条、一个主 Host。

对端点聚合而言同 IP:port 合并可能是既定选择；但不能未经改造就用它保存主体、域名、证书关联。`internal/engine/zoomeye.go` 的解析器也接受仅有 Hostname/Domain 的结果，故这并非只在全新模块才可能遇到的形态。

`processor.calculateLevel` 的 L0–L3 基于来源数量与端口验证，不是企业资产归属置信度。不能拿 L3 表示“属于该公司”。

### F8：取消被端口验证器当成 closed——已本地复现

`internal/verifier/port.go:149–163` 把所有 dial 错误归为 closed。向 Verify 传入已经取消的 context，本次返回 `closed`，而不是 canceled/unknown。

另有静态风险：Executor `:108` 写共享 verifier.Mode，而 verifier 实际没有按 Mode 实施不同的探测路径。本次没有用专门的并发负载证明该字段的生产竞态，不把静态风险写成已复现缺陷。

## 5. 批准的下一轮范围与验收门槛

### A：验证门禁和发布控制

1. 修复 F1 的并发测试记录器，不用关闭 race 或跳过该测试掩盖问题。
2. 删除过期 extension-scripts job；coverage artifact 按系统唯一命名。
3. 明确所有必需验证任务的依赖关系；将 `latest` 发布置于显式发布门禁，不因合并源码就默认认定发布获准。
4. 在当前稳定分支的后续修复分支提交；先形成指向 main 的 PR，再依据验证结果决定合并。本次决议不是自动合并、推送或发布的执行授权。

通过标准：干净检出 build、vet、普通测试与 race 通过；CI 不再引用已删文件；发布条件明确。没有真实 Docker 运行证据时，继续标记 Docker 未验证。

### B：可信查询底座

**ICP：**

- 保留现有 Search 入口、四技能传输及结果分组。
- 输入材料改为完整主体名、根域名、主备案号；不把模型猜测的品牌映射当事实。
- 默认 page_size 保持 20。当前适配器上限调整为 40，沿用现有 normalizePaging 的 clamp 兼容方式，返回实际 page_size；建议新增 requested_page_size/调整提示。不得直接把旧的 41–100 输入改为 400。
- 依据是本仓库现有兼容行为和 TestSearchCapsPageSize（client_test.go:136–149），而非宣称所有 ICP 接口永远限制 40。
- 每次翻页须使用同一有效 page_size；添加跨页无重叠、无漏页、异常空页不能假装结束的测试。
- 共用客户端的并发类型与并发请求应服从同一个上游限流器；限流、超时、取消可区分，信息不足时返回 empty_unverified。

**测绘查询：**

- 增加明确的 per-engine page/continuation 和上游总数、returned_count、has_more/unknown、truncated、停止原因。
- 旧查询默认仍只取一页，不把兼容查询偷偷改成无限自动分页。
- 区分 page_size 与最终 max_results；旧 Skill max_assets 的原语义保留并注明别名/迁移规则。修复各适配器实际请求大小不一致，而非仅向结构体多塞一个字段。
- 分页信息进入缓存 key；凭据组或数据权限版本变化时，相关缓存失效或更换命名空间，避免换账号后沿用旧权限下的结果。
- 上游总数/消耗未知使用显式未知值；代码中硬编码的 CostModel 和 len(assets) 计算值不能冒充账单扣费。

**结果与任务：**

- 建立统一执行 outcome：至少区分 succeeded、partial、failed、canceled、timed_out；保留旧 errors 字段和旧传输返回兼容，不把空结果判失败。
- AsyncQueryManager 基于 outcome 更新状态；失败、超时和取消时保留已有结果/来源状态，不只留下一个空任务。
- 修复 domain-only 记录静默合并；为共享端点保存域名/来源证据，不靠修改全仓为一个新模型解决。
- 取消产生的端口验证状态不得当 closed 证据，补精确回归测试。
- 完整持久断点不在此阶段宣称已具备；文档准确说明现有任务是内存任务。

通过标准：F3–F8 对应的行为回归测试通过；成功空结果、全部失败、部分失败、超时和未知额度在 REST/Skill/MCP 下语义一致；新增/修改返回样本进行真实 Schema 校验，不仅检查顶层字段存在。

### C：多凭据池

不是简单把 api_key 改成字符串列表。实际改动范围：config → runtime → credentials.Store/Manager → 每引擎池适配器 → 配额和查询路径 → 相关 API/测试。

- 用带稳定 credential_id 的凭据对象容纳 Key、FOFA Email、可选账号/组织或 quota_group；保留现有 Cookie 认证路径，不在这一轮重写浏览器功能。
- 旧单凭据配置、加密存储和旧更新接口可以继续使用；旧接口作用于约定的 legacy 槽位，不悄悄删除其他池成员。
- 对旧 map[engine]Record 存储做有测试的兼容读取与迁移，继续加密、原子写入；先可回滚再更换格式。
- 固定配置顺序选择；跳过已确认失效/冷却中的项，记住当前可用项。不做权重或余额智能调度。
- 单项失效不让整个引擎熔断；共享账户/组织额度或未知范围限流不允许通过轮换无限尝试。
- 先完成错误分类，再换 Key。401/403/429 不跨供应商使用一个机械规则；查询错误、权限问题、额度不足、限流、网络/上游错误分开。
- 每个逻辑操作的重试和换 Key 使用同一尝试预算；等待/配额查询贯通调用 context。`runtime.go:218` 当前以 Background 查询配额的路径要一起调整。
- 不能先用第一把 Key 的余额把整个请求短路，再期望 Search 内的池去救场。
- 池更新采用完整状态快照；请求使用已取得的凭据版本，避免换 Key 时把当前认证、计费记录或错误归到另一把 Key。

通过标准：至少 3 凭据顺序切换、坏 Key→正常 Key、共享限流、未知余额、403 无权限、503 上游失败、热更新与并发访问、过期槽位不影响其他成员、旧加密记录加载与回滚全部有测试；全仓 race 再次通过。

## 6. 完整实体扩展：边界已定，但不提前宣布实现

原 PLAN 要求所有能力都穿过 Skill→V2QueryService→Executor；当前代码并不如此：`runtime.go:142` 已把 ICP 客户端直接接给 ICPSkill。并且 F7 证明端点去重模型不能承载全部实体证据。

后续采用小型 ReconService 编排：

```text
ReconSkill → ReconService
              ├─ ICP Client：主体/备案记录
              ├─ 可选证书透明度来源、DNS 解析
              ├─ V2QueryService → Executor：原生测绘查询
              └─ ReconStore：主体、域名、证据、阶段与预算
```

保留查询引擎原有执行链，不把域名和主体伪装成 IP:port 资产。也不新增通用 UQL、内置 LLM、插件系统或分布式调度框架。

第一版输入支持已确认完整单位名、根域名和带来源的 JSON/CSV 主体名单。仅有品牌简称时标 needs_resolution。名称、证据、来源日期、直接/间接关系、持股比例原值分别保存；对“51%”和“>51%”不静默混用。持股关系不能自动扩充主动测试授权范围。

先通过确定主体→ICP/域名种子→有限来源查询→证据汇总交付薄片。完整证书/icon/title 回灌、跨集团扩展后置。

在宣布“可恢复”前，必须持久保存任务版本、输入、当前阶段、逐来源页码/游标、已完成操作、候选集合、证据及累计预算；进程重启后从断点继续。未知是否已被远端计费的请求应记录为不确定消耗；不能承诺远端调用 exactly-once。恢复不可自动清零已用预算。

## 7. 六个原待决事项

| 项目 | 最终选择 |
|---|---|
| Censys / DayDayMap | 不阻塞本轮 A–C。后续正式 API 适配；有凭据和权限才做线上验收。Censys 按当前 PAT/组织权限设计，不能直接照抄旧 ID/Secret；DayDayMap 在正式协议和授权确认前保持待验证，不假装已接通 |
| 多 Key 顺序 | 固定配置顺序 + 状态记忆 + 冷却；不是轮询耗尽所有凭据，也不是权重调度 |
| crt.sh | 批准后续作为可关闭来源；默认不开启未获准向第三方披露种子的任务。本轮不依赖它、不主动调用它 |
| 任务上限 | 使用下述首版保守试运行配置，待 B 的真实请求/分页计量完成后生效；不能拿现有 MaxAssets 当成本预算 |
| Google 数据源 | 本轮不实现。撤销新接 CSE；后续只验证一个可替换的 SerpAPI 适配器，不同时铺多家，不自建 Google 抓取 |
| 股权采购 | 新增采购预算 0；先外部名单输入，付费企业 API 后置；不自动充值、不无限消耗现有积分 |

外部事实核对：Google 官方已关闭 Custom Search JSON API 新客户接入，现有客户迁移期限为 2027-01-01。[外部依据 2] Censys 当前 API 使用 PAT，组织 ID 影响权限和计费；Free 账户的已知资产详情查询权限不等于搜索权限。[外部依据 3]

### 后续 Recon 首版试运行配置（建议，不是性能实测结论）

| 控制项 | 默认值 |
|---|---:|
| 同时运行 Recon 任务 | 1 |
| 单任务已确认主体 | 1 |
| ICP 总分页请求 | 最多 5 页，默认 20 条，可显式选择至多 40 条 |
| 进入后续扩展的根域名 | 最多 20 个 |
| 去重候选域名/主机名 | 1,000 条 |
| 服务资产结果 | 2,000 条 |
| 外部 HTTP 请求总数 | 100 次，含鉴权、配额、分页、失败尝试与重试 |
| 测绘搜索请求 | 总预算内最多 20 次 |
| DNS 实际发送 | 1,000 次，重试也计数 |
| 回灌 | 0 轮；第一版不做自动递归发现 |
| 单次运行期限 | 600 秒；各来源仍有更短单次超时 |
| ICP 同上游并发/间隔 | 并发 1；初始间隔至少 2 秒，遇限流继续退避 |
| 主动端口/服务/漏洞验证 | 默认关闭 |

这组数字只用于后续小规模试运行，替代之前反复变化的草案数字；并不保证覆盖大型集团。达到任何限制时返回部分结果、原因和剩余工作，不把截断视为全量完成。付费积分还需提供方实际额度约束；HTTP 次数不能保证货币成本。

## 8. 停止条件与交付物

本轮 A–C 完成即停止；不自动延长为完整 Recon、新引擎、Google 或股权平台开发。

交付：独立提交、绑定最终 SHA 的 build/vet/test/race 结果、错误分类与兼容性说明、分页与完整度样例、多凭据迁移/回滚测试、未验证项。真实引擎、Docker、其他操作系统运行没有执行就继续写“未验证”。

如果任一关键契约或迁移测试未通过，先修该项，不以增加数据源来掩盖。最终目标是让现有查询能够可靠说明“查到了什么、哪里没查完、为什么失败、这次实际请求了多少”，而不是用更多功能制造更难解释的输出。

## 外部依据（2026-09-18 核对）

1. actions/upload-artifact 官方 README，“Not Uploading to the Same Artifact”：https://github.com/actions/upload-artifact#not-uploading-to-the-same-artifact
2. Google Custom Search JSON API 官方概览：https://developers.google.com/custom-search/v1/overview
3. Censys API 官方入门、认证与权限：https://docs.censys.com/reference/get-started

## 所结合的用户材料

- `Pasted text.txt`：早期代码概况与稳定化待办；已经完成的条目以 f81ed37 的代码与提交为准。
- `Pasted text(1).txt`：1b2407b 规划提交与能力目标；参考目录状态已被后续 f81ed37 更新。
- `GAP_ANALYSIS_20260918.md`：ICP 输入/分页/限流实测记录及能力缺口；本次没有把附件实验冒充为重新调用真实上游所得。
- `PLAN_NEXT_20260918.md`：原 P0–P4 与六个待决事项；本文件基于代码检查修订其顺序与架构前提。

所有代码行号均针对 f81ed37；命令输出来自本次 Desktop Commander 调用。此文是实施决议与复核记录，不是已完成修复或已部署声明。
