import fs from 'fs'
import path from 'path'
import { QuotaStatus, EngineInfo } from './types'

export interface QuotaConfig {
  global: {
    max_queries_per_day: number
    max_assets_per_query: number
    max_total_assets_per_day: number
  }
  engines: Record<string, {
    api_balance: number
    cost_per_query: number
    cost_per_asset: number
    auto_search_limit: number
    browser_mode_available: boolean
  }>
}

export class QuotaManager {
  private config: QuotaConfig
  private usage: {
    queriesToday: number
    assetsToday: number
    lastResetDate: string
  }
  private configPath: string

  constructor(configPath: string) {
    this.configPath = configPath
    this.config = this.loadConfig(configPath)
    this.usage = {
      queriesToday: 0,
      assetsToday: 0,
      lastResetDate: new Date().toISOString().split('T')[0],
    }
  }

  private loadConfig(configPath: string): QuotaConfig {
    if (!fs.existsSync(configPath)) {
      return this.getDefaultConfig()
    }

    const raw = fs.readFileSync(configPath, 'utf-8')
    return JSON.parse(raw) as QuotaConfig
  }

  private getDefaultConfig(): QuotaConfig {
    return {
      global: {
        max_queries_per_day: 100,
        max_assets_per_query: 1000,
        max_total_assets_per_day: 5000,
      },
      engines: {
        fofa: {
          api_balance: 1500,
          cost_per_query: 1,
          cost_per_asset: 0.1,
          auto_search_limit: 10,
          browser_mode_available: true,
        },
        hunter: {
          api_balance: 8000,
          cost_per_query: 0.5,
          cost_per_asset: 0.05,
          auto_search_limit: 50,
          browser_mode_available: true,
        },
        zoomeye: {
          api_balance: 200,
          cost_per_query: 2,
          cost_per_asset: 0.2,
          auto_search_limit: 5,
          browser_mode_available: true,
        },
        quake: {
          api_balance: 500,
          cost_per_query: 1.5,
          cost_per_asset: 0.15,
          auto_search_limit: 20,
          browser_mode_available: true,
        },
      },
    }
  }

  checkGlobalQuota(): { allowed: boolean; reason?: string } {
    const today = new Date().toISOString().split('T')[0]

    if (this.usage.lastResetDate !== today) {
      this.usage.queriesToday = 0
      this.usage.assetsToday = 0
      this.usage.lastResetDate = today
    }

    if (this.usage.queriesToday >= this.config.global.max_queries_per_day) {
      return { allowed: false, reason: 'Daily query limit exceeded' }
    }

    return { allowed: true }
  }

  checkEngineQuota(engine: string, estimatedAssets: number): { allowed: boolean; reason?: string } {
    const engineConfig = this.config.engines[engine]
    if (!engineConfig) {
      return { allowed: false, reason: `Engine ${engine} not configured` }
    }

    if (engineConfig.api_balance <= 0) {
      return { allowed: false, reason: `Engine ${engine} balance is insufficient` }
    }

    const estimatedCost = estimatedAssets * engineConfig.cost_per_asset
    if (engineConfig.api_balance < estimatedCost) {
      return { allowed: false, reason: `Engine ${engine} balance insufficient for estimated cost` }
    }

    return { allowed: true }
  }

  consumeQuota(engine: string, assetsCount: number): void {
    this.usage.queriesToday++
    this.usage.assetsToday += assetsCount

    const engineConfig = this.config.engines[engine]
    if (engineConfig) {
      const cost = assetsCount * engineConfig.cost_per_asset
      engineConfig.api_balance -= cost
    }

    this.saveConfig()
  }

  getQuotaStatus(engine: string): QuotaStatus {
    const engineConfig = this.config.engines[engine]

    return {
      engine,
      has_api_key: !!engineConfig && engineConfig.api_balance > 0,
      api_key_balance: engineConfig?.api_balance ?? 0,
      is_browser_logged: engineConfig?.browser_mode_available ?? false,
      last_check_time: new Date().toISOString(),
      expires_at: '',
    }
  }

  estimateCost(query: string, engines: string[], maxAssets: number): Record<string, number> {
    const costs: Record<string, number> = {}

    for (const engine of engines) {
      const engineConfig = this.config.engines[engine]
      if (!engineConfig) continue

      costs[engine] = engineConfig.cost_per_query + (maxAssets * engineConfig.cost_per_asset)
    }

    return costs
  }

  // Estimate cost for a single native query on a specific engine
  estimateCostForQuery(query: string, engine: string, maxAssets: number): number {
    const engineConfig = this.config.engines[engine]
    if (!engineConfig) return 0

    return engineConfig.cost_per_query + (maxAssets * engineConfig.cost_per_asset)
  }

  saveConfig(): void {
    fs.writeFileSync(this.configPath, JSON.stringify(this.config, null, 2), 'utf-8')
  }

  getConfig(): QuotaConfig {
    return this.config
  }
}
