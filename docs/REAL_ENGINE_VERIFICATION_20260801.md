# V1 凭据复用：五引擎真实网络验证记录

验证日期：2026-08-01—2026-08-02（Asia/Shanghai）

## 输入与网络

- 凭据来源：`D:\Project\Go_project\unimap\configs\config.yaml`
- 读取方式：`UNIMAP_TEST_CONFIG`，仅进程内加载；未复制、未提交、未回显凭据值。
- 出站代理：系统 WinINET 代理 `http://127.0.0.1:7897`，测试进程通过 `HTTP_PROXY` / `HTTPS_PROXY` 显式使用。
- 代理连通性：TCP 成功；经代理访问外部 HTTPS 根端点得到 HTTP 404，证明 CONNECT/HTTPS 通道可用。

V1 可用材料：FOFA/Hunter/Shodan/ZoomEye API Key，以及已登录 Quake 的 Chrome Extension 会话。Quake 没有 API Key；FOFA 第三方兼容端点不要求 Email，官方端点仍要求 Email。

## 验证命令

```powershell
$env:HTTP_PROXY='http://127.0.0.1:7897'
$env:HTTPS_PROXY='http://127.0.0.1:7897'
$env:NO_PROXY='127.0.0.1,localhost'
$env:UNIMAP_TEST_CONFIG='D:\Project\Go_project\unimap\configs\config.yaml'

go test -tags=integration -run '^TestRealEngineQuotaIntegrations$' -v ./tests
go test -tags=integration -run '^TestRealEngineAPIIntegrations/hunter$' -v ./tests
go test -tags=integration -run '^(TestRealEngineAPIIntegrations|TestRealEngineCookieIntegrations)$' -v ./tests

# 2026-08-02：更新 FOFA Key 后单引擎复验
go test -tags=integration -run '^TestRealEngineAPIIntegrations/fofa$' -v ./tests

# 2026-08-02：使用高命中查询验证非空资产
$env:UNIMAP_TEST_FOFA_QUERY='port="80"'
go test -tags=integration -run '^TestRealEngineAPIIntegrations/fofa$' -count=1 -v ./tests

# 2026-08-02：Hunter 低额度高命中非空复验
$env:UNIMAP_TEST_HUNTER_QUERY='port="80"'
go test -tags=integration -run '^TestRealEngineAPIIntegrations/hunter$' -count=1 -v ./tests
```

首次前两个命令退出码为 `0`；首次全矩阵命令退出码为 `1`，原因是远端账号/会话状态被测试按失败记录。2026-08-02 更新 FOFA Key 后单引擎复验退出码为 `0`，使用 `ip="127.0.0.1"` 的认证探针输出 `total=0 assets=0`；随后使用 `port="80"` 实际复验，字面输出为 `verified engine=fofa total=557213034 assets=1 quota_balance=0`，退出码为 `0`。

Hunter 随后使用同样的高命中、单条结果查询完成复验，字面输出为 `verified engine=hunter total=136579538 assets=1 quota_balance=499`，退出码为 `0`；测试日志只包含统计，不包含资产字段或凭据。

Quake 使用 V1 Web 服务与已登录的可见 Chrome 完成 Extension Bridge 复验：

```text
GET /api/v1/screenshot/bridge/status
ready=true bridge_connected=true extension_online=true live_clients=1

POST /api/v1/query
query=port="80" engines=quake browser_query=true browser_action=capture
browser_query=true browser_action=capture collected_groups=1
collected_assets=10 collected_total=10 browser_error_count=0
```

该请求的外层 HTTP 状态为 `502`，原因仅为 V1 普通 API 查询通道未注册 Quake adapter；同一响应中的独立 Browser/Bridge 通道已返回 10 条结构化资产且没有浏览器错误，因此 Quake 登录会话与真实网络采集判定通过。验证过程未导出或回显浏览器 Cookie。

## 权威结果矩阵

| 引擎 | 凭据通道 | 真实配额/认证 | 真实查询 | 结论 |
|---|---|---|---|---|
| FOFA | 第三方 API Key，无 Email | 成功，余额 `0` | 成功，`port="80"` 返回 `total=557213034 assets=1` | **非空资产完整通过** |
| Hunter | API Key | 成功，非空复验余额 `499` | 成功，`port="80"` 返回 `total=136579538 assets=1` | **非空资产完整通过** |
| Quake | 已登录 Chrome + Extension Bridge | Bridge 在线，`live_clients=1` | 成功，1 组、10 条资产、0 个浏览器错误 | **浏览器通道完整通过**；未导出 Cookie |
| Shodan | API Key | API info 成功，余额 `0` | HTTP 403 | **预期受限**：用户确认当前账户无会员/搜索权限 |
| ZoomEye | API Key | 成功，余额 `3000` | HTTP 402 `credits_insufficient` | **预期受限**：用户确认当前账户无会员，搜索资源积分不足 |

补充结果：Hunter Cookie 请求返回“令牌缺失”，因此以已完整通过的 Hunter API 通道作为该引擎验收通道。

## 本轮发现并修复

1. Hunter 搜索凭据参数由错误的 `api_key` 校正为当前接口要求的 `api-key`。
2. Hunter 搜索响应中的 `consume_quota` / `rest_quota` 同时兼容字符串与数字。
3. Hunter 默认真实查询字段由已失效的 `ip.ip` 校正为 `ip`。
4. Quake 搜索端点由 `/v3/search/service` 校正为 `/v3/search/quake_service`，Cookie 路径同步校正。
5. ZoomEye 搜索由旧的 `GET /host/search` 对齐当前 `POST /v2/search`，使用无填充 Base64URL 查询体，并兼容新响应字段。
6. 所有包含 Key 的请求错误继续输出 `[REDACTED]`。

## 当前验收结论

- FOFA、Hunter 的 API 通道均已取得非空资产证据。
- Quake 的已登录浏览器/Extension Bridge 通道已通过。
- Shodan、ZoomEye 已完成真实认证与远端错误语义验证；搜索受限与用户声明的非会员账户状态一致。
- 若后续购买 Shodan/ZoomEye 会员或搜索额度，可重复上述集成测试，把两项从“预期受限”升级为“完整搜索通过”；这不影响当前版本对无会员账号的错误处理验收。

五引擎均已获得真实网络证据，本轮无需继续提供账号材料。
