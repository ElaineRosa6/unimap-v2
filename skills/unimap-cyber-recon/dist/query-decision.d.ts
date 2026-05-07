import { QuotaManager } from './quota-manager';
import { AuthCoordinator } from './auth-coordinator';
import { SearchRequest } from './types';
export interface EngineChoice {
    engine: string;
    channel: 'api' | 'browser' | 'both';
    reason: string;
    estimated_cost: number;
    estimated_result: number;
}
export interface QueryDecision {
    primary_channel: 'api' | 'browser' | 'both';
    fallback_channel?: 'api' | 'browser' | 'both';
    engines: EngineChoice[];
}
export declare class QueryDecisionEngine {
    private quotaManager;
    private authCoordinator;
    constructor(quotaManager: QuotaManager, authCoordinator: AuthCoordinator);
    decide(req: SearchRequest): Promise<QueryDecision>;
    getAvailableEngines(): Promise<string[]>;
}
//# sourceMappingURL=query-decision.d.ts.map