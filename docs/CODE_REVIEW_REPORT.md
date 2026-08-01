# UniMap v2.0 代码审查深度报告

> **历史快照（2026-05）**：文中的未实现项反映当时状态。当前能力以 `README.md`、`docs/API.md` 和 `memory/MEMORY.md` 为准。

> **审查日期**: 2026-05-13
> **审查范围**: 项目整体架构、业务逻辑、完成度、代码质量
> **审查方法**: 静态代码分析 + 构建验证 + 测试运行

---

## 一、架构合理性评估

### 1.1 模块划分与耦合分析

#### 双引擎适配器接口并存（P0 架构问题）

项目存在两个并行的引擎适配器接口，导致架构分裂：

| 接口 | 位置 | 用途 |
|------|------|------|
| `adapter.EngineAdapter` | `internal/adapter/adapter.go` | v1 架构，含 `Translate()` 方法 |
| `engine.EngineAdapter` | `internal/engine/adapter.go` | v2 架构，含 `Capabilities()` 方法 |

**耦合问题**：
- `web/server.go` 同时引用两个包（第 20、25 行）
- `internal/router/query.go` 使用 `internal/adapter`（旧接口）
- `internal/service/v2_query_service.go` 使用 `internal/engine`（新接口）

### 1.2 目录结构评估

**优点**：
- 整体遵循标准 Go 项目布局（`internal/`、`web/`、`cmd/`）
- 功能模块划分清晰（`auth/`、`config/`、`engine/`、`service/`、`skill/`）

**不足**：
- `internal/adapter/` 和 `internal/engine/` 重复，需清理旧代码
- `internal/skill/` 缺少集成到主服务的入口

### 1.3 可扩展性评估

**优点**：
- `EngineAdapter` 接口设计合理，易于添加新引擎
- `Skill` 接口支持动态注册
- `EngineRegistry` 提供了插件化能力

---

## 二、业务逻辑闭环诊断

### 2.1 核心链路检查

**已打通链路**：
- API v2 `/api/v2/query` → `V2QueryService.ExecuteNativeQuery()` → `EngineAdapter.Search()`

**未实现/部分实现**：

| 端点 | 状态 | 问题 |
|------|------|------|
| `/api/v2/quota` | 占位符 | 仅返回提示消息 |
| `/api/v2/quota/{engine}` | 占位符 | 仅返回引擎名称 |
| `/api/v2/engines` | 部分 | 只返回名称，无能力信息 |

### 2.2 异常流处理

**优点**：
- `V2QueryService.ExecuteNativeQuery()` 有完善的错误收集机制
- 并行查询时使用 `sync.Mutex` 保护共享状态
- 引擎认证失败时有优雅降级

**不足**：
- WebSocket 处理中异步 goroutine（第 227 行）缺少错误捕获
- 清理查询状态的 goroutine（第 285 行）没有 WaitGroup 追踪

### 2.3 前后端对齐

- **前端模板**：`web/templates/` 存在完整的 UI 页面
- **API v2**：`web/api/v2/handlers.go` 定义了标准响应格式
- **Skill 层**：`internal/skill/mcp_server.go` 提供 MCP 协议支持

---

## 三、项目完成度盘点

### 3.1 整体完成度：70%

| 模块 | 完成度 | 说明 |
|------|--------|------|
| 安全修复 (Phase 0) | 100% | 所有安全问题已修复 |
| 引擎接口统一 (Phase 1) | 80% | 接口定义完成，部分适配器待迁移 |
| 执行器与处理器 (Phase 2) | 30% | 仅框架，无实际实现 |
| Web API v2 (Phase 3) | 60% | 查询端点可用，配额待实现 |
| Skill 层 (Phase 4) | 70% | MCP Server 完成，需集成 |
| 工程加固 (Phase 5) | 90% | 并发工具完成，剩余问题已修复 |

### 3.2 必须补充的核心功能

1. **执行器实现**：实现 `internal/executor/executor.go` 的完整逻辑
2. **结果处理器**：实现去重、合并、可靠性评分
3. **配额查询**：完成 `/api/v2/quota` 端点
4. **端口验证**：集成 PortVerifier 到执行流程

### 3.3 建议优化的体验点

1. 添加 API 文档（Swagger/OpenAPI）
2. 实现异步查询和进度追踪
3. 添加请求限流和熔断保护
4. 完善错误码体系

---

## 四、代码质量与缺陷排查

### 4.1 P0 级问题（崩溃/核心阻断）

#### 问题 1：`WorkerPool.Wait()` 重复调用会 panic

- **文件**: `internal/utils/concurrent.go`
- **行号**: 112-122
- **问题描述**: `Wait()` 方法关闭 `tasks` channel，重复调用会导致 panic
- **严重级别**: P0
- **修复建议**:

```go
// 在 WorkerPool 结构体中添加
closed bool
closedMu sync.Mutex

// 修改 Wait 方法
func (p *WorkerPool) Wait() []error {
    p.closedMu.Lock()
    if p.closed {
        p.closedMu.Unlock()
        return nil
    }
    p.closed = true
    p.closedMu.Unlock()
    
    close(p.tasks)
    p.wg.Wait()
    // ...
}
```

#### 问题 2：`ErrPoolFull` 使用不一致

- **文件**: `internal/utils/concurrent.go`
- **行号**: 100-101
- **问题描述**: 返回 `&ErrPoolFull{}` 而非预定义的 `ErrFull`
- **严重级别**: P0
- **修复建议**:

```go
// 修复前
return &ErrPoolFull{}

// 修复后
return ErrFull
```

### 4.2 P1 级问题（功能异常）

#### 问题 3：go vet 检测到的原子指针复制问题

- **文件**: `internal/config/config_test.go`, `internal/config/config_coverage_test.go`
- **行号**: 192, 367
- **问题描述**: `assert.NotNil` 复制了 `atomic.Pointer` 值
- **严重级别**: P1
- **修复建议**: 使用 `assert.NotNil(mgr.config.Load())`

#### 问题 4：WebSocket 异步 goroutine 缺少错误处理

- **文件**: `web/websocket_handlers.go`
- **行号**: 227
- **问题描述**: goroutine 内的 panic 会导致进程崩溃
- **严重级别**: P1
- **修复建议**:

```go
go func() {
    defer func() {
        if r := recover(); r != nil {
            logger.Errorf("Panic in query goroutine: %v", r)
        }
    }()
    // ...
}()
```

### 4.3 P2 级问题（边缘情况/体验差）

#### 问题 5：`Semaphore.ReleaseN()` 信号通知不充分

- **文件**: `internal/utils/concurrent.go`
- **行号**: 282-291
- **问题描述**: 只调用 `Signal()` 而不是 `Broadcast()`，可能导致唤醒不及时
- **严重级别**: P2

#### 问题 6：`RateLimiter.Wait()` 忙等待

- **文件**: `internal/utils/concurrent.go`
- **行号**: 203-215
- **问题描述**: 使用空 select 进行忙等待，消耗 CPU
- **严重级别**: P2

#### 问题 7：查询状态清理无超时保护

- **文件**: `web/websocket_handlers.go`
- **行号**: 285
- **问题描述**: 清理 goroutine 没有与服务器关闭同步
- **严重级别**: P2

---

## 五、总结

### 核心风险

1. **架构分裂**：双适配器接口需要整合
2. **执行器缺失**：核心查询处理逻辑未实现
3. **并发安全**：部分 goroutine 缺少保护机制

### 建议优先级

1. **立即修复**：P0 和 P1 级问题（WorkerPool、atomic.Pointer）
2. **短期目标**：完成执行器和结果处理器实现
3. **中期目标**：整合 v1/v2 适配器接口
4. **长期优化**：完善 API 文档和监控体系
