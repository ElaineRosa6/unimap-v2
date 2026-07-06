---
name: project-optimization
description: 7-phase optimization plan for UniMap v2.0, documented in docs/UNIMAP_V2_OPTIMIZATION.md
type: project
originSessionId: 5c170006-2a0f-4f1f-b0a2-b4da0a7d2b42
---
The optimization plan is documented in `docs/UNIMAP_V2_OPTIMIZATION.md` (version 3.0, 2026-05-09).

**Why:** The project has v1/v2 engine interface split, security vulnerabilities, concurrency issues, and is missing the Skill layer that would make it callable by LLM agents. The plan consolidates all issues into a single authoritative document.

**How to apply:** Follow the phase order (0->1->2->3->4). Phase 5 (engineering fixes) can run in parallel. Critical path:
- Phase 0: Fix go.mod, security fixes (default creds, auth bypass, etc.)
- Phase 1: Unify engine interfaces (eliminate v1/v2 split, remove Translate/UQL from interface)
- Phase 2: Build Executor + ResultProcessor + Reliability (L0-L3)
- Phase 3: Web API v2 (structured endpoints for Skill layer to call)
- Phase 4: Skill layer (TypeScript/MCP tools: search_assets, get_capabilities, get_quota, verify_assets)
- Phase 5: Engineering fixes (concurrency, code quality) — parallel

Key architectural decision: NO UQL parser, NO AI router in Go. LLM generates engine-native queries directly. Go server is pure execution layer.

Old docs (CODE_REVIEW_REPORT.md, UNIMAP_V2_REFACTOR_PLAN.md, OPTIMIZATION_PLAN.md v1/v2) were merged into UNIMAP_V2_OPTIMIZATION.md v3.0 and deleted.
