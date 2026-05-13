import { QuotaManager } from './quota-manager'
import { AuthCoordinator } from './auth-coordinator'
import { EngineInfo, SearchRequest } from './types'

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

export class QueryDecisionEngine {
  private quotaManager: QuotaManager
  private authCoordinator: AuthCoordinator

  constructor(quotaManager: QuotaManager, authCoordinator: AuthCoordinator) {
    this.quotaManager = quotaManager
    this.authCoordinator = authCoordinator
  }

  async decide(req: SearchRequest): Promise<QueryDecision> {
    const globalCheck = this.quotaManager.checkGlobalQuota()
    if (!globalCheck.allowed) {
      throw new Error(globalCheck.reason)
    }

    const engines = req.engines || await this.getAvailableEngines()
    const choices: EngineChoice[] = []

    for (const engine of engines) {
      const authStatus = await this.authCoordinator.checkAuthStatus(engine)
      const engineInfo = await this.authCoordinator.getEngineInfo(engine)

      if (authStatus.has_api_key && authStatus.api_key_balance > 0) {
        // In v2, the AI Agent should handle query decision, so this method may not be called
        // But we keep it for backward compatibility
        if (!req.query) {
          continue
        }
        
        const engineCheck = this.quotaManager.checkEngineQuota(engine, req.max_assets || 1000)

        if (engineCheck.allowed) {
          const costEstimate = this.quotaManager.estimateCost(
            req.query,
            [engine],
            req.max_assets || 1000,
          )

          choices.push({
            engine,
            channel: 'api',
            reason: `API key available with balance ${authStatus.api_key_balance}`,
            estimated_cost: costEstimate[engine] || 0,
            estimated_result: req.max_assets || 1000,
          })
        }
      }

      if (authStatus.is_browser_logged) {
        const channel = authStatus.has_api_key ? 'both' : 'browser'

        choices.push({
          engine,
          channel,
          reason: 'Browser login available',
          estimated_cost: 0,
          estimated_result: req.max_assets || 1000,
        })
      }
    }

    if (choices.length === 0) {
      throw new Error('No authenticated engines available for query')
    }

    const decision: QueryDecision = {
      primary_channel: choices[0].channel,
      engines: choices,
    }

    if (choices.length > 1) {
      decision.fallback_channel = choices[1].channel
    }

    return decision
  }

  async getAvailableEngines(): Promise<string[]> {
    const engines = await this.authCoordinator.listEngines()
    return engines
      .filter(e => e.enabled)
      .map(e => e.name)
  }
}
