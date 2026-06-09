# UniMap v2

> AI Agent 网络空间资产侦察 Skill - 绕过登录墙，自动化红队信息收集

## 定位

UniMap v2 是 AI Agent 的网络空间资产查询插件，核心目标：

- **绕过登录墙** - 通过 API Key / Cookie 认证，让 AI Agent 直接调用搜索引擎 API
- **自动化信息收集** - 集成多引擎查询 + ProjectDiscovery 工具生态
- **红队专用** - 专注资产发现、子域名枚举、端口扫描、漏洞探测

## 架构

```
AI Agent (Cursor/Claude/etc)
  ↓ Skill Tool Calls
UniMap Skill (TypeScript)
  ↓ HTTP API
UniMap Service (Go)
  ├── 搜索引擎适配层 (FOFA/Hunter/ZoomEye/Quake/Shodan)
  ├── ICP 备案查询 (自定义 API)
  └── ProjectDiscovery 工具集成
      ├── subfinder - 子域名发现
      ├── naabu - 端口扫描
      ├── httpx - HTTP 探测
      └── nuclei - 漏洞扫描 (可选)
```

## 核心功能

### 搜索引擎查询
- FOFA、Hunter、ZoomEye、Quake、Shodan
- 原生引擎查询语法，AI Agent 负责生成查询
- 结果归一化、ip:port 去重

### ICP 备案查询
- 支持自定义 API 地址
- 域名备案信息查询

### ProjectDiscovery 工具集成
- **subfinder** - 子域名枚举
- **naabu** - 端口扫描
- **httpx** - HTTP 探测
- **nuclei** - 漏洞扫描 (可选开启)

### 代理支持
- 所有工具统一代理配置
- 支持 HTTP/SOCKS5
- 按工具分别配置

## Skill 工具

| 工具 | 说明 |
|------|------|
| `search_assets` | 多引擎资产查询 |
| `query_icp` | ICP 备案查询 |
| `discover_subdomains` | 子域名发现 (subfinder) |
| `scan_ports` | 端口扫描 (naabu) |
| `probe_http` | HTTP 探测 (httpx) |
| `scan_vulns` | 漏洞扫描 (nuclei, 可选) |

## 快速开始

```bash
# 1. 配置
cp configs/config.yaml.example configs/config.yaml
# 编辑配置文件，填入 API Key

# 2. 构建
go build ./cmd/unimap-web

# 3. 启动
./unimap-web
```

## 配置示例

```yaml
# 搜索引擎
engines:
  fofa:
    enabled: true
    api_key: "${FOFA_API_KEY}"
    email: "${FOFA_EMAIL}"
  hunter:
    enabled: true
    api_key: "${HUNTER_API_KEY}"

# ICP 备案查询
icp:
  enabled: true
  api_url: "https://api.example.com/icp"
  api_key: "${ICP_API_KEY}"

# ProjectDiscovery 工具
pdtools:
  subfinder:
    enabled: true
    binary_path: "/usr/local/bin/subfinder"
  naabu:
    enabled: true
    binary_path: "/usr/local/bin/naabu"
  httpx:
    enabled: true
    binary_path: "/usr/local/bin/httpx"
  nuclei:
    enabled: false  # 可选开启
    binary_path: "/usr/local/bin/nuclei"

# 代理配置
proxy:
  enabled: true
  http: "http://127.0.0.1:7890"
  socks5: "socks5://127.0.0.1:7891"
```

## 文档

- [架构设计](docs/ARCHITECTURE.md)
- [配置说明](configs/config.yaml.example)

## 许可证

(待定)
