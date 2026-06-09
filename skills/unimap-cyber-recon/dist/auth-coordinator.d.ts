import { QuotaStatus, EngineInfo } from './types';
export interface AuthCoordinatorConfig {
    serverUrl: string;
    apiKey?: string;
}
export declare class AuthCoordinator {
    private config;
    constructor(config: AuthCoordinatorConfig);
    getApiKey(): string | undefined;
    getQuotaStatus(engine?: string): Promise<QuotaStatus | Record<string, QuotaStatus>>;
    getEngineInfo(engine: string): Promise<EngineInfo>;
    listEngines(): Promise<EngineInfo[]>;
    private getAuthHeaders;
}
//# sourceMappingURL=auth-coordinator.d.ts.map