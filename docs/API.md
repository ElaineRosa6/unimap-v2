# UniMap v2.0 API Reference

Base URL: `http://localhost:8080/api/v1`

## Authentication

All API endpoints require an API key passed in the `Authorization` header:

```
Authorization: Bearer <your-api-key>
```

## Endpoints

### Search Assets

**POST** `/search`

Execute a network asset search query.

**Request Body:**
```json
{
  "query": "port=\"80\" && country=\"CN\"",
  "engines": ["fofa", "hunter"],
  "max_assets": 1000,
  "verify_alive": true,
  "capture_screenshot": false
}
```

**Response:**
```json
{
  "assets": [
    {
      "id": "fofa_1.2.3.4_80",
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
        "service": "http",
        "version": "1.18.0"
      },
      "annotations": {
        "risk_level": "medium",
        "freshness": 0.8,
        "cross_verified": true
      }
    }
  ],
  "total": 856,
  "duplicates": 126,
  "stats": {
    "engines_used": ["fofa", "hunter"],
    "channel": "api",
    "execution_time": 12500000000,
    "verified_count": 856,
    "alive_count": 743,
    "dead_count": 113
  },
  "quota_consumed": {
    "fofa": 85.6,
    "hunter": 42.8
  }
}
```

### Get Auth Status

**GET** `/auth/status/{engine}`

Get authentication status for a specific engine.

**Response:**
```json
{
  "engine": "fofa",
  "has_api_key": true,
  "api_key_balance": 1500.0,
  "is_browser_logged": false,
  "last_check_time": "2026-05-07T10:30:00Z"
}
```

**GET** `/auth/status`

Get authentication status for all engines.

### Set API Key

**POST** `/auth/{engine}/apikey`

Set API key for an engine.

**Request Body:**
```json
{
  "key": "your-api-key",
  "email": "your-email@example.com"
}
```

### Get Engine Info

**GET** `/engine/{engine}`

Get engine metadata and capabilities.

**Response:**
```json
{
  "name": "fofa",
  "type": "both",
  "auth_method": "api_key",
  "query_syntax": "Supports: ip, port, protocol, country...",
  "rate_limit": {
    "qps": 5,
    "requests_per_minute": 60,
    "requests_per_day": 10000
  },
  "cost_model": {
    "cost_per_query": 1.0,
    "cost_per_asset": 0.1,
    "free_quota": 100
  },
  "enabled": true
}
```

**GET** `/engine`

List all available engines.

### Estimate Query Cost

**POST** `/estimate`

Estimate query cost before execution.

**Request Body:**
```json
{
  "query": "port=\"80\"",
  "engines": ["fofa", "hunter"],
  "max_assets": 1000
}
```

**Response:**
```json
{
  "fofa": 101.0,
  "hunter": 50.5
}
```

### Health Check

**GET** `/health`

Check server health status.

**Response:**
```json
{
  "status": "healthy",
  "version": "2.0.0",
  "engines_loaded": 4,
  "uptime": 86400
}
```
