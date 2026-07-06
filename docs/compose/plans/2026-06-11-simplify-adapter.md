# 简化适配器体系 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use compose:subagent (recommended) or compose:execute to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 移除 UQL 翻译层，简化适配器接口，AI Agent 直接生成引擎原生查询

**Architecture:** 删除 `Translate` 方法和 `TranslateQuery` 编排逻辑，适配器只负责执行搜索和标准化结果

**Tech Stack:** Go 1.22+, REST API adapters

---

## 文件变更映射

| 操作 | 文件 |
|------|------|
| 修改 | `internal/adapter/adapter.go` - 移除 Translate 方法 |
| 修改 | `internal/adapter/orchestrator.go` - 移除 TranslateQuery 方法 |
| 修改 | `internal/adapter/fofa.go` - 移除 Translate 实现 |
| 修改 | `internal/adapter/hunter.go` - 移除 Translate 实现 |
| 修改 | `internal/adapter/quake.go` - 移除 Translate 实现 |
| 修改 | `internal/adapter/zoomeye.go` - 移除 Translate 实现 |
| 修改 | `internal/adapter/shodan.go` - 移除 Translate 实现 |
| 修改 | `internal/service/unified_service.go` - 更新 Query 方法 |
| 修改 | `internal/plugin/plugin.go` - 更新 EnginePlugin 接口 |
| 删除 | `internal/core/unimap/parser.go` - UQL 解析器 |
| 删除 | `internal/core/unimap/parser_test.go` |
| 删除 | `internal/core/unimap/merger.go` - 结果合并器 |
| 删除 | `internal/core/unimap/merger_test.go` |

---

### Task 1: 简化 adapter.EngineAdapter 接口

**Files:**
- Modify: `internal/adapter/adapter.go`

- [ ] **Step 1: 移除 Translate 方法**

```go
// internal/adapter/adapter.go
package adapter

import (
	"github.com/ElaineRosa6/unimap-v2/internal/model"
)

// EngineAdapter 引擎适配器接口
type EngineAdapter interface {
	// Name 返回引擎标识
	Name() string

	// Search 执行搜索并返回原生结果
	Search(query string, page, pageSize int) (*model.EngineResult, error)

	// Normalize 将原生结果映射到统一资产模型
	Normalize(raw *model.EngineResult) ([]model.UnifiedAsset, error)

	// GetQuota 获取引擎配额信息
	GetQuota() (*model.QuotaInfo, error)

	// IsWebOnly 检查是否为 Web-only 模式
	IsWebOnly() bool
}
```

- [ ] **Step 2: 验证编译**

Run: `go build ./internal/adapter/...`
Expected: 编译错误（其他文件还在调用 Translate）

---

### Task 2: 移除 Orchestrator 中的 TranslateQuery 方法

**Files:**
- Modify: `internal/adapter/orchestrator.go:338-387`

- [ ] **Step 1: 删除 TranslateQuery 方法**

删除 `orchestrator.go` 中的 `TranslateQuery` 方法（第 338-387 行）

- [ ] **Step 2: 更新 SearchEnginesWithContext 签名**

修改 `SearchEnginesWithContext` 接受 `[]model.EngineQuery` 参数（已经是这样，无需改动）

---

### Task 3: 移除各适配器的 Translate 实现

**Files:**
- Modify: `internal/adapter/fofa.go`
- Modify: `internal/adapter/hunter.go`
- Modify: `internal/adapter/quake.go`
- Modify: `internal/adapter/zoomeye.go`
- Modify: `internal/adapter/shodan.go`

- [ ] **Step 1: 从 fofa.go 移除 Translate 方法**

删除 `Translate` 和 `translateNode` 方法

- [ ] **Step 2: 从 hunter.go 移除 Translate 方法**

- [ ] **Step 3: 从 quake.go 移除 Translate 方法**

- [ ] **Step 4: 从 zoomeye.go 移除 Translate 方法**

- [ ] **Step 5: 从 shodan.go 移除 Translate 方法**

---

### Task 4: 更新 UnifiedService

**Files:**
- Modify: `internal/service/unified_service.go:177-285`

- [ ] **Step 1: 简化 Query 方法**

修改 Query 方法，移除 UQL 解析和翻译步骤：

```go
func (s *UnifiedService) Query(ctx context.Context, req QueryRequest) (*QueryResponse, error) {
	// ... 原有的验证和缓存检查逻辑保持不变 ...

	// 直接使用引擎查询（不再需要 UQL 解析）
	queries := make([]model.EngineQuery, 0, len(req.Engines))
	for _, engineName := range req.Engines {
		queries = append(queries, model.EngineQuery{
			EngineName: engineName,
			Query:      req.Query, // 直接使用原生查询
		})
	}

	// 并行搜索
	engineResults, err := s.orchestrator.SearchEnginesWithContext(ctx, queries, req.PageSize)
	// ... 后续逻辑保持不变 ...
}
```

- [ ] **Step 2: 移除 parser 和 merger 字段**

从 UnifiedService 结构体中移除：
```go
parser  *unimap.UQLParser
merger  *unimap.ResultMerger
```

- [ ] **Step 3: 更新 NewUnifiedServiceWithConfig**

移除 parser 和 merger 的初始化

---

### Task 5: 更新 Plugin 接口

**Files:**
- Modify: `internal/plugin/plugin.go`

- [ ] **Step 1: 从 EnginePlugin 移除 Translate 方法**

```go
type EnginePlugin interface {
	Plugin
	Search(query string, page, pageSize int) (*model.EngineResult, error)
	Normalize(raw *model.EngineResult) ([]model.UnifiedAsset, error)
	SupportedFields() []string
	MaxPageSize() int
}
```

- [ ] **Step 2: 更新 enginePluginAdapter**

移除 `Translate` 方法的包装

---

### Task 6: 删除 UQL 解析器

**Files:**
- Delete: `internal/core/unimap/parser.go`
- Delete: `internal/core/unimap/parser_test.go`
- Delete: `internal/core/unimap/parser_edge_test.go`
- Delete: `internal/core/unimap/merger.go`
- Delete: `internal/core/unimap/merger_test.go`

- [ ] **Step 1: 检查是否有其他引用**

Run: `grep -r "unimap" --include="*.go" .`
Expected: 无引用（除了被删除的文件）

- [ ] **Step 2: 删除文件**

```bash
rm -f internal/core/unimap/parser.go internal/core/unimap/parser_test.go
rm -f internal/core/unimap/parser_edge_test.go internal/core/unimap/merger.go
rm -f internal/core/unimap/merger_test.go
```

---

### Task 7: 验证和测试

- [ ] **Step 1: 编译验证**

Run: `go build ./...`
Expected: 编译成功

- [ ] **Step 2: 运行适配器测试**

Run: `go test ./internal/adapter/... -v`
Expected: 所有测试通过

- [ ] **Step 3: 运行服务测试**

Run: `go test ./internal/service/... -v`
Expected: 所有测试通过

- [ ] **Step 4: 运行所有测试**

Run: `go test ./...`
Expected: 所有测试通过

---

### Task 8: 清理和提交

- [ ] **Step 1: 检查未使用的导入**

Run: `goimports -l .`
Expected: 无输出或修复建议

- [ ] **Step 2: 运行 go mod tidy**

Run: `go mod tidy`

- [ ] **Step 3: 提交更改**

```bash
git add -A
git commit -m "refactor: simplify adapter by removing UQL translation layer

- Remove Translate method from EngineAdapter interface
- Remove TranslateQuery from orchestrator
- Remove UQL parser and merger
- AI agents now generate native engine queries directly
- Simplifies codebase and reduces maintenance burden"
```
