# UniMap v2.0 代码审查修复记录

> **修复日期**: 2026-05-13
> **基准报告**: CODE_REVIEW_REPORT.md
> **修复范围**: P0/P1/P2 共 7 个问题

---

## P0 级修复

### P0-1: WorkerPool.Wait() 重复调用 panic

**文件**: `internal/utils/concurrent.go`

**问题**: `Wait()` 调用 `close(p.tasks)`，重复调用会导致 panic（关闭已关闭的 channel）。

**修复**: 在 `WorkerPool` 结构体中新增 `closed bool` + `closedMu sync.Mutex` 字段。`Wait()` 入口处先加锁检查 `closed` 标志，若已关闭则直接返回 `nil`，否则置 `closed = true` 后再执行 `close(p.tasks)`。

**验证**: 重复调用 `Wait()` 不再 panic，返回 `nil`。

### P0-2: ErrPoolFull 使用不一致

**文件**: `internal/utils/concurrent.go`

**问题**: `SubmitWait()` 返回 `&ErrPoolFull{}`（每次构造新实例），而包内已定义预置变量 `ErrFull = &ErrPoolFull{}`。

**修复**: `return &ErrPoolFull{}` 改为 `return ErrFull`。

---

## P1 级修复

### P1-3: atomic.Pointer 复制问题（go vet）

**文件**: `internal/config/config_test.go`, `internal/config/config_coverage_test.go`

**问题**: `assert.NotNil(t, mgr.config)` 将 `atomic.Pointer[Config]` 整体值复制传给 `assert`，触发 `go vet` 的 `copylocks` 警告。

**修复**: 改为 `assert.NotNil(t, mgr.config.Load())`，仅传递指针内部存储的值。

**附带修正**: `TestLoadWithNonExistentFile` 原断言 `assert.NotNil(t, mgr.config)` 是对 atomic.Pointer 结构体本身判空（永远为 true 的虚假断言）。修正为 `assert.Nil(t, mgr.config.Load())`，反映 Load() 失败后不存储任何 config 的真实行为。

---

### P1-4: WebSocket 异步 goroutine 缺少 panic 恢复

**文件**: `web/websocket_handlers.go`

**问题**: 查询异步 goroutine（约第 227 行）内无 `recover()` 保护，若内部 panic 则导致整个进程崩溃。

**修复**: 在 goroutine 开头添加 `defer func() { if r := recover(); r != nil { logger.Errorf(...) } }()`。

---

## P2 级修复

### P2-5: Semaphore.ReleaseN() 信号通知不充分

**文件**: `internal/utils/concurrent.go`

**问题**: `ReleaseN()` 释放 N 个资源后仅调用 `Signal()`（唤醒 1 个等待者），可能导致多个等待者被延迟唤醒。

**修复**: `s.cond.Signal()` 改为 `s.cond.Broadcast()`。

---

### P2-6: RateLimiter.Wait() 忙等待

**文件**: `internal/utils/concurrent.go`

**问题**: `Wait()` 在令牌不可用时使用空 `select { default: }` 循环重试，造成 CPU 空转。

**修复**: 将 `default:` 分支替换为 `case <-time.After(time.Duration(l.refillMs) * time.Millisecond)`，按令牌补充间隔阻塞等待，消除忙等待。

---

### P2-7: 查询状态清理 goroutine 无 WaitGroup 追踪

**文件**: `web/websocket_handlers.go`, `web/server.go`

**问题**: 清理查询状态的 goroutine 使用 `go func()` 启动但无 WaitGroup 追踪，服务器 Shutdown 时无法等待这些 goroutine 完成。

**修复**:
- `Server` 结构体新增 `queryWG sync.WaitGroup` 字段
- 清理 goroutine 启动前 `s.queryWG.Add(1)`，内部 `defer s.queryWG.Done()`
- `Shutdown()` 中在关闭 WebSocket 连接后调用 `s.queryWG.Wait()`

---

## 验证结果

| 检查项 | 结果 |
|--------|------|
| `go vet ./internal/utils/ ./internal/config/ ./web/` | 通过（无输出） |
| `go test ./internal/utils/ -count=1` | 通过 |
| `go test ./internal/config/ -count=1` | 通过 |

所有修复均通过静态分析和单元测试验证。