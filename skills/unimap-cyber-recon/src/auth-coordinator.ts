import axios from 'axios'
import { QuotaStatus, EngineInfo } from './types'

export interface AuthCoordinatorConfig {
  serverUrl: string
  apiKey?: string
}

export class AuthCoordinator {
  private config: AuthCoordinatorConfig

  constructor(config: AuthCoordinatorConfig) {
    this.config = config
  }

  getApiKey(): string | undefined {
    return this.config.apiKey
  }

  async getQuotaStatus(engine?: string): Promise<QuotaStatus | Record<string, QuotaStatus>> {
    const url = engine
      ? `${this.config.serverUrl}/api/v2/quota/${engine}`
      : `${this.config.serverUrl}/api/v2/quota`

    const resp = await axios.get(url, {
      headers: this.getAuthHeaders(),
    })

    return resp.data
  }

  async getEngineInfo(engine: string): Promise<EngineInfo> {
    const resp = await axios.get(`${this.config.serverUrl}/api/v2/engines`, {
      headers: this.getAuthHeaders(),
    })

    const engines = resp.data.engines || []
    const found = engines.find((e: EngineInfo) => e.name === engine)
    if (!found) {
      throw new Error(`Engine ${engine} not found`)
    }

    return found
  }

  async listEngines(): Promise<EngineInfo[]> {
    const resp = await axios.get(`${this.config.serverUrl}/api/v2/engines`, {
      headers: this.getAuthHeaders(),
    })

    return resp.data.engines || []
  }

  private getAuthHeaders(): Record<string, string> {
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
    }

    if (this.config.apiKey) {
      headers['Authorization'] = `Bearer ${this.config.apiKey}`
    }

    return headers
  }
}
