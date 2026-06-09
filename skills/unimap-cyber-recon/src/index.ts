import { QuotaManager } from './quota-manager'
import { AuthCoordinator } from './auth-coordinator'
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
  private serverUrl: string

  constructor(config: SkillConfig) {
    this.serverUrl = config.serverUrl
    this.quotaManager = new QuotaManager(config.quotaConfigPath)
    this.authCoordinator = new AuthCoordinator({
      serverUrl: config.serverUrl,
      apiKey: config.apiKey,
    })
  }

  async searchAssets(params: SearchRequest): Promise<SearchResult> {
    const globalCheck = this.quotaManager.checkGlobalQuota()
    if (!globalCheck.allowed) {
      throw new Error(globalCheck.reason)
    }

    const resp = await axios.post(
      `${this.serverUrl}/api/v2/query`,
      {
        ...(params.queries ? { queries: params.queries } : { query: params.query, engines: params.engines }),
        page_size: params.max_assets || 1000,
      },
      {
        headers: {
          'Content-Type': 'application/json',
          ...(this.authCoordinator.getApiKey()
            ? { Authorization: `Bearer ${this.authCoordinator.getApiKey()}` }
            : {}),
        },
      }
    )

    const result = resp.data as SearchResult

    if (params.queries) {
      for (const engine of Object.keys(params.queries)) {
        this.quotaManager.consumeQuota(engine, result.assets.length)
      }
    } else if (params.engines) {
      for (const engine of params.engines) {
        this.quotaManager.consumeQuota(engine, result.assets.length)
      }
    }

    return result
  }

  async queryICP(domain: string): Promise<any> {
    const resp = await axios.post(
      `${this.serverUrl}/api/v2/icp/query`,
      { domain },
      {
        headers: {
          'Content-Type': 'application/json',
          ...(this.authCoordinator.getApiKey()
            ? { Authorization: `Bearer ${this.authCoordinator.getApiKey()}` }
            : {}),
        },
      }
    )
    return resp.data
  }

  async discoverSubdomains(params: {
    domain: string
    recursive?: boolean
    all_sources?: boolean
    sources?: string[]
  }): Promise<any> {
    const resp = await axios.post(
      `${this.serverUrl}/api/v2/pdtools/subfinder`,
      params,
      {
        headers: {
          'Content-Type': 'application/json',
          ...(this.authCoordinator.getApiKey()
            ? { Authorization: `Bearer ${this.authCoordinator.getApiKey()}` }
            : {}),
        },
      }
    )
    return resp.data
  }

  async scanPorts(params: {
    target: string
    ports?: string
    top_ports?: number
    rate?: number
  }): Promise<any> {
    const resp = await axios.post(
      `${this.serverUrl}/api/v2/pdtools/naabu`,
      params,
      {
        headers: {
          'Content-Type': 'application/json',
          ...(this.authCoordinator.getApiKey()
            ? { Authorization: `Bearer ${this.authCoordinator.getApiKey()}` }
            : {}),
        },
      }
    )
    return resp.data
  }

  async probeHTTP(params: {
    targets: string[]
    title?: boolean
    status_code?: boolean
    tech_detect?: boolean
    follow_redirect?: boolean
  }): Promise<any> {
    const resp = await axios.post(
      `${this.serverUrl}/api/v2/pdtools/httpx`,
      params,
      {
        headers: {
          'Content-Type': 'application/json',
          ...(this.authCoordinator.getApiKey()
            ? { Authorization: `Bearer ${this.authCoordinator.getApiKey()}` }
            : {}),
        },
      }
    )
    return resp.data
  }

  async scanVulns(params: {
    targets: string[]
    templates_path?: string
    severity?: string
  }): Promise<any> {
    const resp = await axios.post(
      `${this.serverUrl}/api/v2/pdtools/nuclei`,
      params,
      {
        headers: {
          'Content-Type': 'application/json',
          ...(this.authCoordinator.getApiKey()
            ? { Authorization: `Bearer ${this.authCoordinator.getApiKey()}` }
            : {}),
        },
      }
    )
    return resp.data
  }

  async runWorkflow(params: {
    target: string
    mode?: string
    scenario?: string
    tools?: string[]
    proxy?: string
  }): Promise<any> {
    const resp = await axios.post(
      `${this.serverUrl}/api/v2/pdtools/workflow`,
      params,
      {
        headers: {
          'Content-Type': 'application/json',
          ...(this.authCoordinator.getApiKey()
            ? { Authorization: `Bearer ${this.authCoordinator.getApiKey()}` }
            : {}),
        },
      }
    )
    return resp.data
  }

  async listAvailableTools(): Promise<string[]> {
    const resp = await axios.get(
      `${this.serverUrl}/api/v2/pdtools/tools`,
      {
        headers: {
          'Content-Type': 'application/json',
          ...(this.authCoordinator.getApiKey()
            ? { Authorization: `Bearer ${this.authCoordinator.getApiKey()}` }
            : {}),
        },
      }
    )
    return resp.data.data?.tools || []
  }

  async getQuotaStatus(engine?: string): Promise<Record<string, any>> {
    return this.authCoordinator.getQuotaStatus(engine)
  }

  async getEngineInfo(engine: string): Promise<any> {
    return this.authCoordinator.getEngineInfo(engine)
  }

  async getAuthStatus(engine: string): Promise<any> {
    return this.authCoordinator.getQuotaStatus(engine)
  }

  async estimateQueryCost(params: {
    queries?: Record<string, string>
    query?: string
    engines?: string[]
    max_assets?: number
  }): Promise<Record<string, number>> {
    if (params.queries) {
      const costs: Record<string, number> = {}
      for (const [engine, query] of Object.entries(params.queries)) {
        costs[engine] = this.quotaManager.estimateCostForQuery(query, engine, params.max_assets || 1000)
      }
      return costs
    } else if (params.query && params.engines) {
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
