# V1 凭据复用：五引擎真实网络验证记录

验证日期：2026-08-01（Asia/Shanghai）

## 输入与网络

- 凭据来源：`D:\Project\Go_project\unimap\configs\config.yaml`
- 读取方式：`UNIMAP_TEST_CONFIG`，仅进程内加载；未复制、未提交、未回显凭据值。
- 出站代理：系统 WinINET 代理 `http://127.0.0.1:7897`，测试进程通过 `HTTP_PROXY` / `HTTPS_PROXY` 显式使用。
- 代理连通性：TCP 成功；经代理访问外部 HTTPS 根端点得到 HTTP 404，证明 CONNECT/HTTPS 通道可用。

V1 可用材料：FOFA/Hunter/Shodan/ZoomEye API Key，Hunter/Quake Cookie。Quake 没有 API Key，FOFA 没有 Email（其 API 为第三方兼容端点，不要求 Email）。

## 验证命令

```powershell
$env:HTTP_PROXY='http://127.0.0.1:7897'
$env:HTTPS_PROXY='http://127.0.0.1:7897'
$env:NO_PROXY='127.0.0.1,localhost'
$env:UNIMAP_TEST_CONFIG='D:\Project\Go_project\unimap\configs\config.yaml'

go test -tags=integration -run '^TestRealEngineQuotaIntegrations$' -v ./tests
go test -tags=integration -run '^TestRealEngineAPIIntegrations/hunter$' -v ./tests
go test -tags=integration -run '^(TestRealEngineAPIIntegrations|TestRealEngineCookieIntegrations)$' -v ./tests
```

前两个命令退出码为 `0`；全矩阵命令退出码为 `1`，原因是远端账号/会话状态被测试按失败记录。

## 权威结果矩阵

| 引擎 | 凭据通道 | 真实配额/认证 | 真实查询 | 结论 |
|---|---|---|---|---|
| FOFA | 第三方 API Key，无 Email | 配额端点成功，余额 `0` | HTTP 400：API Key 不存在或已过期 | 端点与无 Email 流程已验证；V1 Key 需轮换 |
| Hunter | API Key | 成功，最终复验余额 `496` | 成功，`total=0 assets=0` | **完整通过** |
| Quake | Cookie | 本地 Cookie 认证构造成功 | HTTP 401，跳转 `/quake/login` | V1 Cookie 登录态已过期；需刷新 Cookie 或提供 API Key |
| Shodan | API Key | API info 成功，余额 `0` | HTTP 403 | Key 有效但当前账户无搜索额度/权限 |
| ZoomEye | API Key | 成功，余额 `3000` | HTTP 402 `credits_insufficient` | 账号总配额可读，但搜索资源积分不足 |

补充结果：Hunter Cookie 请求返回“令牌缺失”，因此以已完整通过的 Hunter API 通道作为该引擎验收通道。

## 本轮发现并修复

1. Hunter 搜索凭据参数由错误的 `api_key` 校正为当前接口要求的 `api-key`。
2. Hunter 搜索响应中的 `consume_quota` / `rest_quota` 同时兼容字符串与数字。
3. Hunter 默认真实查询字段由已失效的 `ip.ip` 校正为 `ip`。
4. Quake 搜索端点由 `/v3/search/service` 校正为 `/v3/search/quake_service`，Cookie 路径同步校正。
5. ZoomEye 搜索由旧的 `GET /host/search` 对齐当前 `POST /v2/search`，使用无填充 Base64URL 查询体，并兼容新响应字段。
6. 所有包含 Key 的请求错误继续输出 `[REDACTED]`。

## 完全绿色所需账号动作

- FOFA：轮换第三方 API Key。
- Quake：刷新登录 Cookie，或配置 API Key。
- Shodan：补充搜索额度/会员权限。
- ZoomEye：补充可用于搜索的 resource credits。

上述动作完成后，直接重复“验证命令”即可生成最终全绿记录。
