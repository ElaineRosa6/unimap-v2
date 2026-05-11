"use strict";
Object.defineProperty(exports, "__esModule", { value: true });
exports.QueryDecisionEngine = void 0;
class QueryDecisionEngine {
    constructor(quotaManager, authCoordinator) {
        this.quotaManager = quotaManager;
        this.authCoordinator = authCoordinator;
    }
    async decide(req) {
        const globalCheck = this.quotaManager.checkGlobalQuota();
        if (!globalCheck.allowed) {
            throw new Error(globalCheck.reason);
        }
        const engines = req.engines || await this.getAvailableEngines();
        const choices = [];
        for (const engine of engines) {
            const authStatus = await this.authCoordinator.checkAuthStatus(engine);
            const engineInfo = await this.authCoordinator.getEngineInfo(engine);
            if (authStatus.has_api_key && authStatus.api_key_balance > 0) {
                // In v2, the AI Agent should handle query decision, so this method may not be called
                // But we keep it for backward compatibility
                if (!req.query) {
                    continue;
                }
                const engineCheck = this.quotaManager.checkEngineQuota(engine, req.max_assets || 1000);
                if (engineCheck.allowed) {
                    const costEstimate = this.quotaManager.estimateCost(req.query, [engine], req.max_assets || 1000);
                    choices.push({
                        engine,
                        channel: 'api',
                        reason: `API key available with balance ${authStatus.api_key_balance}`,
                        estimated_cost: costEstimate[engine] || 0,
                        estimated_result: req.max_assets || 1000,
                    });
                }
            }
            if (authStatus.is_browser_logged) {
                const channel = authStatus.has_api_key ? 'both' : 'browser';
                choices.push({
                    engine,
                    channel,
                    reason: 'Browser login available',
                    estimated_cost: 0,
                    estimated_result: req.max_assets || 1000,
                });
            }
        }
        if (choices.length === 0) {
            throw new Error('No authenticated engines available for query');
        }
        const decision = {
            primary_channel: choices[0].channel,
            engines: choices,
        };
        if (choices.length > 1) {
            decision.fallback_channel = choices[1].channel;
        }
        return decision;
    }
    async getAvailableEngines() {
        const engines = await this.authCoordinator.listEngines();
        return engines
            .filter(e => e.enabled)
            .map(e => e.name);
    }
}
exports.QueryDecisionEngine = QueryDecisionEngine;
//# sourceMappingURL=query-decision.js.map