# UniMap v2

> AI Agent 网络空间资产侦察 Skill — 轻量引擎执行 + ProjectDiscovery 工具链 + Skill API

## 核心价值

**为什么需要 UniMap v2？**

| 场景 | 问题 | UniMap v2 解决方案 |
|------|------|----------------|
| AI Agent 集成 | 搜索引擎没有 Skill 接口 | 统一 Skill API（REST） |
| 多引擎管理 | 每个引擎 API 不同 | 统一查询接口 + 结果归一化 |
| API Key 管理 | 每个引擎单独配置 | API Key 统一认证管理 |
| 工具链整合 | subfinder/naabu/httpx 各自独立 | PDTools 统一调用 + 工作流编排 |

**与 uncover 的区别：**

| 功能 | uncover | UniMap v2 |
|------|---------|-----------|
| API 查询 | 支持 | 支持 |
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
│          认证方式：API Key               │
│    → 直接调用各引擎官方 API              │
└─────────────────────────────────────────┘
        ↓
适配器执行搜索 + 标准化结果
        ↓
统一结果返回给 AI Agent
```

> **架构简化**：AI Agent 直接生成各搜索引擎的原生查询语法（如 FOFA 的 `ip="1.2.3.4"`），无需中间翻译层。AI 本身就是翻译层。

## 支持的搜索引擎

| 引擎 | API Key 模式 | 免费额度 |
|------|-------------|----------|
| FOFA | ✅ | 100 次/天 |
| Hunter | ✅ | 有限 |
| ZoomEye | ✅ | 有限 |
| Quake | ✅ | 有限 |
| Shodan | ✅ | 100 次/月 |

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

# 2. 配置认证方式（每家引擎一把 API Key）
engines:
  fofa:
    api_key: "your_api_key"
    email: "your_email"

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
| `check_reachability` | 域名可达性验证（Mode 9.3–9.5）：DNS 解析、HTTP(S) 可达、页面类型与重点标签，不需要凭据、不消耗额度 | 始终 |
| `query_company` | 企业工商与风险数据（风鸟/Riskbird）：基本信息、股东、主要人员、对外投资、工商变更，以及被执行/失信/限高/经营异常/严重违法/行政处罚；`dimension: due_diligence` 一次查完 11 个维度 | 仅当配置了 `fengniao.enabled` 且有 api key |
| `fetch_company_page` | 爱企查公司详情页：用本机已登录的浏览器 profile 渲染页面，读回页面自带的公开工商字段 | 仅当配置了 `browser.enabled` 且 `browser.profile_dir` 可用 |

`query_icp` 与引擎同理：上游没配置就不注册这个工具，工具列表里不会出现一个必然报错的名字。
`query_company` 与 `fetch_company_page` 同理：没配凭据、没有可用的浏览器 profile 时都不注册。

`query_company` 只认中文企业名，且同一个简称命中多家时不会替你猜是哪一家：它把候选
（含 `entid` 与命中的字段）交回来，确认后再用 `entid` 重查。企业名称和统一社会信用代码都不能
代替 `entid`，所有维度查询都走这一个标识。

`fetch_company_page` 只接受 `https://aiqicha.baidu.com/company_detail_<pid>`：搜索页在 headless 下
必然撞上百度安全验证。股东、主要人员、对外投资在页签后面，需要点击才加载，这个工具不返回它们。

`check_reachability` 与它们相反：它不依赖任何凭据和引擎，任何时候都可用，也不消耗查询额度。

浏览器抓取（`unimap-cli browser capture`）是另一条独立通道：数据在登录态之后、由前端异步渲染的页面（爱企查这类）交给本机 Chrome/Edge 去取，Cookie 留在浏览器 profile 里，v2 不接收也不写任何 Cookie 明文。用法见 [USAGE_GUIDE](docs/USAGE_GUIDE.md) 的"浏览器抓取"一节。

## 配置示例

```yaml
engines:
  fofa:
    enabled: true
    api_key: ""
    email: ""

  hunter:
    enabled: true
    api_key: ""

# 企业工商与风险查询（风鸟）。api_key 走 URL 参数 apikey，不是请求头；
# 多把 Key 共用同一账号的每日额度，备用槽位只在主槽位被拒或额度耗尽时才被动用。
fengniao:
  enabled: true
  base_url: "https://m.riskbird.com/prod-qbb-api"
  api_key: "${FENGNIAO_API_KEY}"
  timeout: 30

# 浏览器抓取（爱企查公司详情页）。profile_dir 必须是一个已经登录过的用户数据目录：
# 空的 profile 等于无凭据请求，抓取会直接拒绝。
browser:
  enabled: true
  chrome_path: ""                       # 留空则按平台默认路径找 Chrome/Edge
  profile_dir: "C:/unimap-chrome-profile"
  virtual_time_budget_ms: 8000
  timeout: 60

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
| 5 引擎 API 查询（API Key 认证） | ✅ |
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
| 凭据加密存储与适配器热更新 | ✅ |
| 多凭据池（配置顺序换 Key、失败分类、共享额度分组、冷却记忆跨热更新保留） | ✅ |
| API / Skill / CLI 统一 Executor 管线与等价契约测试 | ✅ |
| 异步查询（任务状态、进度事件、取消、超时） | ✅ |
| 无远端请求的路由预览 | ✅ |
| ICP 备案查询（八种类型分组返回） | ✅ |
| 域名可达性验证（Mode 9.3–9.5，不需要凭据与额度） | ✅ |
| 企业工商与风险查询（风鸟，11 个维度 + 尽调方案，多 Key 槽位） | ✅ |
| 浏览器抓取渲染后 DOM（登录态留在浏览器 profile，含虚拟时间卡住的回退） | ✅ |
| 爱企查公司详情页解析（`fetch_company_page` / `unimap-cli company page`） | ✅ |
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
