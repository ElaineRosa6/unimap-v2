# 真实引擎集成测试

真实网络测试使用 `integration` build tag，与默认离线测试隔离：

```powershell
$env:UNIMAP_TEST_FOFA_API_KEY="..."
$env:UNIMAP_TEST_FOFA_EMAIL="..."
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

## 2026-08-01 本地验证记录

- 集成测试程序构建和启动成功。
- 五引擎 API Key、FOFA Email 与 FOFA Cookie 环境变量均未配置。
- 六个真实网络子用例均按设计标记 `SKIP`。
- 默认离线测试、竞态检测与静态检查全部通过。
