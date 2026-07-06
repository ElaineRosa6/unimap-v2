---
name: project-identity
description: UniMap v2.0 is an AI-driven network asset query proxy, not a fork of unimap-icp-hunter
type: project
originSessionId: 5c170006-2a0f-4f1f-b0a2-b4da0a7d2b42
---
UniMap v2.0 is a Skill/Tool for LLM Agents, NOT a model or AI system itself.

**Why:** The user explicitly clarified: "我的目的不是制造一个模型，而是将这个项目skill化，可以作为技能或者其他供给claude code使用". The intelligence (NLP, query strategy, engine selection) comes from external LLMs (mimo-v2.5, qwen3.5, Claude, etc.) via their native capabilities. UniMap provides the execution layer: engine adapters, auth, verification, annotation, result processing.

**How to apply:**
- Do NOT add NLP/UQL parsing to Go server — LLM generates engine-native queries directly
- Do NOT add AI routing to Go server — LLM decides which engines to use via get_capabilities
- The Go server is a pure execution engine: receives structured commands, executes, returns results
- The Skill layer (TypeScript/MCP) exposes tools to LLM, contains no intelligence logic
- QueryMode (comprehensive/selective) is a server-side execution constraint, not an AI decision

Key design constraint: asset completeness is ensured by comprehensive mode (all engines). Data reliability (L0-L3) is computed by the server, reported to LLM for interpretation.
