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

Windows（PowerShell，从项目目录执行）：

```powershell
.\build.bat                         # 只构建 Web + CLI，输出到 dist
.\dist\unimap-web.exe -version      # 查看提交、构建时间和未提交修改标记
.\dist\unimap-cli.exe version
pwsh -File .\scripts\start.ps1      # 增量构建后前台启动，避免误用旧程序
```

启动脚本优先使用 `configs/config.yaml`；文件不存在时使用禁用引擎的 `configs/config.clean.yaml`。
配置真实引擎时，先复制 `configs/config.yaml.example` 为 `configs/config.yaml`，再填写自己的配置。
默认端口为 `8449`；可用 `-Config <path> -Port <port>` 显式覆盖。`/health` 的 `build` 字段与命令行版本信息来自同一模块。
`/health` 的 `components` 字段报告 ICP 与 PDTools 的真实就绪状态（`disabled`、`missing_dependency`、
`ready`、`partial`、`unverified`、`error`），它只做本地自检，不访问上游也不执行外部工具；日志级别用
环境变量 `LOG_LEVEL`（`debug`/`info`/`warn`/`error`）控制，缺省或无法识别时为 `info`。

Linux/macOS：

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

# 3. 构建运行（另开终端执行后面的 CLI 命令）
bash ./build.sh
bash ./scripts/start.sh configs/config.yaml

# 4. CLI 工具（可选）
./dist/unimap-cli engines                    # 查看引擎状态
./dist/unimap-cli tools                      # 检查 PDTools 安装
./dist/unimap-cli quota                      # 查看配额
./dist/unimap-cli -q 'title="login"' -e fofa --format json  # 直接查询

# 首次生成服务 API Key（UNIMAP_HMAC_SECRET_FILE 应指向持久文件）
./dist/unimap-cli apikey -permissions api:read,api:execute,api:write
```

跨平台构建：Windows 使用 `build.bat -All`，Linux/macOS 使用 `bash build.sh --all`。
构建失败立即返回非零退出码；`dist/configs` 只复制示例配置，不打包本地 `config.yaml`。
Docker 启动另用 `pwsh -File scripts/start.ps1 -Mode Docker` 或 `bash scripts/start.sh --docker`（需要 Docker Compose v2）。

## Skill 工具

同一份工具表通过三条路径暴露：`POST /mcp`（标准 MCP Streamable HTTP，给 MCP 客户端）、
`/skill/v1/*`（REST，给直接调用方）和 `/mcp/v1/*`（旧别名）。

| 工具 | 说明 | 出现条件 |
|------|------|----------|
| `query_assets` | 按引擎原生语法查询资产，返回带可靠性评分的处理结果 | 始终 |
| `check_quota` | 查引擎的配额与认证状态 | 始终 |
| `get_engine_info` | 引擎语法速查表：运算符、字段名、引号规则、组合示例 | 始终 |
| `query_icp` | 工信部 ICP 备案查询，按域名/单位名/备案号查，八种类型分组返回 | 仅当配置了 `icp.enabled` 且有 `icp.base_url` |

`query_icp` 与引擎同理：上游没配置就不注册这个工具，工具列表里不会出现一个必然报错的名字。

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
    # 认证方式优先级：api_key > cookies
    api_key: ""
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

## 能力概览

当前工程状态与运行说明见 [项目状态](docs/CURRENT_STATUS.md)，按日期记录的改动见 [变更日志](docs/CHANGELOG.md)。下表描述已实现能力，不等同于当前账号或部署的在线验收。

| 能力 | 状态 |
|---|---|
| 5 引擎 API 查询（API Key + Cookie 双模认证） | ✅ |
| 4 种工作流模式（passive/active/aggressive/stealth） | ✅ |
| 端口验证 + 风险标注（executor 管线已接通） | ✅ |
| 资产验证 API（`POST /api/v2/verify`，真实 TCP/协议探测） | ✅ |
| PDTools 工具链（aggressive 模式调 subfinder） | ✅ |
| Skill API（/skill/v1/，API Key 鉴权） | ✅ |
| Skill/MCP 查询可选择 `mode`、`verify_alive`、`min_reliability`，并返回每个资产的 `reliability`/`sources`/`verified`/`annotations` | ✅ |
| 配额检查（额度耗尽自动跳过） | ✅ |
| 代理支持（SetProxy 接口 + 5 引擎实现） | ✅ |
| 结构化错误码（15 种 ErrorCode） | ✅ |
| E2E 管线测试（mock FOFA，3 条路径） | ✅ |
| CLI 工具（engines/tools/quota/直接查询） | ✅ |
| Prometheus 指标 | ❌ 未接入（`internal/metrics` 无任何消费者，已按最小化原则移除） |
| Docker 生产化（health check，非 root，alpine） | ⚠️ 未验证：本机没有 docker，2026-09-18 起的分支未实跑；最近一次实跑是 2026-08-02 的旧修订（见 docs/VERIFICATION_20260802.md） |
| 结果持久化（权限受限 JSON 快照 + 保留策略） | ✅ |
| 凭据加密存储、Cookie TTL 与适配器热更新 | ✅ |
| 多凭据池（配置顺序换 Key、失败分类、共享额度分组、冷却记忆跨热更新保留） | ✅ |
| FOFA 浏览器 Cookie 认证 | ✅ |
| API / Skill / CLI 统一 Executor 管线与等价契约测试 | ✅ |
| 异步查询（任务状态、进度事件、取消、超时） | ✅ |
| 无远端请求的路由预览 | ✅ |
| 标准 MCP Streamable HTTP（`/mcp`） | ✅ |
| OpenAPI 3.1（`/openapi.yaml`） | ✅ |
| Docker 非 root、只读根与重启恢复验收脚本（`scripts/verify-docker.ps1` / `.sh`） | ✅ 脚本已提供，本分支未执行 |
| Apache-2.0 许可证 | ✅ |

## 文档

- [架构设计](docs/ARCHITECTURE.md)
- [当前项目状态](docs/CURRENT_STATUS.md)
- [变更日志](docs/CHANGELOG.md)
- [API 参考](docs/API.md)
- [真实引擎集成测试](docs/REAL_ENGINE_INTEGRATION.md)
- [历史闭环清单与验收证据（2026-08-02）](docs/NEXT_STEPS_20260802.md)
- [OpenAPI 3.1](docs/openapi.yaml)
- 标准 MCP 端点：`/mcp`（需 `api:execute`）；Skill REST 端点：`/skill/v1/tools`、`/skill/v1/execute`
- 兼容端点：`/mcp/v1/*`（旧版 Skill REST 映射）

Docker 发布验收：`pwsh scripts/verify-docker.ps1`（Windows Docker）或 `sh scripts/verify-docker.sh`。脚本会验证非 root、健康检查、只读根文件系统、凭据/结果重启恢复，并自动清理测试资源。本机没有 Docker CLI，2026-09-18 起的分支没有执行过这两个脚本，Docker 相关结论一律按未验证处理；最近一次通过的实跑记录是 [2026-08-02 的验收记录](docs/VERIFICATION_20260802.md)，对应当时的旧修订。

## 许可证

[Apache License 2.0](LICENSE)
