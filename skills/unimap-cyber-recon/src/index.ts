import { QuotaManager } from './quota-manager'
import { AuthCoordinator } from './auth-coordinator'
import { QueryDecisionEngine } from './query-decision'
import { SearchRequest, SearchResult } from './types'
import axios from 'axios'

export interface SkillConfig {
  serverUrl: string
  quotaConfigPath: string
  apiKey?: string
}

export class UniMapSkill {
  private quotaManager: QuotaManager
  private authCoordinator: AuthCoordinator
  private decisionEngine: QueryDecisionEngine
  private serverUrl: string

  constructor(config: SkillConfig) {
    this.serverUrl = config.serverUrl
    this.quotaManager = new QuotaManager(config.quotaConfigPath)
    this.authCoordinator = new AuthCoordinator({
      serverUrl: config.serverUrl,
      apiKey: config.apiKey,
    })
    this.decisionEngine = new QueryDecisionEngine(this.quotaManager, this.authCoordinator)
  }

  async searchAssets(params: SearchRequest): Promise<SearchResult> {
    const globalCheck = this.quotaManager.checkGlobalQuota()
    if (!globalCheck.allowed) {
      throw new Error(globalCheck.reason)
    }

    const decision = await this.decisionEngine.decide(params)

    const resp = await axios.post(
      `${this.serverUrl}/api/v1/search`,
      {
        query: params.query,
        engines: decision.engines.map(e => e.engine),
        max_assets: params.max_assets || 1000,
        verify_alive: params.verify_alive ?? true,
        capture_screenshot: params.capture_screenshot ?? false,
      },
      {
        headers: {
          'Content-Type': 'application/json',
          ...(this.authCoordinator['config'].apiKey
            ? { Authorization: `Bearer ${this.authCoordinator['config'].apiKey}` }
            : {}),
        },
      },
    )

    const result = resp.data as SearchResult

    for (const engine of decision.engines) {
      this.quotaManager.consumeQuota(engine.engine, result.assets.length)
    }

    return result
  }

  async getQuotaStatus(engine?: string): Promise<Record<string, any>> {
    if (engine) {
      return this.quotaManager.getQuotaStatus(engine)
    }

    const allEngines = await this.authCoordinator.listEngines()
    const status: Record<string, any> = {}

    for (const e of allEngines) {
      status[e.name] = this.quotaManager.getQuotaStatus(e.name)
    }

    return status
  }

  async getEngineInfo(engine: string): Promise<any> {
    return this.authCoordinator.getEngineInfo(engine)
  }

  async getAuthStatus(engine: string): Promise<any> {
    return this.authCoordinator.checkAuthStatus(engine)
  }

  async estimateQueryCost(params: {
    query: string
    engines: string[]
    max_assets?: number
  }): Promise<Record<string, number>> {
    return this.quotaManager.estimateCost(
      params.query,
      params.engines,
      params.max_assets || 1000,
    )
  }
}
