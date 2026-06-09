/**
 * @deprecated This file is kept for backward compatibility only.
 * In UniMap v2, the AI Agent is responsible for query decisions,
 * not the Skill layer. This module should not be used in new code.
 */

export interface EngineChoice {
  engine: string
  channel: 'api' | 'browser' | 'both'
  reason: string
  estimated_cost: number
  estimated_result: number
}

export interface QueryDecision {
  primary_channel: 'api' | 'browser' | 'both'
  fallback_channel?: 'api' | 'browser' | 'both'
  engines: EngineChoice[]
}

/**
 * @deprecated Query decisions should be made by the AI Agent, not the Skill.
 */
export class QueryDecisionEngine {
  // This class is deprecated and should not be used
  // Kept for backward compatibility only
}
