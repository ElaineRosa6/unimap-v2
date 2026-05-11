---
name: unimap-cyber-recon
description: AI-driven cyber-space asset reconnaissance skill. Executes native engine queries across multiple search engines with quota awareness, authentication coordination, and asset verification.
---

# UniMap Cyber Recon Skill

AI-driven cyber-space asset reconnaissance skill for executing native engine queries across multiple search engines.

## Architecture

UniMap v2 follows a clear separation of concerns:
- **AI Agent**: Responsible for intelligent decisions, understanding user intent, selecting appropriate search engines, and generating native engine queries
- **UniMap Go Service**: Responsible for execution, authentication, rate limiting, result normalization, deduplication, and verification

The skill provides tools to execute queries that the AI Agent has already formulated as native engine syntax.

## Tools

### search_assets

Execute native engine queries to retrieve network space assets (IP, ports, services, etc.)

**Parameters:**
- `queries` (object, required): Native engine queries map where keys are engine names and values are engine-specific query strings
  - Example: `{"fofa": "ip=\"1.1.1.1\"", "hunter": "ip=1.1.1.1"}`
- `max_assets` (number): Maximum assets to return (default: 1000)
- `verify_alive` (boolean): Whether to verify port liveness (default: true)
- `capture_screenshot` (boolean): Whether to capture screenshot (default: false)

**Alternative Parameters:**
- `query` (string, required): Single query string to be executed across specified engines
- `engines` (array, required): Target engine list (e.g., ["fofa", "hunter"])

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
- `queries` (object, required): Native engine queries map
- `engines` (array, required): Target engines (when using single query format)
- `max_assets` (number): Maximum assets (default: 1000)

## Configuration

Set `UNIMAP_SERVER_URL` environment variable to point to the UniMap server.
Set `UNIMAP_API_KEY` for authentication (optional).
