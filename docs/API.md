# UniMap v2.0 API Reference

> Base URL: `http://localhost:8080`
> AI Skill API (v2) 详细规范将在阶段 6 产出，本文档为当前可用 API 的参考。

---

## Authentication

API Key 通过 `Authorization` Header 传递（URL 参数方式已废弃）：

```
Authorization: Bearer <your-api-key>
```

Admin Token 通过 Session Cookie 传递（Web UI 登录后自动设置）。

---

## v1 API（当前可用）

### Search Assets

**POST** `/api/query`

```json
{
  "query": "port=\"80\" && country=\"CN\"",
  "engines": ["fofa", "hunter"],
  "max_assets": 1000,
  "verify_alive": true
}
```

**Response:**
```json
{
  "assets": [{
    "ip": "1.2.3.4",
    "port": 80,
    "protocol": "http",
    "title": "Login Page",
    "server": "nginx/1.18",
    "source": "fofa",
    "sources": ["fofa", "hunter"],
    "verification": {
      "status": "open",
      "confidence": 0.95,
      "service": "http"
    },
    "annotations": {
      "risk_level": "medium",
      "freshness": 0.8,
      "cross_verified": true
    }
  }],
  "total": 856,
  "duplicates": 126
}
```

### Get Auth Status

**GET** `/api/cookies/login-status`

### Health Check

**GET** `/health`

**Response:**
```json
{
  "status": "healthy",
  "version": "2.0.0"
}
```

---

## v2 API（阶段 6 产出，规划中）

### Query with Mode

**POST** `/api/v2/query`

```json
{
  "query": "port=\"80\" && country=\"CN\"",
  "mode": "balanced",
  "engines": [],
  "max_assets": 1000,
  "verify_alive": true,
  "min_reliability": 2
}
```

mode 可选值：`comprehensive` | `balanced` | `ai_recommended`

### Route Preview

**GET** `/api/v2/route/preview?query=port%3D%2280%22&mode=balanced`

返回路由决策和理由，不执行查询。

### Engine Capabilities

**GET** `/api/v2/capabilities`

返回所有已注册引擎的能力描述、认证状态、配额信息。

### Error Format

所有 v2 错误响应统一格式：

```json
{
  "error_code": "ENGINE_AUTH_EXPIRED",
  "message": "FOFA API key has expired",
  "suggestion": "Update API key via /api/v2/auth/fofa/apikey",
  "retryable": false
}
```
