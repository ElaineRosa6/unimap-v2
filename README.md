# UniMap v2

> AI Agent 网络空间资产侦察 Skill — 轻量引擎执行 + ProjectDiscovery 工具链 + Skill API

## 核心价值

**为什么需要 UniMap v2？**

| 场景 | 问题 | UniMap v2 解决方案 |
|------|------|----------------|
| AI Agent 集成 | 搜索引擎没有 Skill 接口 | 统一 Skill API（REST） |
| 多引擎管理 | 每个引擎 API 不同 | 统一查询接口 + 结果归一化 |
| API Key 管理 | 每个引擎单独配置 | Cookie/API Key 统一认证管理 |
| 工具链整合 | subfinder/naabu/httpx 各自独立 | PDTools 统一调用 + 工作流编排 |

**与 uncover 的区别：**

| 功能 | uncover | UniMap v2 |
|------|---------|-----------|
| API 查询 | 支持 | 支持 |
| Cookie 查询 | 不支持 | 支持（FOFA/Hunter/ZoomEye/Quake） |
| 配额追踪 | 不支持 | 支持 |
| AI Agent 集成 | CLI 工具 | Skill API（REST） |
| PDTools 工具链 | 不支持 | subfinder/naabu/httpx/nuclei/dnsx |
| 工作流编排 | 不支持 | passive/active/aggressive/stealth 四种工作流模式 |

## 工作原理

```
AI Agent 生成引擎原生查询
        ↓
UniMap Skill 接收请求
        ↓
┌─────────────────────────────────────────┐
│          认证方式选择                    │
├─────────────────────────────────────────┤
│ 1. API Key 模式（如果有付费 Key）        │
│    → 直接调用 API                        │
│                                          │
│ 2. Cookie 模式（免费）                   │
│    → 使用浏览器 Cookie 调用网页版 API    │
└─────────────────────────────────────────┘
        ↓
适配器执行搜索 + 标准化结果
        ↓
统一结果返回给 AI Agent
```

> **架构简化**：AI Agent 直接生成各搜索引擎的原生查询语法（如 FOFA 的 `ip="1.2.3.4"`），无需中间翻译层。AI 本身就是翻译层。

## 支持的搜索引擎

| 引擎 | API Key 模式 | Cookie 模式 | 免费额度 |
|------|-------------|-------------|----------|
| FOFA | ✅ | ✅ | 100 次/天 |
| Hunter | ✅ | ✅ | 有限 |
| ZoomEye | ✅ | ✅ | 有限 |
| Quake | ✅ | ✅ | 有限 |
| Shodan | ✅ | — | 100 次/月 |

> **注**：浏览器自动化模式不在 v2 范围内（v2 专注于 API 查询 + PDTools 工具链）。需要浏览器结构化采集和截图的场景请使用 [unimap v1](../unimap/)。

## 快速开始

```bash
# 1. 配置
cp configs/config.yaml.example configs/config.yaml

# 2. 配置认证方式（选择一种）

# 方式 A: API Key（付费）
engines:
  fofa:
    api_key: "your_api_key"
    email: "your_email"

# 方式 B: Cookie（免费）
engines:
  fofa:
    cookie_auth: true
    cookies:
      - name: "fofa_token"
        value: "xxx"
        domain: ".fofa.info"

# 3. 构建运行
go build -o unimap ./cmd/unimap-web
./unimap

# 4. CLI 工具（可选）
go build -o unimap-cli ./cmd/unimap-cli
./unimap-cli engines                    # 查看引擎状态
./unimap-cli tools                      # 检查 PDTools 安装
./unimap-cli quota                      # 查看配额
./unimap-cli -q 'title="login"' -e fofa --format json  # 直接查询

# 首次生成服务 API Key（UNIMAP_HMAC_SECRET_FILE 应指向持久文件）
./unimap-cli apikey -permissions api:read,api:execute,api:write
```

## Skill 工具

| 工具 | 说明 | 认证方式 |
|------|------|----------|
| search_assets | 搜索引擎查询 | API/Cookie |
| query_icp | ICP 备案查询 | 自定义 API |
| discover_subdomains | 子域名发现 | 无需认证 |
| scan_ports | 端口扫描 | 无需认证 |
| probe_http | HTTP 探测 | 无需认证 |
| scan_vulns | 漏洞扫描 | 无需认证 |
| run_workflow | 自动化工作流 | 混合 |

## 配置示例

```yaml
engines:
  fofa:
    enabled: true
    # 认证方式优先级：api_key > cookies
    api_key: ""           # 方式 A: API Key
    email: ""
    cookies: []           # 方式 B: Cookie

  hunter:
    enabled: true
    cookie_auth: true
    cookies:
      - name: "hunter_token"
        value: "xxx"
        domain: ".hunter.qianxin.com"

# 代理配置（可选）
proxy:
  enabled: true
  http: "http://127.0.0.1:7890"
```

## 与 unimap v1 的关系

两个项目是**分层互补**，不是替代关系：

- **unimap v1**：人操作平台 — Web UI、截图、巡检、调度、Bridge/CDP 浏览器自动化
- **unimap v2（本项目）**：AI Agent 工具 — Skill API、PDTools 工具链、轻量引擎执行、工作流编排（passive/active/aggressive/stealth）

共享统一资产模型（`UnifiedAsset`），独立演进。详见 [架构设计](docs/ARCHITECTURE.md)。

## 当前状态（2026-08-02）

| 能力 | 状态 |
|---|---|
| 5 引擎 API 查询（API Key + Cookie 双模认证） | ✅ |
| 4 种工作流模式（passive/active/aggressive/stealth） | ✅ |
| 端口验证 + 风险标注（executor 管线已接通） | ✅ |
| 资产验证 API（`POST /api/v2/verify`，真实 TCP/协议探测） | ✅ |
| PDTools 工具链（aggressive 模式调 subfinder） | ✅ |
| Skill API（/skill/v1/，API Key 鉴权） | ✅ |
| 配额检查（额度耗尽自动跳过） | ✅ |
| 代理支持（SetProxy 接口 + 5 引擎实现） | ✅ |
| 结构化错误码（15 种 ErrorCode） | ✅ |
| E2E 管线测试（mock FOFA，3 条路径） | ✅ |
| CLI 工具（engines/tools/quota/直接查询） | ✅ |
| Prometheus 指标（628 行，HTTP/引擎/缓存/调度） | ✅ |
| Docker 生产化（health check，非 root，alpine） | ✅ |
| 结果持久化（权限受限 JSON 快照 + 保留策略） | ✅ |
| 凭据加密存储、Cookie TTL 与适配器热更新 | ✅ |
| FOFA 浏览器 Cookie 认证 | ✅ |
| API / Skill / CLI 统一 Executor 管线与等价契约测试 | ✅ |
| 异步查询（任务状态、进度事件、取消、超时） | ✅ |
| 无远端请求的路由预览 | ✅ |
| 标准 MCP Streamable HTTP（`/mcp`） | ✅ |
| OpenAPI 3.1（`/openapi.yaml`） | ✅ |
| Docker 非 root、只读根与重启恢复验收脚本 | ✅ |
| Apache-2.0 许可证 | ✅ |

## 文档

- [架构设计](docs/ARCHITECTURE.md)
- [API 参考](docs/API.md)
- [真实引擎集成测试](docs/REAL_ENGINE_INTEGRATION.md)
- [闭环清单与验收证据（2026-08-02）](docs/NEXT_STEPS_20260802.md)
- [OpenAPI 3.1](docs/openapi.yaml)
- 标准 MCP 端点：`/mcp`（需 `api:execute`）；Skill REST 端点：`/skill/v1/tools`、`/skill/v1/execute`
- 兼容端点：`/mcp/v1/*`（旧版 Skill REST 映射）

Docker 发布验收：`pwsh scripts/verify-docker.ps1`（Windows Docker）或 `sh scripts/verify-docker.sh`。脚本会验证非 root、健康检查、只读根文件系统、凭据/结果重启恢复，并自动清理测试资源。

## 许可证

[Apache License 2.0](LICENSE)
