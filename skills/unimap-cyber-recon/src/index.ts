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

    // In UniMap v2, the AI Agent is responsible for generating native engine queries
    // The skill should execute these native queries directly without translation
    const resp = await axios.post(
      `${this.serverUrl}/api/v2/query`,
      {
        // Support both query formats:
        // 1. Native queries map: { "fofa": "ip=\"1.1.1.1\"", "hunter": "ip=1.1.1.1" }
        // 2. Single query with engines: { "query": "ip=\"1.1.1.1\"", "engines": ["fofa", "hunter"] }
        ...(params.queries ? { queries: params.queries } : { query: params.query, engines: params.engines }),
        page_size: params.max_assets || 1000,
      },
      {
        headers: {
          'Content-Type': 'application/json',
          ...(this.authCoordinator['config'].apiKey
            ? { Authorization: `Bearer ${this.authCoordinator['config'].apiKey}` }
            : {}),
        },
      }
    )

    const result = resp.data as SearchResult

    // Consume quota based on actual results
    if (params.queries) {
      // For native queries map format
      for (const engine of Object.keys(params.queries)) {
        this.quotaManager.consumeQuota(engine, result.assets.length)
      }
    } else if (params.engines) {
      // For single query with engines format
      for (const engine of params.engines) {
        this.quotaManager.consumeQuota(engine, result.assets.length)
      }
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
    queries?: Record<string, string>
    query?: string
    engines?: string[]
    max_assets?: number
  }): Promise<Record<string, number>> {
    if (params.queries) {
      // Estimate cost for native queries map
      const costs: Record<string, number> = {}
      for (const [engine, query] of Object.entries(params.queries)) {
        costs[engine] = this.quotaManager.estimateCostForQuery(query, engine, params.max_assets || 1000)
      }
      return costs
    } else if (params.query && params.engines) {
      // Estimate cost for single query with engines
      return this.quotaManager.estimateCost(
        params.query,
        params.engines,
        params.max_assets || 1000,
      )
    } else {
      throw new Error('Either queries or (query and engines) must be provided')
    }
  }
}