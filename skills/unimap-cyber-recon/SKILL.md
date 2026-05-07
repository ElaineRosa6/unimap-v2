---
name: unimap-cyber-recon
description: AI-driven cyber-space asset reconnaissance skill. Queries network assets (IP, ports, services) using multiple search engines with quota awareness, authentication coordination, and asset verification.
---

# UniMap Cyber Recon Skill

AI-driven cyber-space asset reconnaissance skill for querying network assets across multiple search engines.

## Tools

### search_assets

Query network space assets (IP, ports, services, etc.)

**Parameters:**
- `query` (string, required): UQL query string
- `engines` (array): Target engine list (e.g., ["fofa", "hunter"])
- `max_assets` (number): Maximum assets to return (default: 1000)
- `verify_alive` (boolean): Whether to verify port liveness (default: true)
- `capture_screenshot` (boolean): Whether to capture screenshot (default: false)

### get_quota_status

Check quota and balance status for engines.

**Parameters:**
- `engine` (string): Optional specific engine name

### get_engine_info

Get engine capabilities and query syntax.

**Parameters:**
- `engine` (string, required): Engine name

### get_auth_status

Check authentication status for an engine.

**Parameters:**
- `engine` (string, required): Engine name

### estimate_query_cost

Estimate query cost before execution.

**Parameters:**
- `query` (string, required): UQL query string
- `engines` (array, required): Target engines
- `max_assets` (number): Maximum assets (default: 1000)

## Configuration

Set `UNIMAP_SERVER_URL` environment variable to point to the UniMap server.
Set `UNIMAP_API_KEY` for authentication (optional).
