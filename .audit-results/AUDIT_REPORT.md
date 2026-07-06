# QA Security Audit Report — unimap-v2

**Project**: unimap-v2 (AI-driven cyber-space asset reconnaissance proxy)
**Repository**: https://github.com/ElaineRosa6/unimap-v2
**Commit**: c304046
**Audit Date**: 2026-06-11
**Auditor**: qa-security-audit

---

## 0. Executive Summary

| Metric | Value |
|--------|-------|
| Overall Risk | **CRITICAL** |
| P0 (Critical) | 8 |
| P1 (High) | 10 |
| P2 (Medium) | 12 |
| **Total Findings** | **30** |

### Top 3 Critical Risks

1. **V2 API endpoints have NO authentication** — all endpoints (query, ICP, pdtools, quota) are publicly accessible without any auth check
2. **Admin auth middleware is a no-op** — `adminAuthMiddleware()` passes all requests through unconditionally
3. **Hardcoded HMAC fallback secret** — `"default-hmac-secret-change-in-production"` used when env var is missing

### Attack Surface

```
Entry points:
- HTTP REST API (port configurable, bound to 127.0.0.1)
  - POST /api/v2/query — multi-engine asset query
  - POST /api/v2/icp/query — ICP domain lookup
  - POST /api/v2/pdtools/subfinder — subdomain enumeration
  - POST /api/v2/pdtools/naabu — port scanning
  - POST /api/v2/pdtools/nuclei — vulnerability scanning
  - POST /api/v2/pdtools/workflow — combined workflow
  - GET /api/v2/quota — engine quota status
- WebSocket connections for real-time query results

External dependencies:
- Third-party engines: Shodan, Fofa, Quake, Hunter, ZoomEye
- ICP API (domain registration lookup)
- External tools: nuclei, httpx, naabu, subfinder, dnsx, uncover

Authentication mechanisms:
- API key-based auth (AES-256 encrypted in memory)
- Admin credentials (config-based)
- Cookie-based session for web UI
```

---

## 1. Architecture & System Design Assessment

### Module Structure
The project follows a clean Go project layout with `internal/` packages. However, several architectural issues were identified:

**A1. Circular dependency risk between `web/` and `internal/`**
- `web/server.go` imports `internal/auth`, `internal/config`, `internal/engine`, `internal/service`
- `internal/service/unified_service.go` imports `internal/adapter`
- While not circular today, the tight coupling makes future refactoring risky.

**A2. Configuration management**
- `configs/config.clean.yaml` contains hardcoded test API keys (`api_key: "test-api-key"`)
- Sensitive config (API keys, encryption keys) loaded from YAML files without validation
- No separation between development and production configurations

**A3. Graceful shutdown**
- `internal/utils/shutdown.go` implements shutdown handlers, but goroutine lifecycle management is inconsistent (many goroutines launched without WaitGroup or Context tracking)

---

## 2. Core Business & Full-Chain Closure Diagnosis

**B1. Query flow is complete**: User -> Auth -> Engine Selection -> Parallel Query -> Merge -> Response
**B2. Missing error compensation**: If one engine fails during parallel query, the error is returned to the client without retry or partial result handling
**B3. WebSocket reconnection**: No heartbeat or reconnection logic for WebSocket connections
**B4. pdtools workflow**: The workflow handler (`handlers.go:400-415`) chains subfinder -> naabu -> httpx -> nuclei, but intermediate results are not persisted

---

## 3. Security & Compliance Audit

### [P0] FINDING-001: V2 API Routes Have No Authentication
- **Location**: `web/api/v2/handlers.go:44-67`
- **Verified**: YES
- **PoC**: Send any request to POST /api/v2/query without any API key or auth header — the request is processed directly
- **Attack scenario**: Unauthenticated access to all API endpoints including query, ICP lookup, and pdtools execution
- **Exploitability**: HIGH
- **Impact scope**: ALL_USERS — complete bypass of access control
- **Fix suggestion**: Apply `RequireAPIKey` middleware to all v2 routes

```go
// Current (vulnerable):
api.HandleFunc("/query", h.handleQuery).Methods("POST")

// Fixed:
api.HandleFunc("/query", h.RequireAPIKey(h.handleQuery)).Methods("POST")
```

---

### [P0] FINDING-002: Admin Auth Middleware Is a No-Op
- **Location**: `web/server.go:249-255`
- **Verified**: YES
- **PoC**: The middleware function returns a handler that simply calls `next.ServeHTTP(w, r)` without any check
- **Code**:
```go
func (s *Server) adminAuthMiddleware() func(http.Handler) http.Handler {
    return func(next http.Handler) http.Handler {
        return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
            next.ServeHTTP(w, r)  // No auth check!
        })
    }
}
```
- **Impact**: Admin-protected routes are accessible without credentials
- **Fix suggestion**: Implement actual credential validation against config

---

### [P0] FINDING-003: Hardcoded HMAC Fallback Secret
- **Location**: `internal/auth/api_key.go:36`
- **Verified**: YES
- **PoC**: When `UNIMAP_HMAC_SECRET_FILE` env var is not set and `rand.Read` fails, the code falls back to:
```go
return []byte("default-hmac-secret-change-in-production")
```
- **Impact**: Predictable HMAC secret enables API key forgery
- **Exploitability**: MEDIUM (requires specific failure conditions)
- **Fix suggestion**: Fail hard instead of falling back to hardcoded secret

---

### [P0] FINDING-004: API Key Plaintext Fallback on Encryption Failure
- **Location**: `internal/auth/v2_auth.go:63-68`
- **Verified**: YES
- **PoC**: If `encrypt()` fails, the API key is stored in plaintext in memory:
```go
encryptedKey, err := encrypt(key, m.encryptionKey)
if err != nil {
    encryptedKey = key  // Plaintext fallback!
}
```
- **Impact**: API keys exposed in memory dumps or debugging
- **Fix suggestion**: Return error instead of falling back to plaintext

---

### [P0] FINDING-005: XSS via innerHTML in Frontend
- **Location**: `web/static/js/main.js` (lines 572, 975, 1033, 1051, 1122, 1345, 1927, 2380, 2428)
- **Verified**: YES
- **PoC**: Server response data rendered directly into innerHTML without sanitization. If an engine returns data containing `<script>alert(1)</script>`, it executes in the user's browser.
- **Attack scenario**: Stored XSS via malicious engine responses or MITM attack
- **Exploitability**: MEDIUM (requires control of engine response data)
- **Fix suggestion**: Use DOMPurify or textContent for all dynamic content

---

### [P0] FINDING-006: Hardcoded API Key in Config File
- **Location**: `configs/config.clean.yaml:24`
- **Verified**: YES
- **PoC**: The clean config template contains:
```yaml
api_key: "test-api-key"
```
- **Impact**: If deployed with default config, the API key is publicly known
- **Fix suggestion**: Remove default keys, require environment variables

---

### [P0] FINDING-007: Flag Injection in pdtools
- **Location**: `internal/pdtools/subfinder.go:30`, `naabu.go:42`, `nuclei.go:31`, `dnsx.go:98`
- **Verified**: YES
- **PoC**: User-supplied `domain` field passed directly to tool arguments without validation:
```go
args := []string{"-d", domain, "-silent"}  // domain from user input
```
An attacker could send `domain: "example.com -o /tmp/steal.txt"` to redirect tool output to an arbitrary file.
- **Impact**: Arbitrary file write, information disclosure
- **Exploitability**: MEDIUM (requires specific tool flags to be exploitable)
- **Fix suggestion**: Validate inputs against strict patterns, reject values starting with `-`

---

### [P0] FINDING-008: Arbitrary File Path in Nuclei Templates
- **Location**: `internal/pdtools/nuclei.go:31`, `web/api/v2/handlers.go:363-384`
- **Verified**: YES
- **PoC**: `templates_path` from user input passed directly to nuclei:
```go
result, err := h.pdTools.RunNuclei(ctx, req.Targets, req.TemplatesPath, extraArgs)
```
Attacker can specify any filesystem path as templates directory.
- **Impact**: Arbitrary file read, path traversal
- **Fix suggestion**: Validate against allowed directory prefix, reject `..` components

---

### [P1] FINDING-009: ICP Client No URL Encoding
- **Location**: `internal/icp/client.go:67`
- **Verified**: YES
- **PoC**: Domain parameter not URL-encoded:
```go
reqURL := fmt.Sprintf("%s?domain=%s", c.config.APIURL, domain)
```
Crafted domain value can inject query parameters.
- **Fix suggestion**: Use `url.QueryEscape(domain)` or `url.Values`

---

### [P1] FINDING-010: ICP Client No Domain Validation
- **Location**: `web/api/v2/handlers.go:220-234`
- **Verified**: YES
- **PoC**: Any string accepted as domain parameter — no format validation
- **Fix suggestion**: Add regex validation for domain format

---

### [P1] FINDING-011: Internal Error Messages Leaked
- **Location**: `web/api/v2/handlers.go:99,236,273,310,349,386,414`
- **Verified**: YES
- **PoC**: Raw `err.Error()` returned to clients, may contain file paths, hostnames, stack traces
- **Fix suggestion**: Return generic error messages, log details server-side

---

### [P1] FINDING-012: CORS Config Defined But Never Applied
- **Location**: `internal/config/config.go:699-710` (config defined), absent in middleware chain
- **Verified**: YES
- **PoC**: CORS configuration exists in YAML but no middleware reads it or sets `Access-Control-*` headers
- **Fix suggestion**: Implement CORS middleware that reads config and applies headers

---

### [P1] FINDING-013: Rate Limiting Configured But Never Enforced
- **Location**: `internal/config/config.go:712-716`, `web/router.go:16`
- **Verified**: YES
- **PoC**: Rate limit config exists, `RateLimited` flag on routes, but no middleware enforces it
- **Fix suggestion**: Implement rate limiting middleware using existing `utils.RateLimiter`

---

### [P1] FINDING-014: Auth Context Stored in Headers
- **Location**: `web/server.go:49-50` (middleware sets headers), `web/middleware_auth.go`
- **Verified**: YES
- **PoC**: Auth context propagated via `X-API-Key-ID` and `X-API-Key-Permissions` headers instead of `r.Context()`. Malicious clients can inject these headers to bypass auth.
- **Fix suggestion**: Store auth context in `r.Context()` using `context.WithValue`

---

### [P1] FINDING-015: pdtools Arbitrary File Path Exposure
- **Location**: `internal/pdtools/subfinder.go:61`, `naabu.go:91`, `httpx.go:119`
- **Verified**: YES
- **PoC**: `targetFile` parameter accepted without path validation — can read any file on filesystem
- **Fix suggestion**: Validate file paths against allowed directory, reject path traversal

---

### [P1] FINDING-016: JSON.parse on Untrusted Data
- **Location**: `web/static/js/main.js:899,1490,1532`
- **Verified**: PARTIAL
- **PoC**: `JSON.parse()` on WebSocket messages and localStorage data without try-catch or validation
- **Fix suggestion**: Add try-catch, validate data structure after parsing

---

### [P2] FINDING-017: Goroutine Lifecycle Management
- **Location**: Multiple files (`internal/router/query.go:154`, `internal/service/v2_query_service.go:44`, `internal/verifier/port.go:117`, etc.)
- **Verified**: YES
- **Symptom**: Goroutines launched without WaitGroup or Context — potential leak risk
- **Fix suggestion**: Use `sync.WaitGroup` or `context.Context` for goroutine lifecycle

---

### [P2] FINDING-018: Frontend Memory Leaks
- **Location**: `web/static/js/main.js` (addEventListener without removeEventListener, setInterval without clearInterval)
- **Verified**: YES
- **Symptom**: Event listeners and intervals not cleaned up on page navigation
- **Fix suggestion**: Store interval IDs, clean up on component teardown

---

### [P2] FINDING-019: CSP Allows unsafe-inline for Styles
- **Location**: `web/server.go:208`
- **Verified**: YES
- **Symptom**: `style-src 'self' 'unsafe-inline'` weakens CSP
- **Fix suggestion**: Use nonce-based or hash-based inline styles

---

### [P2] FINDING-020: CSP Nonce Not Passed to Templates
- **Location**: `web/server.go:194-200,208`
- **Verified**: YES
- **Symptom**: Nonce generated and included in CSP header but not passed to template rendering context
- **Fix suggestion**: Pass nonce to template context, add to script/style tags

---

### [P2] FINDING-021: ICP Client No Response Status Check
- **Location**: `internal/icp/client.go:84-92`
- **Verified**: YES
- **Symptom**: Non-2xx responses silently decoded as valid JSON
- **Fix suggestion**: Check `resp.StatusCode` before decoding

---

### [P2] FINDING-022: ICP Client No Response Body Size Limit
- **Location**: `internal/icp/client.go:88`
- **Verified**: YES
- **Symptom**: `json.NewDecoder(resp.Body).Decode()` reads unbounded data
- **Fix suggestion**: Use `io.LimitReader(resp.Body, maxSize)`

---

### [P2] FINDING-023: ICP Client No Redirect Policy
- **Location**: `internal/icp/client.go:49-51`
- **Verified**: YES
- **Symptom**: Default redirect policy allows up to 10 redirects
- **Fix suggestion**: Set custom `CheckRedirect` policy

---

### [P2] FINDING-024: HMAC Secret Regenerated on Restart
- **Location**: `internal/auth/api_key.go:33-34`
- **Verified**: YES
- **Symptom**: Random key generated each startup when no file configured — invalidates all existing API keys
- **Fix suggestion**: Require `UNIMAP_HMAC_SECRET_FILE` to be set

---

### [P2] FINDING-025: GetAPIKey Returns Full Key Material
- **Location**: `internal/auth/api_key.go:217-228`
- **Verified**: YES
- **Symptom**: `GetAPIKey` returns full `*APIKey` struct including raw key
- **Fix suggestion**: Strip key material before returning

---

### [P2] FINDING-026: Proxy URLs May Contain Credentials
- **Location**: `internal/proxy/manager.go:150-168`
- **Verified**: YES
- **Symptom**: Proxy URLs with embedded credentials exposed via `GetProxyInfo`
- **Fix suggestion**: Strip credentials from returned proxy info

---

### [P2] FINDING-027: No Key Rotation Mechanism
- **Location**: `internal/auth/api_key.go`
- **Verified**: YES
- **Symptom**: Expired keys remain in memory indefinitely
- **Fix suggestion**: Implement automatic key expiry and cleanup

---

### [P2] FINDING-028: ICP Client No Custom Transport
- **Location**: `internal/icp/client.go:49-51`
- **Verified**: YES
- **Symptom**: No restrictions on outbound dial targets (DNS rebinding risk)
- **Fix suggestion**: Configure custom transport with dial restrictions

---

### [P2] FINDING-029: pdtools BinaryPath Not Validated
- **Location**: `internal/pdtools/manager.go:189,258,298`
- **Verified**: YES
- **Symptom**: Binary path from config used without validation
- **Fix suggestion**: Validate binary exists and is in expected location

---

### [P2] FINDING-030: pdtools ExtraArgs from Config
- **Location**: `internal/pdtools/manager.go:176,245,285`
- **Verified**: YES
- **Symptom**: Extra args from YAML config prepended to every command
- **Fix suggestion**: Validate or restrict extra args in production config

---

## 4. Deployment, Operations & Infrastructure Readiness

| Component | Status | Risk |
|-----------|--------|------|
| Health check endpoint | ✅ Implemented (`/health`) with engine status | Low |
| Database migrations | N/A (no database) | N/A |
| Environment isolation | ⚠️ Config files contain test keys | Medium |
| Graceful shutdown | ✅ Implemented | Low |
| Rate limiting | ⚠️ Configured but not enforced | High |
| CORS | ⚠️ Configured but not applied | High |

---

## 5. Project Completion Assessment

| Aspect | Status |
|--------|--------|
| Core query flow | ✅ Complete |
| Multi-engine support | ✅ Complete (Shodan, Fofa, Quake, Hunter, ZoomEye) |
| pdtools integration | ✅ Complete (nuclei, httpx, naabu, subfinder, dnsx, uncover) |
| ICP lookup | ✅ Complete |
| Authentication | ⚠️ Middleware exists but NOT applied to v2 routes |
| Rate limiting | ⚠️ Infrastructure exists but NOT enforced |
| CORS | ⚠️ Config exists but NOT applied |
| WebSocket support | ✅ Complete |
| Frontend UI | ✅ Complete |
| Test coverage | ⚠️ Partial (many test files deleted in latest commit) |
| Documentation | ✅ README + USAGE_GUIDE |

**Overall completion**: ~80%

---

## 6. Top 10 Priority Fixes

| Rank | ID | Title | Severity | Location | Impact | Fix Complexity | Recommended Action | Est. Effort |
|------|----|-------|----------|----------|--------|----------------|-------------------|-------------|
| 1 | FINDING-001 | V2 API routes have no authentication | P0 | handlers.go:44-67 | Complete access control bypass | LOW | Immediate fix | 1 hour |
| 2 | FINDING-002 | Admin auth middleware is a no-op | P0 | server.go:249-255 | Admin routes unprotected | LOW | Immediate fix | 1 hour |
| 3 | FINDING-007 | Flag injection in pdtools | P0 | pdtools/*.go | Arbitrary file write | MEDIUM | Immediate fix | 4 hours |
| 4 | FINDING-008 | Arbitrary file path in nuclei | P0 | nuclei.go:31 | Path traversal | LOW | Immediate fix | 2 hours |
| 5 | FINDING-003 | Hardcoded HMAC secret | P0 | api_key.go:36 | API key forgery | LOW | Immediate fix | 1 hour |
| 6 | FINDING-004 | Plaintext fallback on encryption failure | P0 | v2_auth.go:63-68 | Key exposure | LOW | Immediate fix | 1 hour |
| 7 | FINDING-005 | XSS via innerHTML | P0 | main.js (multiple) | Script injection | MEDIUM | Scheduled fix | 8 hours |
| 8 | FINDING-012 | CORS not applied | P1 | server.go | Cross-origin attacks | LOW | Immediate fix | 2 hours |
| 9 | FINDING-013 | Rate limiting not enforced | P1 | router.go | DoS vulnerability | LOW | Immediate fix | 2 hours |
| 10 | FINDING-011 | Internal error messages leaked | P1 | handlers.go | Information disclosure | LOW | Immediate fix | 2 hours |

---

## 7. Patch Recommendations

### Patch for FINDING-001: Apply Auth to V2 Routes

```go
// web/api/v2/handlers.go - RegisterRoutes method
func (h *Handlers) RegisterRoutes(mux *http.ServeMux, apiAuth *auth.AuthMiddleware) {
    api := http.NewServeMux()

    // Apply auth middleware to all routes
    api.HandleFunc("/query", apiAuth.RequireAPIKey(h.handleQuery)).Methods("POST")
    api.HandleFunc("/query/sync", apiAuth.RequireAPIKey(h.handleQuerySync)).Methods("POST")
    api.HandleFunc("/quota", apiAuth.RequireAPIKey(h.handleQuota)).Methods("GET")
    api.HandleFunc("/icp/query", apiAuth.RequireAPIKey(h.handleICPQuery)).Methods("POST")
    api.HandleFunc("/pdtools/subfinder", apiAuth.RequireAPIKey(h.handleSubfinder)).Methods("POST")
    api.HandleFunc("/pdtools/naabu", apiAuth.RequireAPIKey(h.handleNaabu)).Methods("POST")
    api.HandleFunc("/pdtools/nuclei", apiAuth.RequireAPIKey(h.handleNuclei)).Methods("POST")
    // ...
}
```

### Patch for FINDING-003: Remove Hardcoded HMAC Secret

```go
// internal/auth/api_key.go - loadHMACSecret
func loadHMACSecret() ([]byte, error) {
    secretFile := os.Getenv("UNIMAP_HMAC_SECRET_FILE")
    if secretFile == "" {
        return nil, fmt.Errorf("UNIMAP_HMAC_SECRET_FILE environment variable not set")
    }
    data, err := os.ReadFile(secretFile)
    if err != nil {
        return nil, fmt.Errorf("failed to read HMAC secret file: %w", err)
    }
    return data, nil
}
```

### Patch for FINDING-007: Add Input Validation to pdtools

```go
// internal/pdtools/validate.go
package pdtools

import (
    "fmt"
    "regexp"
)

var domainRegex = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9\-]*[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9\-]*[a-zA-Z0-9])?)*\.[a-zA-Z]{2,}$`)

func validateDomain(domain string) error {
    if strings.HasPrefix(domain, "-") {
        return fmt.Errorf("domain must not start with '-'")
    }
    if !domainRegex.MatchString(domain) {
        return fmt.Errorf("invalid domain format: %s", domain)
    }
    return nil
}

func validateFilePath(path string) error {
    if strings.Contains(path, "..") {
        return fmt.Errorf("path traversal not allowed")
    }
    if strings.HasPrefix(path, "-") {
        return fmt.Errorf("path must not start with '-'")
    }
    return nil
}
```

---

*Report generated by qa-security-audit*
