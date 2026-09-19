# UniMap v2 使用指南

## 概述

UniMap v2 是 AI Agent 的网络空间资产侦察 Skill：通过各引擎官方 API 查询网络空间资产，并把结果归一化后交给 Agent。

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

五家空间搜索引擎（FOFA/Hunter/ZoomEye/Quake/Shodan）都只走官方 API Key 一条通道：Cookie/浏览器
登录态通道按决议移除，写进配置也不会生效。

```yaml
engines:
  fofa:
    enabled: true
    api_key: "your_api_key"
    email: "your_email"     # 官方 fofa.info 必填；第三方兼容 API 可留空
  hunter:
    enabled: true
    api_key: "your_api_key"
```

一台引擎可以配多把 Key：`credentials` 列表里的槽位按书写顺序排在 `api_key` 之后，只有前一把出现
凭据级失败（无效、被限流、额度耗尽）才轮到它们。规则见 [API.md](API.md) 的“多凭据池”。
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

### 域名可达性验证

不需要任何凭据，也不查引擎，所以不消耗额度。对应参考包 Mode 9.3–9.5：DNS 解析、HTTP(S) 可达、
页面类型与重点标签。

```bash
curl -X POST http://localhost:8449/api/v2/reachability/check \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -d '{"domains": ["vpn.example.com", "https://admin.example.com/portal"]}'
```

返回 `{checked, counts, priority, results}`：`counts` 按分级计数（五个分级都会出现，0 也写出），
`priority` 是带重点标签或独立 IP 段的域名（按输入顺序），`results` 与输入等长且同序。裸域名先试
HTTPS、失败再试 HTTP；单次上限 200 个域名，每个域名 10 秒，并发 8。

拿不到的字段留空或缺席：没有 `cloud_hint` 说明 PTR 反查没认出云厂商，不代表它不在云上；
`tls_checked: false` 表示这次根本没握过手（目标是 http），此时 `tls_verified` 没有意义。证书校验失败时仍会把页面取回来，
`tls_verified: false` 与 `tls_error` 原文一起给出——两个事实一起报。

`independent_segment` 只在批内相对判定：多数域名落在同一个 /24 才构成基线，单域名探测永远不打这个标签。
判定规则与字段含义见 [API.md](API.md) 的"域名可达性验证"一节。

### 浏览器抓取（渲染后 DOM）

给"数据在登录态之后、且由前端异步渲染"的页面用（爱企查这类）。抓取交给本机浏览器，Cookie
留在浏览器的用户数据目录里；v2 不接收、也不写任何 Cookie 明文，只发一条本地进程命令。

```bash
# 1. 用一个专门的用户数据目录启动浏览器，并在里面登录目标站点（只需要做一次）
chrome.exe --user-data-dir="C:\unimap-chrome-profile"

# 2. 在配置里指向同一个目录
#    browser:
#      enabled: true
#      profile_dir: "C:\unimap-chrome-profile"

# 3. 确认能力可用（不会启动浏览器，只检查配置与路径）
unimap-cli browser status

# 4. 抓取渲染完成后的 DOM
unimap-cli browser capture --url "https://example.com/company/xxx" --out page.html
```

`profile_dir` 为空或目录不存在时抓取直接拒绝：新建一个空 profile 去请求目标站点，等于发一次
不带 Cookie 的请求，这是明令禁止的那件事。`--timeout` 可以临时覆盖 `browser.timeout`（秒）。

能力边界：一次只抓一个 URL；不能点击、不能滚动、不能等待某个元素出现——只等"加载完成 + 虚拟
时间预算（`browser.virtual_time_budget_ms`）跑完"，需要交互才出数据的页面抓不到。DOM 超过
`browser.max_output_bytes` 时报错而不是截断，截断的 HTML 解析出来是错的。

`capture` 没有 HTTP 接口，只有 CLI：它能把宿主机上任意 URL 经登录态取回来。按用途暴露的入口是
下面两个（`fetch_company_page` 技能与 `unimap-cli company page`，只接受爱企查公司详情页），
不是一个通用的 URL 取回器。

### 爱企查公司详情页

```bash
# 只接受 /company_detail_<pid>：搜索页在 headless 下必然撞上百度安全验证
unimap-cli company page --url "https://aiqicha.baidu.com/company_detail_66737550276977"
unimap-cli company page --url "https://aiqicha.baidu.com/company_detail_66737550276977" --format summary
```

它复用上面那条浏览器通道，读回页面自带的 `window.pageData.result`：企业全称、统一社会信用代码、
注册号、法定代表人、注册资本、成立日期、经营状态、注册地址、经营范围、行业四级分类、电话邮箱官网、
企业简介、疑似最终受益人、页面刷新时间。页签后面的股东、主要人员、对外投资、变更记录要点击才加载，
这个入口拿不到；返回里字段为空只说明页面没显示这一项（页面用 `-` 占位），不代表现实里没有。
详情页的这批字段是公开数据，匿名也能看到，所以 `logged_in: false` 只是说明这次渲染没带登录态。
技能名是 `fetch_company_page`，没配 `browser.enabled` 或 profile 目录不可用时它不注册。

### 企业查询（风鸟）

企业工商与风险数据走风鸟（Riskbird）的接口，只认中文企业名：先模糊搜索定主体，之后所有维度都用
同一个 `entid` 查。

```bash
# 列出可查维度（版本号、中文名、字段要点、逐维度怪癖）与尽调方案
unimap-cli company dimensions

# 用工商全称查基本信息——只有全称才可能自动定主体
unimap-cli company query --company "腾讯云计算（北京）有限责任公司" --dimension B1

# 简称命中多家时返回候选；确认后用 entid 继续，不要按简称猜
unimap-cli company query --company "腾讯" --dimension B2
unimap-cli company query --entid "757HLcSHedY" --dimension B2

# 维度也可以写中文名或上游关键词表的说法
unimap-cli company query --company "腾讯云计算（北京）有限责任公司" --dimension 股东

# 尽调：一次定主体、按顺序查完 11 个维度
unimap-cli company query --company "腾讯云计算（北京）有限责任公司" --dimension 尽调 --format summary
```

HTTP 与技能是同一份客户端：`POST /api/v2/company/query`（见 [API.md](API.md) 的"企业查询（风鸟）"），
技能名 `query_company`。没配 `fengniao.api_key`（或 `fengniao.credentials`）时技能不注册、接口返回 503。

判断"有没有风险"看 `upstream_total`，不要看记录条数：一个维度单次最多回 5 条、分页参数无效，
`upstream_total` 大于 `record_count` 时 `records_truncated` 为 `true`。`outcome` 里 `empty`
（上游答了这个维度没有记录）、`no_match`（没有一家企业匹配这个名字）和 `ambiguous`（命中多家，
必须确认）都不是故障；凭据被拒或当日额度用尽才是错误，会带 `outcome` 回到调用方。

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

### Q: 凭据怎么保存？

A: 通过 `POST /api/v2/auth/{engine}/apikey` 写入的 Key 使用 AES-256-GCM 加密保存到
`web.auth.credential_store` 指定的文件，并原子热替换对应引擎适配器；配置文件里的 Key 保持明文，
改配置需重启生效。

### Q: 支持哪些搜索引擎？

A: 目前支持 FOFA、Hunter、ZoomEye、Quake、Shodan，五家都只支持官方 API Key。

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
