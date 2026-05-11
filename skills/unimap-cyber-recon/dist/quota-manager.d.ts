import { QuotaStatus } from './types';
export interface QuotaConfig {
    global: {
        max_queries_per_day: number;
        max_assets_per_query: number;
        max_total_assets_per_day: number;
    };
    engines: Record<string, {
        api_balance: number;
        cost_per_query: number;
        cost_per_asset: number;
        auto_search_limit: number;
        browser_mode_available: boolean;
    }>;
}
export declare class QuotaManager {
    private config;
    private usage;
    private configPath;
    constructor(configPath: string);
    private loadConfig;
    private getDefaultConfig;
    checkGlobalQuota(): {
        allowed: boolean;
        reason?: string;
    };
    checkEngineQuota(engine: string, estimatedAssets: number): {
        allowed: boolean;
        reason?: string;
    };
    consumeQuota(engine: string, assetsCount: number): void;
    getQuotaStatus(engine: string): QuotaStatus;
    estimateCost(query: string, engines: string[], maxAssets: number): Record<string, number>;
    estimateCostForQuery(query: string, engine: string, maxAssets: number): number;
    saveConfig(): void;
    getConfig(): QuotaConfig;
}
//# sourceMappingURL=quota-manager.d.ts.map