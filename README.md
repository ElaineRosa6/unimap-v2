# UniMap v2.0

> AI-driven cyber-space asset reconnaissance proxy

## Overview

UniMap v2.0 is a complete rewrite of the UniMap project, redesigned as an **AI-driven cognitive proxy** for cyber-space asset reconnaissance.

## Key Upgrades from v1.x

| Feature | v1.x | v2.0 |
|---------|------|------|
| **Positioning** | Query tool | AI cognitive proxy |
| **Engine Extensibility** | Hardcoded adapters | Plugin-based registry |
| **AI Integration** | None | Native Skill + MCP support |
| **Data Validation** | Raw API results | Port verification + annotation |
| **Authentication** | Manual cookie input | Auto-sync + renewal |
| **Quota Management** | None | Cost-aware query routing |

## Architecture

```
┌──────────────────────────────────────────────────────────┐
│                   AI Agent (Your Assistant)               │
│         Intent understanding, multi-turn conversation     │
└──────────────────────┬───────────────────────────────────┘
                       │ Tool Calls (MCP)
                       ▼
┌──────────────────────────────────────────────────────────┐
│              AI Skill Layer (TypeScript)                  │
│   Quota management, auth coordination, query decision     │
└──────────────────────┬───────────────────────────────────┘
                       │ HTTP/WebSocket
                       ▼
┌──────────────────────────────────────────────────────────┐
│           UniMap Server (Go - Execution Layer)            │
│   Auth proxy, query execution, asset verification         │
──────────────────────────────────────────────────────────┘
                       │
                       ▼
    Engine Websites (login wall)  ←→  Engine APIs
```

## Core Modules

### Server (Go)
- **Engine Registry** — Plugin-based engine adapter system (YAML configurable)
- **Auth Proxy** — Cookie management, login wall bypass
- **Query Router** — Smart routing (API vs browser, fallback strategy)
- **Asset Verifier** — Port liveness verification (TCP/HTTP/TLS probes)
- **Annotation Engine** — Time/confidence/risk annotation

### Skill (TypeScript - planned)
- `search_assets` — Asset query with quota awareness
- `get_quota_status` — Quota and balance check
- `get_engine_info` — Engine capabilities and query syntax
- `get_auth_status` — Authentication status check
- `estimate_query_cost` — Cost estimation before execution

## Quick Start

```bash
# Configure API keys
cp configs/config.yaml.example configs/config.yaml
# Edit configs/config.yaml

# Build and run
go run ./cmd/unimap-web

# CLI usage
go run ./cmd/unimap-cli -q 'port="80"' -e fofa,hunter
```

## Supported Engines

| Engine | API | Browser | Status |
|--------|-----|---------|--------|
| FOFA | ✓ | ✓ | Built-in |
| Hunter | ✓ | ✓ | Built-in |
| ZoomEye | ✓ | ✓ | Built-in |
| Quake | ✓ | ✓ | Built-in |
| Shodan | ✓ | - | Planned |
| Custom | ✓ | ✓ | via YAML |

## Configuration

```yaml
# configs/config.yaml
engines:
  fofa:
    enabled: true
    api_key: "${FOFA_API_KEY}"
    email: "${FOFA_EMAIL}"
    
screenshot:
  enabled: true
  engine: cdp  # cdp | extension
```

## Documentation

- [Refactor Plan](docs/UNIMAP_V2_REFACTOR_PLAN.md) — Complete v2.0 architecture design
- [Architecture](docs/ARCHITECTURE.md) — System architecture details
- [API Reference](docs/API.md) — REST API documentation
- [Plugin Guide](docs/PLUGIN_DEVELOPMENT_GUIDE.md) — Engine plugin development

## License

(To be determined)
