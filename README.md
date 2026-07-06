# UniMap v2

> AI Agent 网络空间资产侦察 Skill - 绕过登录墙，免费使用网页版额度

## 核心价值

**为什么需要 UniMap？**

| 场景 | 问题 | UniMap 解决方案 |
|------|------|----------------|
| API 太贵 | Shodan/FOFA/Hunter API 需要付费 | 浏览器模式绕过登录墙，使用网页版免费额度 |
| 登录墙阻挡 | 网页版需要登录才能查询 | Cookie 认证 + 浏览器自动化 |
| AI Agent 集成 | 搜索引擎没有 Skill 接口 | 统一 API + MCP Server |
| 多引擎管理 | 每个引擎 API 不同 | 统一查询接口 |

**与 uncover 的区别：**

| 功能 | uncover | UniMap v2 |
|------|---------|-----------|
| API 查询 | 支持 | 支持 |
| Cookie 查询 | 不支持 | 支持 |
| 浏览器模式 | 不支持 | 支持 |
| 登录墙绕过 | 不支持 | 核心功能 |
| 配额追踪 | 不支持 | 支持 |
| AI Agent 集成 | CLI 工具 | Skill 服务 |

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
│                                          │
│ 3. 浏览器模式（免费）                    │
│    → 启动浏览器，登录后采集数据          │
└─────────────────────────────────────────┘
        ↓
适配器执行搜索 + 标准化结果
        ↓
统一结果返回给 AI Agent
```

> **架构简化**：AI Agent 直接生成各搜索引擎的原生查询语法（如 FOFA 的 `ip="1.2.3.4"`），无需中间翻译层。适配器只负责执行搜索和标准化返回结果。

## 支持的搜索引擎

| 引擎 | API 模式 | Cookie 模式 | 浏览器模式 | 免费额度 |
|------|----------|-------------|------------|----------|
| FOFA | 支持 | 支持 | 支持 | 100 次/天 |
| Hunter | 支持 | 支持 | 支持 | 有限 |
| ZoomEye | 支持 | 支持 | 支持 | 有限 |
| Quake | 支持 | 支持 | 支持 | 有限 |
| Shodan | 支持 | 不支持 | 不支持 | 100 次/月 |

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

# 方式 C: 浏览器模式（免费，自动登录）
engines:
  fofa:
    browser_auth: true
    username: "your_username"
    password: "your_password"

# 3. 构建运行
go build -o unimap ./cmd/unimap-web
./unimap
```

## Skill 工具

| 工具 | 说明 | 认证方式 |
|------|------|----------|
| search_assets | 搜索引擎查询 | API/Cookie/浏览器 |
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
    # 认证方式优先级：api_key > cookies > browser
    api_key: ""           # 方式 A: API Key
    email: ""
    cookies: []           # 方式 B: Cookie
    browser_auth: false   # 方式 C: 浏览器模式
    username: ""
    password: ""
    
  hunter:
    enabled: true
    browser_auth: true
    username: "your_username"
    password: "your_password"

# 代理配置（可选）
proxy:
  enabled: true
  http: "http://127.0.0.1:7890"
```

## 文档

- [使用指南](docs/USAGE_GUIDE.md)
- [架构设计](docs/ARCHITECTURE.md)
- [ProjectDiscovery 集成计划](docs/PDTOOLS_INTEGRATION_PLAN.md)
- [Skill API 文档](skills/unimap-cyber-recon/SKILL.md)

## 许可证

(待定)
