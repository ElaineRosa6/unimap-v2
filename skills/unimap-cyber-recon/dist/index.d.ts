import { SearchRequest, SearchResult } from './types';
export interface SkillConfig {
    serverUrl: string;
    quotaConfigPath: string;
    apiKey?: string;
}
export declare class UniMapSkill {
    private quotaManager;
    private authCoordinator;
    private decisionEngine;
    private serverUrl;
    constructor(config: SkillConfig);
    searchAssets(params: SearchRequest): Promise<SearchResult>;
    getQuotaStatus(engine?: string): Promise<Record<string, any>>;
    getEngineInfo(engine: string): Promise<any>;
    getAuthStatus(engine: string): Promise<any>;
    estimateQueryCost(params: {
        queries?: Record<string, string>;
        query?: string;
        engines?: string[];
        max_assets?: number;
    }): Promise<Record<string, number>>;
}
//# sourceMappingURL=index.d.ts.map