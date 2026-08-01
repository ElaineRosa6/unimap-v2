# UniMap v2 API Reference

> Base URL: `http://localhost:8449`

## 认证与权限

请求使用以下任一 Header：

```http
Authorization: Bearer <API_KEY>
X-API-Key: <API_KEY>
```

| 权限 | 路由类别 |
|---|---|
| `api:read` | 健康、引擎、能力、配额、认证状态、工具列表 |
| `api:execute` | 查询、资产验证、ICP 与 PDTools 执行 |
| `api:write` | 引擎 API Key/Cookie 更新 |
| `admin` | 全部权限 |

## v2 路由

### 查询与资产

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | `/api/v2/query` | `api:execute` | 多引擎原生语法查询 |
| POST | `/api/v2/query/sync` | `api:execute` | 同步查询 |
| POST | `/api/v2/search` | `api:execute` | 按工作流模式执行查询、处理与标注 |
| POST | `/api/v2/verify` | `api:execute` | 真实 TCP 端口与协议验证 |

查询示例：

```bash
curl -X POST http://localhost:8449/api/v2/query \
  -H "X-API-Key: $UNIMAP_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"queries":{"fofa":"title=\"login\"","shodan":"http.title:login"},"page_size":50}'
```

资产验证示例：

```json
{
  "assets": [
    {"ip": "192.0.2.10", "port": 443}
  ]
}
```

响应包含 `status`、`confidence`、`response_time_ms`、`service`、`version` 和 `verified_at`。单次最多验证 1000 项。

### 引擎、能力与配额

| 方法 | 路径 | 权限 |
|---|---|---|
| GET | `/api/v2/engines` | `api:read` |
| GET | `/api/v2/capabilities` | `api:read` |
| GET | `/api/v2/capabilities/{engine}` | `api:read` |
| GET | `/api/v2/quota` | `api:read` |
| GET | `/api/v2/quota/{engine}` | `api:read` |
| GET | `/api/v2/health` | `api:read` |

### 凭据管理

| 方法 | 路径 | 权限 |
|---|---|---|
| GET | `/api/v2/auth/status` | `api:read` |
| POST | `/api/v2/auth/{engine}/apikey` | `api:write` |
| POST | `/api/v2/auth/{engine}/cookies` | `api:write` |

API Key 请求：

```json
{"api_key":"ENGINE_API_KEY","email":"fofa-account@example.test"}
```

`email` 仅官方 `fofa.info` API 必填；兼容的第三方 FOFA API 只需 `api_key`。端点由 `engines.fofa.base_url` 决定。写入成功后，凭据使用 AES-256-GCM 加密保存，并原子热替换对应引擎适配器。

Cookie 请求：

```json
{
  "cookies":{"fofa_token":"COOKIE_VALUE"},
  "domain":".fofa.info",
  "ttl":86400
}
```

`domain` 可省略，服务会按引擎填充默认域；`ttl` 默认 24 小时，最大 30 天。到期 Cookie 会从加密存储删除，并停用对应认证状态。Shodan 仅支持 API Key。

凭据文件由 `web.auth.credential_store` 与 `web.auth.credential_key_file` 配置。生产环境可通过 `UNIMAP_CREDENTIAL_KEY` 提供 Base64 编码的 32 字节主密钥。

### ICP 与 ProjectDiscovery

| 方法 | 路径 | 权限 |
|---|---|---|
| POST | `/api/v2/icp/query` | `api:execute` |
| GET | `/api/v2/pdtools/tools` | `api:read` |
| POST | `/api/v2/pdtools/subfinder` | `api:execute` |
| POST | `/api/v2/pdtools/naabu` | `api:execute` |
| POST | `/api/v2/pdtools/httpx` | `api:execute` |
| POST | `/api/v2/pdtools/nuclei` | `api:execute` |
| POST | `/api/v2/pdtools/workflow` | `api:execute` |

## Skill API

主路由为 `/skill/v1/`，`/mcp/v1/` 保留兼容映射，均要求 `api:execute`。

| 方法 | 路径 |
|---|---|
| GET/POST | `/skill/v1/tools` |
| GET | `/skill/v1/tools/{name}` |
| POST | `/skill/v1/execute` |
| POST | `/skill/v1/call` |
| GET | `/skill/v1/schema` |
| GET | `/skill/v1/schema/{name}` |

## 结果持久化

启用 `persistence.enabled` 后，每次非缓存查询都会在 `persistence.directory` 写入权限受限的 JSON 快照。`retention_days` 控制保留时间，`max_records` 控制文件总数。

## 统一响应

成功：

```json
{"success":true,"data":{}}
```

失败：

```json
{"success":false,"error":{"code":"invalid_request","message":"invalid JSON body"}}
```
