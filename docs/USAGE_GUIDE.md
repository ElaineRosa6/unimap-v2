# UniMap v2 使用指南

## 概述

UniMap v2 是 AI Agent 的网络空间资产侦察 Skill，支持绕过登录墙免费使用搜索引擎网页版额度。

## 快速开始

### 1. 安装

```bash
# 克隆项目
git clone https://github.com/ElaineRosa6/unimap-v2.git
cd unimap-v2

# 构建
go build -o unimap ./cmd/unimap-web
```

### 2. 配置

```bash
# 复制配置文件
cp configs/config.yaml.example configs/config.yaml

# 编辑配置文件
vim configs/config.yaml
```

### 3. 运行

```bash
# 启动服务
./unimap

# 或者直接运行
go run ./cmd/unimap-web
```

## 认证模式

UniMap v2 支持三种认证模式：

### 模式 1: API Key（付费）

使用付费 API Key，消耗配额。

```yaml
engines:
  fofa:
    enabled: true
    api_key: "your_api_key"
    email: "your_email"
  hunter:
    enabled: true
    api_key: "your_api_key"
```

### 模式 2: Cookie（免费，手动）

使用网页版免费额度，需要手动获取 Cookie。

```yaml
engines:
  fofa:
    enabled: true
    cookies:
      - name: "fofa_token"
        value: "your_token"
        domain: ".fofa.info"
```

**获取 Cookie 方法：**
1. 在浏览器中登录搜索引擎网页版
2. 打开开发者工具（F12）
3. 切换到 Application/Storage 标签
4. 复制 Cookie 值

### 模式 3: 浏览器自动登录（免费）

自动登录获取 Cookie，免费使用网页版额度。

```yaml
engines:
  fofa:
    enabled: true
    browser_auth: true
    username: "your_username"
    password: "your_password"
```

## API 接口

### 搜索引擎查询

```bash
# 使用原生查询语法
curl -X POST http://localhost:8449/api/v2/query \
  -H "Content-Type: application/json" \
  -d '{
    "queries": {
      "fofa": "title=\"login\"",
      "hunter": "title=\"登录\""
    },
    "page_size": 100
  }'
```

### ICP 备案查询

需要先配置 `icp.enabled: true` 与 `icp.base_url`（指向独立的 ICP_Query 服务），否则接口返回 503、
`query_icp` 技能也不会出现在工具列表里。

```bash
# 只查网站备案（默认类型）
curl -X POST http://localhost:8449/api/v2/icp/query \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{"search": "example.com"}'

# 同一个关键词查多种类型：完整单位名、根域名、主备案号都行（字符精确匹配，简称查不到）
curl -X POST http://localhost:8449/api/v2/icp/query \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{"search": "深圳市腾讯计算机系统有限公司", "types": ["web", "app", "mapp"], "page_size": 10}'
```

返回按类型分组，每种类型自带 `total` 与 `results`；某一种类型失败时在该分组带 `error`，其它分组照常返回。
每个分组还带 `outcome`：`ok` 表示有记录，`empty_unverified` 表示上游成功返回零条——这既可能是真的没有备案，
也可能是上游限流被吞掉，不能据此断言"没有备案"；其余取值（`rate_limited`/`timeout`/`canceled`/`upstream_error`）
说明该类型本身没答上来。`page_size` 上限 40，超出会收敛并在 `page_size_note` 说明；翻页请沿用返回的 `page_size`。

### 子域名发现

```bash
curl -X POST http://localhost:8449/api/v2/pdtools/subfinder \
  -H "Content-Type: application/json" \
  -d '{
    "domain": "example.com",
    "all_sources": true
  }'
```

### 端口扫描

```bash
curl -X POST http://localhost:8449/api/v2/pdtools/naabu \
  -H "Content-Type: application/json" \
  -d '{
    "target": "example.com",
    "top_ports": 1000,
    "rate": 1000
  }'
```

### HTTP 探测

```bash
curl -X POST http://localhost:8449/api/v2/pdtools/httpx \
  -H "Content-Type: application/json" \
  -d '{
    "targets": ["example.com", "test.com"],
    "title": true,
    "status_code": true,
    "tech_detect": true
  }'
```

### 漏洞扫描

```bash
curl -X POST http://localhost:8449/api/v2/pdtools/nuclei \
  -H "Content-Type: application/json" \
  -d '{
    "targets": ["https://example.com"],
    "severity": "critical,high"
  }'
```

### 自动化工作流

```bash
curl -X POST http://localhost:8449/api/v2/pdtools/workflow \
  -H "Content-Type: application/json" \
  -d '{
    "target": "example.com",
    "mode": "active",
    "scenario": "pentest"
  }'
```

## 搜索引擎查询语法

### FOFA

```
# 基础查询
title="login"
ip="1.2.3.4"
port="80"

# 组合查询
title="login" && country="CN"
ip="1.2.3.4" && port="443"
```

### Hunter

```
# 基础查询
title="登录"
ip.ip="1.2.3.4"
port=80

# 组合查询
title="登录" && country.code="CN"
ip.ip="1.2.3.4" && port=443
```

### ZoomEye

```
# 基础查询
app:"nginx"
ip:"1.2.3.4"
port:80

# 组合查询
app:"nginx" && country:CN
ip:"1.2.3.4" && port:443
```

### Quake

```
# 基础查询
service:"HTTP"
ip:"1.2.3.4"
port:80

# 组合查询
service:"HTTP" && country:"CN"
ip:"1.2.3.4" && port:443
```

## ProjectDiscovery 工具

### 子域名发现 (subfinder)

```bash
# 基础用法
subfinder -d example.com

# 使用所有数据源
subfinder -d example.com -all

# 递归发现
subfinder -d example.com -recursive
```

### 端口扫描 (naabu)

```bash
# 扫描 Top 100 端口
naabu -host example.com -top-ports 100

# 扫描指定端口
naabu -host example.com -p 80,443,8080

# SYN 扫描（需要 root）
sudo naabu -host example.com -s syn
```

### HTTP 探测 (httpx)

```bash
# 基础探测
echo "example.com" | httpx

# 获取标题和状态码
echo "example.com" | httpx -title -status-code

# 技术栈识别
echo "example.com" | httpx -tech-detect
```

### 漏洞扫描 (nuclei)

```bash
# 更新模板
nuclei -ut

# 扫描目标
nuclei -u https://example.com

# 使用特定严重级别
nuclei -u https://example.com -severity critical,high
```

## 工作流场景

### SRC 安全应急响应中心

```json
{
  "target": "example.com",
  "mode": "active",
  "scenario": "src"
}
```

### 红队行动

```json
{
  "target": "example.com",
  "mode": "stealth",
  "scenario": "redteam"
}
```

### 渗透测试

```json
{
  "target": "example.com",
  "mode": "active",
  "scenario": "pentest"
}
```

### Bug Bounty

```json
{
  "target": "example.com",
  "mode": "aggressive",
  "scenario": "bugbounty"
}
```

## 常见问题

### Q: Cookie 模式和 API Key 模式有什么区别？

A: 
- API Key 模式：使用付费 API，消耗配额，稳定性高
- Cookie 模式：使用网页版免费额度，不消耗配额，但 Cookie 可能过期

### Q: 如何获取 Cookie？

A:
1. 在浏览器中登录搜索引擎网页版
2. 打开开发者工具（F12）
3. 切换到 Application/Storage 标签
4. 复制 Cookie 值

### Q: 浏览器自动登录安全吗？

A: 浏览器模式会在本地启动 Chrome 并自动登录，密码只在本地使用，不会发送到第三方。

### Q: 支持哪些搜索引擎？

A: 目前支持 FOFA、Hunter、ZoomEye、Quake、Shodan。

### Q: 如何配置代理？

A:

```yaml
proxy:
  enabled: true
  http: "http://127.0.0.1:7890"
  socks5: "socks5://127.0.0.1:7891"
```

## 更多文档

- [架构设计](docs/ARCHITECTURE.md)
- [ProjectDiscovery 集成计划](docs/PDTOOLS_INTEGRATION_PLAN.md)
- [Skill API 文档](skills/unimap-cyber-recon/SKILL.md)
