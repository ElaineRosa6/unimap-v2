# 整改修复指南 — unimap-v2

> 基于 `qa-security-audit` 审计结果整理，并记录 2026-07-23 闭合修复。

## 审计结论摘要

- P0 仅 1 项高复杂度，非安全漏洞。
- API 授权粒度已闭合：`/api/v2` 路由按读、执行、写三类 scope 强制校验。

---

## P0 建议

### 1. `internal/processor/processor.go:110` — `mergeAssetInfo` 复杂度重构

**问题**：函数包含 25 条 `if target.X == "" && source.X != ""` 条件赋值，复杂度踩线 25。逻辑简单但结构性复杂。

**修复方案**：
- 用字段映射 + 循环替换：

```go
func (p *ResultProcessor) mergeAssetInfo(target, source *model.UnifiedAsset) {
    fields := []struct {
        get func(*model.UnifiedAsset) string
        set func(*model.UnifiedAsset, string)
    }{
        {func(a *model.UnifiedAsset) string { return a.Host }, func(a *model.UnifiedAsset, v string) { a.Host = v }},
        {func(a *model.UnifiedAsset) string { return a.URL }, func(a *model.UnifiedAsset, v string) { a.URL = v }},
        // ... 其余字段
    }
    for _, f := range fields {
        tv, sv := f.get(target), f.get(source)
        if tv == "" && sv != "" {
            f.set(target, sv)
        }
    }
}
```

**状态**：已在分叉 `audit-remediation/merge-asset-info-refactor` 中完成修复，构建通过，`go test ./internal/processor/...` 通过。

---

## P1 建议

### 2. `web/api/v2/handlers.go` — 授权粒度审查

**问题**：`/query`、`/query/sync`、`/search`、`/icp/query`、`/pdtools/*` 等路由需要授权范围审查。当前确认有 `apiAuth.RequireAPIKey("")` 中间件，但未验证具体授权粒度。

**状态**：已修复。

**修复内容**：
- 读接口使用 `api:read`：`/quota`、`/engines`、`/capabilities`、`/health`、`/auth/status`、`/pdtools/tools`。
- 执行接口使用 `api:execute`：`/query`、`/query/sync`、`/search`、`/verify`、`/icp/query`、`/pdtools/subfinder`、`/pdtools/naabu`、`/pdtools/httpx`、`/pdtools/nuclei`、`/pdtools/workflow`。
- 写接口使用 `api:write`：`/auth/{engine}/apikey`、`/auth/{engine}/cookies`。
- `admin` 权限仍保留全量访问能力。

**兼容性影响**：
- 只有 API key 但没有权限列表的旧 key 将不能访问这些 `/api/v2` 接口。
- 只有 `api:read` 的 key 不能再执行查询、ICP 查询或 ProjectDiscovery 工具。
- 只有 `api:execute` 的 key 不能再写入引擎 API key 或 cookies。
- 运维侧需要为现有 key 补齐 `api:read`、`api:execute`、`api:write` 或 `admin` scope。

**验证**：
- `go test ./web/api/v2`：通过。
- `go test ./...`：通过。

### 3. 扫描器误报项（无需修复）

| 位置 | 误报原因 |
|---|---|
| `internal/executor/executor.go:143` | `executeParallel` 使用 `sync.WaitGroup` 正确管理 goroutine |
| `web/server.go:182` | 长生命周期 ticker，用于 IP 限流窗口清理，是预期行为 |

---

## 总结

| 优先级 | 数量 | 性质 |
|---|---|---|
| P0 | 1 | 高复杂度，建议重构 |
| P1 | 1 | 授权粒度已闭合 |
| 误报 | 2 | goroutine 场景误报 |

---

*本指南由 qa-security-audit 审计结果生成，仅供整改参考。*
