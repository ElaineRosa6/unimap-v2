# 真实引擎集成测试

真实网络测试使用 `integration` build tag，与默认离线测试隔离：

```powershell
$env:UNIMAP_TEST_FOFA_API_KEY="..."
$env:UNIMAP_TEST_FOFA_EMAIL="..."
$env:UNIMAP_TEST_FOFA_BASE_URL="https://fofa.info" # 第三方兼容 API 可替换，且不要求 Email
$env:UNIMAP_TEST_HUNTER_API_KEY="..."
$env:UNIMAP_TEST_QUAKE_API_KEY="..."
$env:UNIMAP_TEST_SHODAN_API_KEY="..."
$env:UNIMAP_TEST_ZOOMEYE_API_KEY="..."
go test -tags=integration -run '^TestReal' -v ./tests
```

每个 API 测试依次验证：认证、配额读取、引擎原生查询。默认查询只请求一条回环地址结果，也可通过 `UNIMAP_TEST_<ENGINE>_QUERY` 覆盖。

FOFA 浏览器 Cookie 测试：

```powershell
$env:UNIMAP_TEST_FOFA_COOKIES_JSON='[{"name":"fofa_token","value":"...","domain":".fofa.info","path":"/","secure":true,"http_only":true}]'
go test -tags=integration -run '^TestRealFofaBrowserCookieIntegration$' -v ./tests
```

缺少对应凭据时，测试明确标记为 `SKIP`，且不会输出密钥。

凭据读取顺序为：`UNIMAP_TEST_*` 环境变量、标准引擎环境变量（如 `FOFA_API_KEY`）、`UNIMAP_TEST_CONFIG` 指定的私有 YAML、默认私有文件 `configs/config.yaml`。所有来源均只在进程内读取，不回显具体值。

2026-08-01 的 V1 凭据五引擎真实结果见 [`REAL_ENGINE_VERIFICATION_20260801.md`](REAL_ENGINE_VERIFICATION_20260801.md)。

### V1 私有配置复用记录

2026-08-01 使用相邻 V1 工作区中被 Git 忽略的 `configs/config.yaml` 作为 `UNIMAP_TEST_CONFIG` 执行验证：

- 检测到 FOFA、Hunter、ZoomEye、Shodan API Key，以及 Hunter、Quake Cookie；未复制或提交凭据。
- V1 FOFA 使用非官方兼容 API，因此其 API Key 不需要 Email；浏览器 Cookie 仍缺失。Quake 缺少 API Key，因此对应 API/Cookie 用例保持 `SKIP`。
- V2 已使用该第三方端点完成无 Email 认证并成功读取过一次配额；搜索端点一次返回 400，后续直连因当前主机网络策略超时，仍待网络恢复后复验。
- Hunter、Shodan、ZoomEye 已发起真实 HTTPS 请求；当前主机的直连分别表现为超时或套接字策略拦截，Shodan 另一次请求返回 403。
- 验证过程中发现并修复 Hunter 请求错误携带完整查询参数的问题；所有 URL 型错误现统一遮蔽 Key，同时保留 Go error chain。
- Hunter 配额端点已按 V1 当前实现校正为 `/openApi/userInfo?api-key=...`；ZoomEye 配额解析已兼容当前 `plan` 字符串、`resources.search` 与 `quota_info.remain_total_quota` 响应。

## 2026-08-01 初始本地验证记录

- 集成测试程序构建和启动成功。
- 五引擎 API Key、FOFA Email 与 FOFA Cookie 环境变量均未配置。
- 六个真实网络子用例均按设计标记 `SKIP`。
- 默认离线测试、竞态检测与静态检查全部通过。
