# QA Security Audit Report

**Generated**: 2026-07-06T06:14:44.520980+00:00
**Total Findings**: 119

## Severity Overview

| Severity | Count |
|---|---|
| P0 (Critical) | 1 |
| P1 (High) | 13 |
| P2 (Medium) | 105 |

## Suppressions and Baseline

- Active rules: 0
- Suppressed findings: 0
- Sources: none

## Scanner Results

## Target Configuration

Loaded from: `D:\Project\Go_project\unimap-v2\target_config.yaml`

| Scanner | Status | Duration | Findings |
|---|---|---|---|
| structure_analyzer | success | 310ms | 0 |
| static_analyzer | success | 445ms | 412 |
| security_scanner | success | 1199ms | 8 |
| coverage_matrix | success | 149ms | 0 |
| external_security_scanner | success | 137123ms | 78 |
| secret_history_scanner | success | 573ms | 1 |
| manual_review_planner | success | 1396ms | 51 |
| ai_manual_review_runner | success | 27074ms | 0 |
| contract_checker | success | 1341ms | 13 |
| dep_scanner | warning | 15284ms | 0 |
| complexity_scanner | success | 793ms | 70 |
| testability_scanner | success | 67186ms | 17 |
| duplication_scanner | success | 7385ms | 672 |
| business_flow_scanner | success | 809ms | 3 |
| error_handling_scanner | success | 4137ms | 27 |
| observability_scanner | success | 1022ms | 11 |
| agent_skill_security_scanner | success | 1063ms | 48 |

## Scanner Coverage Matrix

| Coverage Status | Count |
|---|---|
| automated | 20 |
| ai-first | 7 |
| external-tool | 8 |

## Manual Review Targets

These are not confirmed vulnerabilities. They mark code that requires AI-agent authorization, state-machine, interleaving, lifetime, or taint-flow verification first. Escalate to human review only when the agent cannot close the evidence chain.

| Class | Severity | Location | AI Review Stage | Verification Focus |
|---|---|---|---|---|
| race_condition_or_toctou | P2 | `cmd/unimap-web/main.go:42` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| race_condition_or_toctou | P2 | `internal/adapter/orchestrator.go:542` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| state_machine_logic | P1 | `internal/adapter/orchestrator_circuit_test.go:22` | AI_AGENT_REVIEW_PENDING | List all allowed states and transitions. |
| race_condition_or_toctou | P1 | `internal/adapter/orchestrator_circuit_test.go:115` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| race_condition_or_toctou | P1 | `internal/adapter/orchestrator_test.go:128` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| data_flow_path_traversal | P1 | `internal/auth/api_key_test.go:21` | AI_AGENT_REVIEW_PENDING | Trace each source value through assignments, function calls, serializers, and validators. |
| race_condition_or_toctou | P2 | `internal/auth/permission_test.go:335` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| data_flow_path_traversal | P1 | `internal/auth/v2_auth.go:245` | AI_AGENT_REVIEW_PENDING | Trace each source value through assignments, function calls, serializers, and validators. |
| data_flow_path_traversal | P1 | `internal/config/config.go:404` | AI_AGENT_REVIEW_PENDING | Trace each source value through assignments, function calls, serializers, and validators. |
| data_flow_path_traversal | P1 | `internal/config/config_coverage_test.go:350` | AI_AGENT_REVIEW_PENDING | Trace each source value through assignments, function calls, serializers, and validators. |
| data_flow_path_traversal | P1 | `internal/config/config_test.go:212` | AI_AGENT_REVIEW_PENDING | Trace each source value through assignments, function calls, serializers, and validators. |
| race_condition_or_toctou | P1 | `internal/executor/executor.go:143` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| race_condition_or_toctou | P1 | `internal/grayrelease/gray_release_test.go:244` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| race_condition_or_toctou | P2 | `internal/logger/alert_hook_test.go:118` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| state_machine_logic | P1 | `internal/pdtools/httpx.go:56` | AI_AGENT_REVIEW_PENDING | List all allowed states and transitions. |
| state_machine_logic | P1 | `internal/plugin/manager.go:187` | AI_AGENT_REVIEW_PENDING | List all allowed states and transitions. |
| race_condition_or_toctou | P2 | `internal/plugin/manager.go:180` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| race_condition_or_toctou | P2 | `internal/router/query.go:154` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| race_condition_or_toctou | P2 | `internal/service/service_extra_test.go:128` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| race_condition_or_toctou | P2 | `internal/service/v2_query_service.go:44` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| authorization_scope | P1 | `internal/skill/mcp_server.go:29` | AI_AGENT_REVIEW_PENDING | Is the resource loaded through the authenticated principal rather than a client-supplied id? |
| authorization_scope | P1 | `internal/skill/mcp_server.go:31` | AI_AGENT_REVIEW_PENDING | Is the resource loaded through the authenticated principal rather than a client-supplied id? |
| authorization_scope | P1 | `internal/skill/mcp_server.go:32` | AI_AGENT_REVIEW_PENDING | Is the resource loaded through the authenticated principal rather than a client-supplied id? |
| authorization_scope | P1 | `internal/skill/mcp_server.go:34` | AI_AGENT_REVIEW_PENDING | Is the resource loaded through the authenticated principal rather than a client-supplied id? |
| race_condition_or_toctou | P1 | `internal/utils/object_pool_test.go:89` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| race_condition_or_toctou | P2 | `internal/utils/shutdown.go:90` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| race_condition_or_toctou | P2 | `internal/utils/shutdown_test.go:134` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| state_machine_logic | P1 | `internal/utils/circuitbreaker/circuit_breaker_test.go:70` | AI_AGENT_REVIEW_PENDING | List all allowed states and transitions. |
| race_condition_or_toctou | P2 | `internal/utils/circuitbreaker/circuit_breaker_test.go:286` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |
| race_condition_or_toctou | P2 | `internal/utils/memory/memory_monitor.go:83` | AI_AGENT_REVIEW_PENDING | List every shared variable read/written by concurrent tasks. |

## AI-First Review Packets

The harness generated AI-agent review packets with nearby code context and suggested-grep evidence. These packets are not final verdicts; the AI agent must fill the result slots before human review escalation.

- Packets ready: 51
- Pending AI review: 51

| Target | Class | Severity | Location |
|---|---|---|---|
| `AI-REVIEW-001-race_condition_or_toctou-cmd_unimap-web_main.go-42` | race_condition_or_toctou | P2 | `cmd/unimap-web/main.go:42` |
| `AI-REVIEW-002-race_condition_or_toctou-internal_adapter_orchestrator.go-542` | race_condition_or_toctou | P2 | `internal/adapter/orchestrator.go:542` |
| `AI-REVIEW-003-state_machine_logic-internal_adapter_orchestrator_circuit_test.go-22` | state_machine_logic | P1 | `internal/adapter/orchestrator_circuit_test.go:22` |
| `AI-REVIEW-004-race_condition_or_toctou-internal_adapter_orchestrator_circuit_test.go-115` | race_condition_or_toctou | P1 | `internal/adapter/orchestrator_circuit_test.go:115` |
| `AI-REVIEW-005-race_condition_or_toctou-internal_adapter_orchestrator_test.go-128` | race_condition_or_toctou | P1 | `internal/adapter/orchestrator_test.go:128` |
| `AI-REVIEW-006-data_flow_path_traversal-internal_auth_api_key_test.go-21` | data_flow_path_traversal | P1 | `internal/auth/api_key_test.go:21` |
| `AI-REVIEW-007-race_condition_or_toctou-internal_auth_permission_test.go-335` | race_condition_or_toctou | P2 | `internal/auth/permission_test.go:335` |
| `AI-REVIEW-008-data_flow_path_traversal-internal_auth_v2_auth.go-245` | data_flow_path_traversal | P1 | `internal/auth/v2_auth.go:245` |
| `AI-REVIEW-009-data_flow_path_traversal-internal_config_config.go-404` | data_flow_path_traversal | P1 | `internal/config/config.go:404` |
| `AI-REVIEW-010-data_flow_path_traversal-internal_config_config_coverage_test.go-350` | data_flow_path_traversal | P1 | `internal/config/config_coverage_test.go:350` |
| `AI-REVIEW-011-data_flow_path_traversal-internal_config_config_test.go-212` | data_flow_path_traversal | P1 | `internal/config/config_test.go:212` |
| `AI-REVIEW-012-race_condition_or_toctou-internal_executor_executor.go-143` | race_condition_or_toctou | P1 | `internal/executor/executor.go:143` |
| `AI-REVIEW-013-race_condition_or_toctou-internal_grayrelease_gray_release_test.go-244` | race_condition_or_toctou | P1 | `internal/grayrelease/gray_release_test.go:244` |
| `AI-REVIEW-014-race_condition_or_toctou-internal_logger_alert_hook_test.go-118` | race_condition_or_toctou | P2 | `internal/logger/alert_hook_test.go:118` |
| `AI-REVIEW-015-state_machine_logic-internal_pdtools_httpx.go-56` | state_machine_logic | P1 | `internal/pdtools/httpx.go:56` |
| `AI-REVIEW-016-state_machine_logic-internal_plugin_manager.go-187` | state_machine_logic | P1 | `internal/plugin/manager.go:187` |
| `AI-REVIEW-017-race_condition_or_toctou-internal_plugin_manager.go-180` | race_condition_or_toctou | P2 | `internal/plugin/manager.go:180` |
| `AI-REVIEW-018-race_condition_or_toctou-internal_router_query.go-154` | race_condition_or_toctou | P2 | `internal/router/query.go:154` |
| `AI-REVIEW-019-race_condition_or_toctou-internal_service_service_extra_test.go-128` | race_condition_or_toctou | P2 | `internal/service/service_extra_test.go:128` |
| `AI-REVIEW-020-race_condition_or_toctou-internal_service_v2_query_service.go-44` | race_condition_or_toctou | P2 | `internal/service/v2_query_service.go:44` |
| `AI-REVIEW-021-authorization_scope-internal_skill_mcp_server.go-29` | authorization_scope | P1 | `internal/skill/mcp_server.go:29` |
| `AI-REVIEW-022-authorization_scope-internal_skill_mcp_server.go-31` | authorization_scope | P1 | `internal/skill/mcp_server.go:31` |
| `AI-REVIEW-023-authorization_scope-internal_skill_mcp_server.go-32` | authorization_scope | P1 | `internal/skill/mcp_server.go:32` |
| `AI-REVIEW-024-authorization_scope-internal_skill_mcp_server.go-34` | authorization_scope | P1 | `internal/skill/mcp_server.go:34` |
| `AI-REVIEW-025-race_condition_or_toctou-internal_utils_object_pool_test.go-89` | race_condition_or_toctou | P1 | `internal/utils/object_pool_test.go:89` |
| `AI-REVIEW-026-race_condition_or_toctou-internal_utils_shutdown.go-90` | race_condition_or_toctou | P2 | `internal/utils/shutdown.go:90` |
| `AI-REVIEW-027-race_condition_or_toctou-internal_utils_shutdown_test.go-134` | race_condition_or_toctou | P2 | `internal/utils/shutdown_test.go:134` |
| `AI-REVIEW-028-state_machine_logic-internal_utils_circuitbreaker_circuit_breaker_test.go-70` | state_machine_logic | P1 | `internal/utils/circuitbreaker/circuit_breaker_test.go:70` |
| `AI-REVIEW-029-race_condition_or_toctou-internal_utils_circuitbreaker_circuit_breaker_test.go-286` | race_condition_or_toctou | P2 | `internal/utils/circuitbreaker/circuit_breaker_test.go:286` |
| `AI-REVIEW-030-race_condition_or_toctou-internal_utils_memory_memory_monitor.go-83` | race_condition_or_toctou | P2 | `internal/utils/memory/memory_monitor.go:83` |

## Top Findings (sorted by severity)

### [P0] Function 'mergeAssetInfo' has cyclomatic complexity 25 (threshold 25)
- **Location**: internal\processor\processor.go:110
- **Scanner**: complexity_scanner
- **Suggestion**: Extract branches into helper functions or use a dispatch table. High complexity correlates with defect density and untested edge cases.

### [P1] Goroutine launched without WaitGroup or Context — leak risk
- **Location**: internal\executor\executor.go:143
- **Scanner**: static_analyzer
- **Suggestion**: Use sync.WaitGroup or context.Context for goroutine lifecycle management

### [P1] Goroutine launched without WaitGroup or Context — leak risk
- **Location**: web\server.go:182
- **Scanner**: static_analyzer
- **Suggestion**: Use sync.WaitGroup or context.Context for goroutine lifecycle management

### [P1] Concurrent execution needs shared-state/interleaving review
- **Location**: internal/executor/executor.go:143
- **Scanner**: manual_review_planner
- **Suggestion**: AI agent must first verify this target by tracing the listed evidence. Escalate to human review only if the agent cannot close the chain.

### [P1] State-changing or id-bearing route needs authorization scope review
- **Location**: web/api/v2/handlers.go:75
- **Scanner**: manual_review_planner
- **Suggestion**: AI agent must first verify this target by tracing the listed evidence. Escalate to human review only if the agent cannot close the chain.

### [P1] State-changing or id-bearing route needs authorization scope review
- **Location**: web/api/v2/handlers.go:76
- **Scanner**: manual_review_planner
- **Suggestion**: AI agent must first verify this target by tracing the listed evidence. Escalate to human review only if the agent cannot close the chain.

### [P1] State-changing or id-bearing route needs authorization scope review
- **Location**: web/api/v2/handlers.go:77
- **Scanner**: manual_review_planner
- **Suggestion**: AI agent must first verify this target by tracing the listed evidence. Escalate to human review only if the agent cannot close the chain.

### [P1] State-changing or id-bearing route needs authorization scope review
- **Location**: web/api/v2/handlers.go:96
- **Scanner**: manual_review_planner
- **Suggestion**: AI agent must first verify this target by tracing the listed evidence. Escalate to human review only if the agent cannot close the chain.

### [P1] State-changing or id-bearing route needs authorization scope review
- **Location**: web/api/v2/handlers.go:99
- **Scanner**: manual_review_planner
- **Suggestion**: AI agent must first verify this target by tracing the listed evidence. Escalate to human review only if the agent cannot close the chain.

### [P1] State-changing or id-bearing route needs authorization scope review
- **Location**: web/api/v2/handlers.go:100
- **Scanner**: manual_review_planner
- **Suggestion**: AI agent must first verify this target by tracing the listed evidence. Escalate to human review only if the agent cannot close the chain.

### [P1] State-changing or id-bearing route needs authorization scope review
- **Location**: web/api/v2/handlers.go:101
- **Scanner**: manual_review_planner
- **Suggestion**: AI agent must first verify this target by tracing the listed evidence. Escalate to human review only if the agent cannot close the chain.

### [P1] State-changing or id-bearing route needs authorization scope review
- **Location**: web/api/v2/handlers.go:102
- **Scanner**: manual_review_planner
- **Suggestion**: AI agent must first verify this target by tracing the listed evidence. Escalate to human review only if the agent cannot close the chain.

### [P1] State-changing or id-bearing route needs authorization scope review
- **Location**: web/api/v2/handlers.go:103
- **Scanner**: manual_review_planner
- **Suggestion**: AI agent must first verify this target by tracing the listed evidence. Escalate to human review only if the agent cannot close the chain.

### [P1] Manual taint trace required for path_traversal
- **Location**: web/api/v2/handlers.go:662
- **Scanner**: manual_review_planner
- **Suggestion**: AI agent must first verify this target by tracing the listed evidence. Escalate to human review only if the agent cannot close the chain.

### [P2] Source directory 'cmd\unimap-web' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'cmd\unimap-web'

### [P2] Source directory 'internal\adapter' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\adapter'

### [P2] Source directory 'internal\annotator' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\annotator'

### [P2] Source directory 'internal\appversion' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\appversion'

### [P2] Source directory 'internal\auth' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\auth'

### [P2] Source directory 'internal\config' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\config'

### [P2] Source directory 'internal\engine' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\engine'

### [P2] Source directory 'internal\error' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\error'

### [P2] Source directory 'internal\executor' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\executor'

### [P2] Source directory 'internal\grayrelease' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\grayrelease'

### [P2] Source directory 'internal\icp' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\icp'

### [P2] Source directory 'internal\logger' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\logger'

### [P2] Source directory 'internal\metrics' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\metrics'

### [P2] Source directory 'internal\model' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\model'

### [P2] Source directory 'internal\pdtools' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\pdtools'

### [P2] Source directory 'internal\plugin' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\plugin'

### [P2] Source directory 'internal\plugin\processors' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\plugin\processors'

### [P2] Source directory 'internal\processor' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\processor'

### [P2] Source directory 'internal\proxy' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\proxy'

### [P2] Source directory 'internal\requestid' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\requestid'

### [P2] Source directory 'internal\router' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\router'

### [P2] Source directory 'internal\service' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\service'

### [P2] Source directory 'internal\skill' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\skill'

### [P2] Source directory 'internal\utils' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\utils'

### [P2] Source directory 'internal\utils\circuitbreaker' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\utils\circuitbreaker'

### [P2] Source directory 'internal\utils\codequality' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\utils\codequality'

### [P2] Source directory 'internal\utils\degradation' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\utils\degradation'

### [P2] Source directory 'internal\utils\memory' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\utils\memory'

### [P2] Source directory 'internal\utils\objectpool' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\utils\objectpool'

### [P2] Source directory 'internal\utils\resourcepool' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\utils\resourcepool'

### [P2] Source directory 'internal\utils\workerpool' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\utils\workerpool'

### [P2] Source directory 'internal\verifier' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'internal\verifier'

### [P2] Source directory 'skills\unimap-cyber-recon\src' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'skills\unimap-cyber-recon\src'

### [P2] Source directory 'tools\extension-screenshot\src' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'tools\extension-screenshot\src'

### [P2] Source directory 'web\api\v2' has no sibling or nested test directory
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Add tests/ or __tests__/ alongside 'web\api\v2'

### [P2] Module 'logger' is imported by 20 files (threshold 20) — god-module / change-magnet
- **Location**: N/A
- **Scanner**: structure_analyzer
- **Suggestion**: Split the module into cohesive submodules. A module imported everywhere has accumulated unrelated responsibilities and changes ripple across the codebase
