# 用户指令记忆

本文件记录了用户的指令、偏好和教导，用于在未来的交互中提供参考。

## 格式

### 用户指令条目
用户指令条目应遵循以下格式：

[用户指令摘要]
- Date: [YYYY-MM-DD]
- Context: [提及的场景或时间]
- Instructions:
  - [用户教导或指示的内容，逐行描述]

### 项目知识条目
Agent 在任务执行过程中发现的条目应遵循以下格式：

[项目知识摘要]
- Date: [YYYY-MM-DD]
- Context: Agent 在执行 [具体任务描述] 时发现
- Category: [代码结构|代码模式|代码生成|构建方法|测试方法|依赖关系|环境配置]
- Instructions:
  - [具体的知识点，逐行描述]

## 去重策略
- 添加新条目前，检查是否存在相似或相同的指令
- 若发现重复，跳过新条目或与已有条目合并
- 合并时，更新上下文或日期信息
- 这有助于避免冗余条目，保持记忆文件整洁

## 条目

[UniMap 当前构建入口缺失]
- Date: 2026-05-11
- Context: Agent 在执行 UniMap v2 实现评估时发现
- Category: 构建方法
- Instructions:
  - 当前仓库的 `build.sh` 和 `Dockerfile` 都依赖 `./cmd/unimap-web`，但仓库没有 `cmd/` 目录和 `func main` 入口；后续构建修复应优先补齐或调整主程序入口。

[UniMap v2 与 v1 查询链路并存]
- Date: 2026-05-11
- Context: Agent 在执行 UniMap v2 实现评估时发现
- Category: 代码结构
- Instructions:
  - 当前项目同时存在 `internal/engine/*` 的 v2 引擎接口和 `internal/adapter/*`、`internal/core/unimap/*`、`internal/plugin/*` 的 v1/UQL 链路；按 v2 文档推进时应优先收敛到 LLM 生成引擎原生查询、Go 执行查询的结构。
