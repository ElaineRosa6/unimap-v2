# UniMap v1/v2 架构迁移计划

## 当前状态

UniMap 项目目前处于 v1 和 v2 架构并存的状态：

### v1 架构（Legacy）
- 使用 UQL (Unified Query Language) 作为中间查询语言
- Go 服务端负责 UQL 解析、智能路由、引擎选择和查询转换
- 依赖 `internal/core/unimap/parser.go`、`model.UQLAST`、`plugin.Translate()`
- 使用 `internal/adapter/*` 的旧式 adapter 接口
- 包含 `internal/router/query.go` 的 Go 侧智能决策逻辑

### v2 架构（Current）
- AI Agent/Skill 负责智能决策和生成引擎原生查询
- Go 服务端只负责执行、认证、限流、结果归一化等执行层任务
- 使用 `internal/engine/*` 的 native query 执行接口
- 通过 `/api/v2/query` 接收原生引擎查询
- 不依赖 UQL parser 和智能路由

## 迁移策略

### 阶段 1: 标记为 Deprecated（已完成）
- 在所有 v1 相关代码中添加 DEPRECATED 注释
- 更新文档说明 v1 架构将被移除
- 确保 v2 查询服务完全独立于 v1 链路

### 阶段 2: 功能隔离
- 确保 v2 API (`/api/v2/*`) 完全不依赖 v1 组件
- 保持 v1 API (`/api/query`) 用于向后兼容
- 在文档中明确推荐使用 v2 API

### 阶段 3: 逐步移除
- 移除未使用的 v1 组件
- 更新测试用例专注于 v2 功能
- 最终移除整个 `internal/core/unimap/` 目录

## 已标记为 Deprecated 的组件

### Packages
- `internal/core/unimap` - UQL parser and related functionality

### Types
- `model.UQLNode` - UQL syntax tree node
- `model.UQLAST` - UQL abstract syntax tree

### Interfaces/Methods
- `plugin.EnginePlugin.Translate(ast *model.UQLAST)` - UQL to native query translation
- `adapter.EngineAdapter.Translate(ast *model.UQLAST)` - UQL to native query translation  
- `internal/router.QueryRouter.Decide()` - Go-side intelligent routing

### Files
- `internal/core/unimap/parser.go`
- `internal/core/unimap/parser_test.go`
- `internal/core/unimap/parser_edge_test.go`

## 使用建议

### 新功能开发
- 始终使用 v2 架构
- 通过 `/api/v2/query` 提交原生引擎查询
- 利用 `internal/engine/*` 的执行适配层

### 现有功能维护
- v1 API 仍可使用但不推荐
- 避免在新代码中引入 v1 组件依赖
- 优先将现有功能迁移到 v2 架构

### 测试策略
- 新测试应针对 v2 查询服务
- 保留关键的 v1 测试用于向后兼容验证
- 逐步减少对 v1 组件的测试覆盖

## 未来规划

- v2.1: 完善 engine capabilities API
- v2.2: 实现 quota 和健康状态监控
- v3.0: 完全移除 v1 架构组件