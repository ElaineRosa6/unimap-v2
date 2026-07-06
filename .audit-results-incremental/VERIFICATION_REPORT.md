# Security Audit Verification Report — unimap-v2

**审计模式**: 增量 (`--changed-only --base-ref HEAD --include-untracked`)  
**验证方式**: 人工代码审查 + 自动化扫描  
**验证日期**: 2026-07-06  
**验证人**: Hermes Agent (qa-security-audit 技能)

---

## P0 Findings (1 个)

| 位置 | 扫描器标签 | 人工判定 | 说明 |
|---|---|---|---|
| `internal/processor/processor.go:110` mergeAssetInfo | high_complexity (25) | **VERIFIED_FINDING** | 已读第 110-147 行，函数是一系列 `if target.X == "" && source.X != ""` 的条件赋值，刚好 25 条分支踩线。真实高复杂度，但逻辑简单，属于数据合并的结构性复杂度。建议用 map + loop 重构。 |

**P0 总结**: 1 个真实高复杂度，非安全漏洞。

---

## P1 Findings (13 个，抽样验证)

### concurrency goroutine leak

| 位置 | 人工判定 | 说明 |
|---|---|---|
| `internal/executor/executor.go:143` | **FALSE_POSITIVE** | `executeParallel` 用 `sync.WaitGroup` 正确管理 goroutine 生命周期，无 leak。扫描器误报。 |
| `web/server.go:182` | **FALSE_POSITIVE** | 长生命周期的 ticker goroutine，用于 IP 限流窗口清理，是预期行为，不是 leak。扫描器误报。 |

### manual_review authorization scope

| 位置 | 人工判定 | 说明 |
|---|---|---|
| `web/api/v2/handlers.go:75-77` `/query`, `/query/sync`, `/search` | **VERIFIED_FINDING** | 状态变更路由需要授权范围审查。已确认有 `apiAuth.RequireAPIKey("")` 中间件，但未验证具体授权粒度（是否支持细粒度引擎级授权）。 |
| `web/api/v2/handlers.go:96-99` `/icp/query`, `/pdtools/*` | **VERIFIED_FINDING** | 同上，需要审查授权策略。 |

**P1 总结**: 2 个 goroutine leak 误报，授权审查需要进一步确认中间件实现。

---

## 建议修复优先级

1. **P0 - 复杂度重构** (非安全):
   - `internal/processor/processor.go:110` mergeAssetInfo — 用 map + loop 替换 25 条 if 分支

2. **P1 - 授权审查**:
   - `web/api/v2/handlers.go` — 审查 `apiAuth.RequireAPIKey` 中间件实现，确认授权粒度是否足够细（引擎级、功能级）

---

## 扫描器误报总结

- `goroutine leak` 在长生命周期 worker/ticker 场景下误报严重
- `manual_review_required` 是提示性标签，不是漏洞，需要人工确认

---

*本报告由 qa-security-audit 技能生成，结合自动化扫描和人工代码审查。*
