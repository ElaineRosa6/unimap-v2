# QA Security Audit Report

**Generated**: 2026-06-11T03:56:08.273643+00:00
**Total Findings**: 274

## Severity Overview

| Severity | Count |
|---|---|
| P0 (Critical) | 51 |
| P1 (High) | 100 |
| P2 (Medium) | 123 |

## Scanner Results

| Scanner | Status | Duration | Findings |
|---|---|---|---|
| structure_analyzer | success | 76ms | 0 |
| static_analyzer | success | 201ms | 223 |
| security_scanner | success | 509ms | 24 |
| contract_checker | success | 112ms | 27 |
| dep_scanner | success | 82ms | 0 |

## Top Findings (sorted by severity)

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:572
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:975
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:1033
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:1051
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:1122
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:1345
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:1404
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:1410
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:1445
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:1595
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:1922
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:1927
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:2087
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:2380
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:2412
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:2420
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment — direct XSS vector
- **Location**: web\static\js\main.js:2428
- **Scanner**: static_analyzer
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] Hardcoded secret/key/password in source code
- **Location**: configs\config.clean.yaml:24
- **Scanner**: security_scanner
- **Suggestion**: Move to environment variable or secret manager

### [P0] Hardcoded secret/key/password in source code
- **Location**: internal\icp\client_test.go:15
- **Scanner**: security_scanner
- **Suggestion**: Move to environment variable or secret manager

### [P0] Hardcoded secret/key/password in source code
- **Location**: internal\icp\client_test.go:170
- **Scanner**: security_scanner
- **Suggestion**: Move to environment variable or secret manager

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:572
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:975
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:1033
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:1051
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:1122
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:1345
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:1404
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:1410
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:1445
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:1595
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:1922
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:1927
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:2087
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:2380
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:2412
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:2420
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] innerHTML assignment - direct XSS vector
- **Location**: web\static\js\main.js:2428
- **Scanner**: security_scanner
- **Suggestion**: Use textContent or sanitize with DOMPurify

### [P0] Frontend calls GET ${this.config.serverUrl}/api/v2/engines but no matching backend route found
- **Location**: skills\unimap-cyber-recon\src\auth-coordinator.ts:
- **Scanner**: contract_checker
- **Suggestion**: Implement the backend endpoint or remove the frontend call

### [P0] Frontend calls GET ${this.config.serverUrl}/api/v2/engines but no matching backend route found
- **Location**: skills\unimap-cyber-recon\src\auth-coordinator.ts:
- **Scanner**: contract_checker
- **Suggestion**: Implement the backend endpoint or remove the frontend call

### [P0] Frontend calls POST ${this.serverUrl}/api/v2/query but no matching backend route found
- **Location**: skills\unimap-cyber-recon\src\index.ts:
- **Scanner**: contract_checker
- **Suggestion**: Implement the backend endpoint or remove the frontend call

### [P0] Frontend calls POST ${this.serverUrl}/api/v2/icp/query but no matching backend route found
- **Location**: skills\unimap-cyber-recon\src\index.ts:
- **Scanner**: contract_checker
- **Suggestion**: Implement the backend endpoint or remove the frontend call

### [P0] Frontend calls POST ${this.serverUrl}/api/v2/pdtools/subfinder but no matching backend route found
- **Location**: skills\unimap-cyber-recon\src\index.ts:
- **Scanner**: contract_checker
- **Suggestion**: Implement the backend endpoint or remove the frontend call

### [P0] Frontend calls POST ${this.serverUrl}/api/v2/pdtools/naabu but no matching backend route found
- **Location**: skills\unimap-cyber-recon\src\index.ts:
- **Scanner**: contract_checker
- **Suggestion**: Implement the backend endpoint or remove the frontend call

### [P0] Frontend calls POST ${this.serverUrl}/api/v2/pdtools/httpx but no matching backend route found
- **Location**: skills\unimap-cyber-recon\src\index.ts:
- **Scanner**: contract_checker
- **Suggestion**: Implement the backend endpoint or remove the frontend call

### [P0] Frontend calls POST ${this.serverUrl}/api/v2/pdtools/nuclei but no matching backend route found
- **Location**: skills\unimap-cyber-recon\src\index.ts:
- **Scanner**: contract_checker
- **Suggestion**: Implement the backend endpoint or remove the frontend call

### [P0] Frontend calls POST ${this.serverUrl}/api/v2/pdtools/workflow but no matching backend route found
- **Location**: skills\unimap-cyber-recon\src\index.ts:
- **Scanner**: contract_checker
- **Suggestion**: Implement the backend endpoint or remove the frontend call

### [P0] Frontend calls GET ${this.serverUrl}/api/v2/pdtools/tools but no matching backend route found
- **Location**: skills\unimap-cyber-recon\src\index.ts:
- **Scanner**: contract_checker
- **Suggestion**: Implement the backend endpoint or remove the frontend call

### [P0] Frontend calls GET about:blank but no matching backend route found
- **Location**: tools\extension-screenshot\src\capture.js:
- **Scanner**: contract_checker
- **Suggestion**: Implement the backend endpoint or remove the frontend call

### [P0] Frontend calls POST  },
				body: JSON.stringify({ mode })
			}).then(resp => resp.json())
				.then(data => {
					console.log( but no matching backend route found
- **Location**: web\static\js\main.js:
- **Scanner**: contract_checker
- **Suggestion**: Implement the backend endpoint or remove the frontend call

### [P0] Frontend calls POST ),
			 but no matching backend route found
- **Location**: web\static\js\main.js:
- **Scanner**: contract_checker
- **Suggestion**: Implement the backend endpoint or remove the frontend call
