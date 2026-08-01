# ProjectDiscovery CLI 工具集成计划

> **历史计划文档**：PDTools 已接入当前服务；实际端点和认证方式以 `docs/API.md` 为准。

## 目标

将 ProjectDiscovery 生态工具（subfinder、naabu、httpx、nuclei 等）从 CLI 调用方式改为 Go 库直接集成，消除对外部二进制文件的依赖。

## 当前状态

| 工具 | 当前方式 | 目标方式 |
|------|----------|----------|
| subfinder | CLI 调用 | Go 库集成 |
| naabu | CLI 调用 | Go 库集成 |
| httpx | CLI 调用 | Go 库集成 |
| nuclei | CLI 调用 | Go 库集成 |
| dnsx | CLI 调用 | Go 库集成 |
| uncover | CLI 调用 | Go 库集成 |
| tlsx | CLI 调用 | Go 库集成 |
| mapcidr | CLI 调用 | Go 库集成 |
| cdncheck | CLI 调用 | Go 库集成 |

## 集成方案

### 阶段 1：核心工具集成（优先级高）

#### 1.1 subfinder 集成

**Go 库路径：**
```go
import "github.com/projectdiscovery/subfinder/v2/pkg/subfinder"
```

**集成方式：**
```go
// 创建 subfinder 实例
instance, err := subfinder.New(&subfinder.Options{
    Domain:     domain,
    Sources:    sources,
    Recursive:  recursive,
    AllSources: allSources,
    Timeout:    timeout,
})

// 执行枚举
results, err := instance.EnumerateMultipleDomains([]string{domain})
```

**需要修改的文件：**
- `internal/pdtools/subfinder.go` - 重写为库调用

#### 1.2 naabu 集成

**Go 库路径：**
```go
import "github.com/projectdiscovery/naabu/v2/pkg/runner"
```

**集成方式：**
```go
// 创建 runner
runner, err := runner.NewRunner(&runner.Options{
    Host:     target,
    Ports:    ports,
    TopPorts: topPorts,
    Rate:     rate,
    Timeout:  timeout,
})

// 执行扫描
results, err := runner.RunEnumeration()
```

**需要修改的文件：**
- `internal/pdtools/naabu.go` - 重写为库调用

#### 1.3 httpx 集成

**Go 库路径：**
```go
import "github.com/projectdiscovery/httpx/pkg/httpx"
```

**集成方式：**
```go
// 创建 httpx 实例
instance, err := httpx.New(&httpx.Options{
    Title:          title,
    StatusCode:     statusCode,
    TechDetect:     techDetect,
    FollowRedirect: followRedirect,
    Timeout:        timeout,
})

// 执行探测
results, err := instance.Probe(targets)
```

**需要修改的文件：**
- `internal/pdtools/httpx.go` - 重写为库调用

### 阶段 2：扩展工具集成（优先级中）

#### 2.1 nuclei 集成

**Go 库路径：**
```go
import "github.com/projectdiscovery/nuclei/v3/pkg/core"
```

**集成方式：**
```go
// 创建 nuclei 引擎
engine, err := core.New(&core.Options{
    Targets:    targets,
    Templates:  templatesPath,
    Severity:   severity,
    Concurrency: concurrency,
    RateLimit:  rateLimit,
})

// 执行扫描
results, err := engine.Execute()
```

**注意事项：**
- nuclei 模板库需要单独管理
- 建议支持本地模板和远程模板

#### 2.2 dnsx 集成

**Go 库路径：**
```go
import "github.com/projectdiscovery/dnsx/pkg/dnsx"
```

#### 2.3 uncover 集成

**Go 库路径：**
```go
import "github.com/projectdiscovery/uncover/pkg/uncover"
```

### 阶段 3：辅助工具集成（优先级低）

| 工具 | Go 库 | 说明 |
|------|-------|------|
| tlsx | `github.com/projectdiscovery/tlsx/pkg/tlsx` | TLS 分析 |
| mapcidr | `github.com/projectdiscovery/mapcidr/pkg/mapcidr` | CIDR 处理 |
| cdncheck | `github.com/projectdiscovery/cdncheck/pkg/cdncheck` | CDN 检测 |

## 实施步骤

### 步骤 1：依赖管理

```bash
# 添加 Go 依赖
go get github.com/projectdiscovery/subfinder/v2
go get github.com/projectdiscovery/naabu/v2
go get github.com/projectdiscovery/httpx
go get github.com/projectdiscovery/nuclei/v3
go get github.com/projectdiscovery/dnsx
go get github.com/projectdiscovery/uncover
```

### 步骤 2：重构 internal/pdtools/

**新目录结构：**
```
internal/pdtools/
├── manager.go          # 工具管理器（保留）
├── subfinder/
│   ├── client.go       # Go 库封装
│   └── options.go      # 选项定义
├── naabu/
│   ├── client.go
│   └── options.go
├── httpx/
│   ├── client.go
│   └── options.go
├── nuclei/
│   ├── client.go
│   ├── options.go
│   └── templates.go    # 模板管理
├── dnsx/
│   ├── client.go
│   └── options.go
└── workflow.go         # 工作流（保留）
```

### 步骤 3：实现统一接口

```go
// internal/pdtools/interface.go
type Tool interface {
    Name() string
    IsAvailable() bool
    Run(ctx context.Context, opts interface{}) (interface{}, error)
}

type SubfinderTool struct {
    options SubfinderOptions
}

func (t *SubfinderTool) Run(ctx context.Context, opts interface{}) (interface{}, error) {
    // 调用 subfinder Go 库
}
```

### 步骤 4：移除 CLI 依赖

- 删除 `ToolConfig.BinaryPath` 配置
- 删除 `exec.CommandContext` 调用
- 更新配置文件结构

### 步骤 5：测试验证

```bash
# 单元测试
go test ./internal/pdtools/...

# 集成测试
go test -tags=integration ./internal/pdtools/...

# 端到端测试
go run ./cmd/unimap-web
curl -X POST http://localhost:8449/api/v2/pdtools/subfinder -d '{"domain":"example.com"}'
```

## 配置变更

**当前配置（CLI 模式）：**
```yaml
pdtools:
  subfinder:
    enabled: true
    binary_path: "/usr/local/bin/subfinder"
    extra_args: ["-silent"]
    timeout: 300
```

**目标配置（库模式）：**
```yaml
pdtools:
  subfinder:
    enabled: true
    timeout: 300
    sources: []           # 数据源列表
    recursive: false      # 递归发现
    all_sources: false    # 使用所有源
```

## 风险与注意事项

| 风险 | 说明 | 缓解措施 |
|------|------|----------|
| 依赖冲突 | ProjectDiscovery 工具依赖复杂 | 使用 go mod vendor 隔离 |
| API 变更 | Go 库 API 可能不稳定 | 锁定版本，定期更新 |
| 性能差异 | Go 库可能与 CLI 行为不同 | 对比测试，保持一致性 |
| 模板管理 | nuclei 模板需要单独处理 | 支持本地/远程模板源 |
| 内存占用 | Go 库可能占用更多内存 | 添加资源限制 |

## 时间估算

| 阶段 | 工作量 | 预计时间 |
|------|--------|----------|
| 阶段 1 | 3 个核心工具 | 2-3 天 |
| 阶段 2 | 3 个扩展工具 | 2-3 天 |
| 阶段 3 | 3 个辅助工具 | 1-2 天 |
| 测试验证 | 全量测试 | 1-2 天 |
| **总计** | | **6-10 天** |

## 优先级建议

**立即实施（P0）：**
- subfinder - 子域名发现是核心功能
- naabu - 端口扫描是核心功能
- httpx - HTTP 探测是核心功能

**后续实施（P1）：**
- nuclei - 漏洞扫描重要但可选
- dnsx - DNS 工具补充

**可选实施（P2）：**
- uncover, tlsx, mapcidr, cdncheck - 辅助工具

## 结论

集成 ProjectDiscovery Go 库可以：
1. 消除外部二进制依赖
2. 简化部署和配置
3. 提高性能和稳定性
4. 支持更细粒度的控制

建议按阶段逐步实施，优先集成核心工具。
