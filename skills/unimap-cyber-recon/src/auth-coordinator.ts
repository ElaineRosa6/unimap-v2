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

  async checkAuthStatus(engine: string): Promise<QuotaStatus> {
    const resp = await axios.get(`${this.config.serverUrl}/api/v1/auth/status/${engine}`, {
      headers: this.getAuthHeaders(),
    })

    return resp.data as QuotaStatus
  }

  async checkAllAuthStatus(): Promise<Record<string, QuotaStatus>> {
    const resp = await axios.get(`${this.config.serverUrl}/api/v1/auth/status`, {
      headers: this.getAuthHeaders(),
    })

    return resp.data as Record<string, QuotaStatus>
  }

  async setApiKey(engine: string, key: string, email?: string): Promise<void> {
    await axios.post(
      `${this.config.serverUrl}/api/v1/auth/${engine}/apikey`,
      { key, email },
      { headers: this.getAuthHeaders() },
    )
  }

  async setCookies(engine: string, cookies: Record<string, string>, ttl: number): Promise<void> {
    await axios.post(
      `${this.config.serverUrl}/api/v1/auth/${engine}/cookies`,
      { cookies, ttl },
      { headers: this.getAuthHeaders() },
    )
  }

  async refreshCookie(engine: string): Promise<void> {
    await axios.post(
      `${this.config.serverUrl}/api/v1/auth/${engine}/refresh`,
      {},
      { headers: this.getAuthHeaders() },
    )
  }

  async getEngineInfo(engine: string): Promise<EngineInfo> {
    const resp = await axios.get(`${this.config.serverUrl}/api/v1/engine/${engine}`, {
      headers: this.getAuthHeaders(),
    })

    return resp.data as EngineInfo
  }

  async listEngines(): Promise<EngineInfo[]> {
    const resp = await axios.get(`${this.config.serverUrl}/api/v1/engine`, {
      headers: this.getAuthHeaders(),
    })

    return resp.data as EngineInfo[]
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
