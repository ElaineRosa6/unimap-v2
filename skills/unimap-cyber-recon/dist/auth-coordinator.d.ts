import { QuotaStatus, EngineInfo } from './types';
export interface AuthCoordinatorConfig {
    serverUrl: string;
    apiKey?: string;
}
export declare class AuthCoordinator {
    private config;
    constructor(config: AuthCoordinatorConfig);
    checkAuthStatus(engine: string): Promise<QuotaStatus>;
    checkAllAuthStatus(): Promise<Record<string, QuotaStatus>>;
    setApiKey(engine: string, key: string, email?: string): Promise<void>;
    setCookies(engine: string, cookies: Record<string, string>, ttl: number): Promise<void>;
    refreshCookie(engine: string): Promise<void>;
    getEngineInfo(engine: string): Promise<EngineInfo>;
    listEngines(): Promise<EngineInfo[]>;
    private getAuthHeaders;
}
//# sourceMappingURL=auth-coordinator.d.ts.map