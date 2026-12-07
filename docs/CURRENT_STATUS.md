# UniMap v2 当前工程状态

> 核对日期：2026-12-07（Asia/Shanghai）。本文件只保留当前工程基线、验证边界与尚待推进项；按日期记录的完整演进历史见 [CHANGELOG.md](CHANGELOG.md)。

## 当前基线

- **分支与版本**：`main`（已同步推送 `origin/main`），Go `1.26.11`（`go.mod`、`Dockerfile`、`tests/release_artifacts_test.go` 一致）。
- **引擎能力**：7 台空间搜索引擎（`fofa`、`hunter`、`zoomeye`、`quake`、`shodan`、`censys`、`daydaymap`），共享 `internal/engine/base.go` 与统一结果/正文（4096 B）/Banner 提取。
- **执行与 MCP/Skill 暴露面**：14 个 Skill（`query_assets`、`check_quota`、`get_engine_info`、`query_icp`、`check_reachability`、`query_company`、`fetch_company_page`、`parse_company_search`、`list_dorks`、`record_search_evidence`、`search_github`、`github_rate_limit`、`expand_entity`、`self_check`）+ 1 个 MCP 内置工具 `get_task`。
- **PDTools**：支持 8 种工具检测与管理（`subfinder`、`naabu`、`httpx`、`nuclei`、`dnsx`、`tlsx`、`mapcidr`、`cdncheck`）及 5 条主动扫描路由（需 `api:scan` 与非空 `scope`）。
- **权限与安全边界**：API Key 权限分为 `api:read`、`api:execute`、`api:scan`、`api:write`、`admin`；`/verify`、`/reachability/check`、`/pdtools/*`、`check_reachability`、主动模式查询与启用主动探测工具时的 `expand_entity` 均强制 `api:scan`；SSRF 防护统一收敛至 `internal/verifier/port.go`，默认拦截私网、回环、链路本地、CGNAT、ULA 与保留网段。
- **可配置上限**：支持 `web.cors.exposed_headers`、`mcp.{async_timeout_seconds,task_ttl_seconds,max_tasks}`（默认 `600`/`1800`/`200`）、`pdtools.max_output_bytes`（默认 10 MiB）与 `recon.external_sources.crt_sh.max_names`。

## 验证状态与边界

- **本地代码门禁**：`gofmt`、`go mod verify`、`go vet ./...`、`go build ./...`、`golangci-lint run ./...`（0 问题）及 `go test -race -p 4 -count=1 ./...`（30 个含测试包全绿）于最近一次代码变更后全部通过。
- **未覆盖边界**：
  - 本机未安装 Docker Engine，最新 `Go 1.26.11` 修订尚未在本机运行 `scripts/verify-docker.ps1`/`.sh` 或容器实机复验。
  - 真实空间搜索引擎上游响应正文/Banner 与指纹字段（Hunter/ZoomEye/Shodan/Censys）受限于当前缺少有效付费凭据，尚未完成线上实测捕获。

## 当前开放待办

1. **真实报文取证**：在获得有效账号凭据后，实测抓包确认 Hunter / ZoomEye / Shodan / Censys 在搜索响应中的正文、Banner 与指纹实际下发情况（详见 [ENGINE_FINGERPRINT_FIELDS.md](ENGINE_FINGERPRINT_FIELDS.md)）。
2. **Quake 筛选字段核实**：实测确认 Quake 上游是否接受 `favicon_hash` 作为检索筛选字段，并同步更新能力表。
3. **跨引擎指纹归一化决策**：`FOFA` / `Quake` / `ZoomEye` / `Shodan` 的图标哈希同属 32 位有符号 `mmh3-of-base64`，`DayDayMap` 为 MD5、`Censys` 为 SHA256；待确定是否在 `Correlate` 阶段开启同族值直接比较。
4. **目标环境容器复验**：在具备 Docker 的宿主或云端环境中复跑容器构建与 `verify-docker` 验收脚本。

## 相关文档入口

- [README.md](../README.md) · [USAGE_GUIDE.md](USAGE_GUIDE.md) · [API.md](API.md) · [ARCHITECTURE.md](ARCHITECTURE.md)
- [CHANGELOG.md](CHANGELOG.md) · [ENGINE_FINGERPRINT_FIELDS.md](ENGINE_FINGERPRINT_FIELDS.md) · [REAL_ENGINE_INTEGRATION.md](REAL_ENGINE_INTEGRATION.md) · [WEBSEARCH_OPERATORS.md](WEBSEARCH_OPERATORS.md)
