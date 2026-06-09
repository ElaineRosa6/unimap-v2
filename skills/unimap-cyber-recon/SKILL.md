---
name: unimap-cyber-recon
description: AI-driven cyber-space asset reconnaissance skill. Executes native engine queries, ICP lookups, and ProjectDiscovery tools (subfinder, naabu, httpx, nuclei) with quota awareness and proxy support.
---

# UniMap Cyber Recon Skill

AI-driven cyber-space asset reconnaissance skill for comprehensive information gathering.

## Architecture

UniMap v2 follows a clear separation of concerns:
- **AI Agent**: Responsible for intelligent decisions, understanding user intent, selecting appropriate search engines, and generating native engine queries
- **UniMap Go Service**: Responsible for execution, authentication, rate limiting, result normalization, and tool integration

## Tools

### search_assets

Execute native engine queries to retrieve network space assets (IP, ports, services, etc.)

**Parameters:**
- `queries` (object, required): Native engine queries map where keys are engine names and values are engine-specific query strings
  - Example: `{"fofa": "ip=\"1.1.1.1\"", "hunter": "ip=1.1.1.1"}`
- `max_assets` (number): Maximum assets to return (default: 1000)

**Alternative Parameters:**
- `query` (string, required): Single query string to be executed across specified engines
- `engines` (array, required): Target engine list (e.g., ["fofa", "hunter"])

### query_icp

Query ICP (Internet Content Provider) registration information for a domain.

**Parameters:**
- `domain` (string, required): Domain name to query (e.g., "example.com")

### discover_subdomains

Discover subdomains using subfinder (passive subdomain enumeration).

**Parameters:**
- `domain` (string, required): Target domain (e.g., "example.com")
- `recursive` (boolean): Enable recursive subdomain discovery (default: false)
- `all_sources` (boolean): Use all data sources (default: false)
- `sources` (array): Specific data sources to use (e.g., ["censys", "shodan"])

### scan_ports

Scan ports using naabu (fast port scanner).

**Parameters:**
- `target` (string, required): Target host, IP, or CIDR (e.g., "example.com", "192.168.1.0/24")
- `ports` (string): Port range (e.g., "80,443,8080" or "1-65535")
- `top_ports` (number): Scan top N common ports (e.g., 100, 1000)
- `rate` (number): Scan rate (packets per second)

### probe_http

Probe HTTP services using httpx (HTTP toolkit).

**Parameters:**
- `targets` (array, required): Target URLs or domains (e.g., ["https://example.com", "test.com"])
- `title` (boolean): Extract page title (default: false)
- `status_code` (boolean): Get HTTP status code (default: false)
- `tech_detect` (boolean): Detect technologies (default: false)
- `follow_redirect` (boolean): Follow redirects (default: false)

### scan_vulns

Scan vulnerabilities using nuclei (vulnerability scanner).

**Parameters:**
- `targets` (array, required): Target URLs (e.g., ["https://example.com"])
- `templates_path` (string): Custom templates path
- `severity` (string): Filter by severity (e.g., "critical,high" or "medium,low")

### run_workflow

Run a complete reconnaissance workflow combining multiple tools.

**Parameters:**
- `target` (string, required): Target domain or IP
- `mode` (string): Scan mode - "passive", "active", "aggressive", "stealth" (default: "active")
- `scenario` (string): Use scenario - "src", "redteam", "pentest", "bugbounty" (default: "pentest")
- `tools` (array): Tools to use (default: auto-selected based on scenario)
- `proxy` (string): Proxy URL for all tools

### list_available_tools

List all available ProjectDiscovery tools.

**Parameters:** None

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

## Supported Engines

| Engine | Status |
|--------|--------|
| FOFA | Built-in |
| Hunter | Built-in |
| ZoomEye | Built-in |
| Quake | Built-in |
| Shodan | Built-in |

## ProjectDiscovery Tools

| Tool | Function | Status |
|------|----------|--------|
| subfinder | Subdomain enumeration | Available |
| naabu | Port scanning | Available |
| httpx | HTTP probing | Available |
| nuclei | Vulnerability scanning | Optional |
| dnsx | DNS toolkit | Available |
| uncover | Exposed asset search | Available |
| tlsx | TLS analysis | Available |
| mapcidr | CIDR processing | Available |
| cdncheck | CDN detection | Available |

## Configuration

Set `UNIMAP_SERVER_URL` environment variable to point to the UniMap server.
Set `UNIMAP_API_KEY` for authentication (optional).

## Example Usage

### Search Assets
```json
{
  "queries": {
    "fofa": "domain=\"example.com\"",
    "hunter": "domain=example.com"
  },
  "max_assets": 100
}
```

### Discover Subdomains
```json
{
  "domain": "example.com",
  "all_sources": true
}
```

### Run Red Team Workflow
```json
{
  "target": "example.com",
  "mode": "stealth",
  "scenario": "redteam"
}
```
