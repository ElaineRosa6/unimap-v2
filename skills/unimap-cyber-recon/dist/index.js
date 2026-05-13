"use strict";
var __importDefault = (this && this.__importDefault) || function (mod) {
    return (mod && mod.__esModule) ? mod : { "default": mod };
};
Object.defineProperty(exports, "__esModule", { value: true });
exports.UniMapSkill = void 0;
const quota_manager_1 = require("./quota-manager");
const auth_coordinator_1 = require("./auth-coordinator");
const query_decision_1 = require("./query-decision");
const axios_1 = __importDefault(require("axios"));
class UniMapSkill {
    constructor(config) {
        this.serverUrl = config.serverUrl;
        this.quotaManager = new quota_manager_1.QuotaManager(config.quotaConfigPath);
        this.authCoordinator = new auth_coordinator_1.AuthCoordinator({
            serverUrl: config.serverUrl,
            apiKey: config.apiKey,
        });
        this.decisionEngine = new query_decision_1.QueryDecisionEngine(this.quotaManager, this.authCoordinator);
    }
    async searchAssets(params) {
        const globalCheck = this.quotaManager.checkGlobalQuota();
        if (!globalCheck.allowed) {
            throw new Error(globalCheck.reason);
        }
        // In UniMap v2, the AI Agent is responsible for generating native engine queries
        // The skill should execute these native queries directly without translation
        const resp = await axios_1.default.post(`${this.serverUrl}/api/v2/query`, {
            // Support both query formats:
            // 1. Native queries map: { "fofa": "ip=\"1.1.1.1\"", "hunter": "ip=1.1.1.1" }
            // 2. Single query with engines: { "query": "ip=\"1.1.1.1\"", "engines": ["fofa", "hunter"] }
            ...(params.queries ? { queries: params.queries } : { query: params.query, engines: params.engines }),
            page_size: params.max_assets || 1000,
        }, {
            headers: {
                'Content-Type': 'application/json',
                ...(this.authCoordinator['config'].apiKey
                    ? { Authorization: `Bearer ${this.authCoordinator['config'].apiKey}` }
                    : {}),
            },
        });
        const result = resp.data;
        // Consume quota based on actual results
        if (params.queries) {
            // For native queries map format
            for (const engine of Object.keys(params.queries)) {
                this.quotaManager.consumeQuota(engine, result.assets.length);
            }
        }
        else if (params.engines) {
            // For single query with engines format
            for (const engine of params.engines) {
                this.quotaManager.consumeQuota(engine, result.assets.length);
            }
        }
        return result;
    }
    async getQuotaStatus(engine) {
        if (engine) {
            return this.quotaManager.getQuotaStatus(engine);
        }
        const allEngines = await this.authCoordinator.listEngines();
        const status = {};
        for (const e of allEngines) {
            status[e.name] = this.quotaManager.getQuotaStatus(e.name);
        }
        return status;
    }
    async getEngineInfo(engine) {
        return this.authCoordinator.getEngineInfo(engine);
    }
    async getAuthStatus(engine) {
        return this.authCoordinator.checkAuthStatus(engine);
    }
    async estimateQueryCost(params) {
        if (params.queries) {
            // Estimate cost for native queries map
            const costs = {};
            for (const [engine, query] of Object.entries(params.queries)) {
                costs[engine] = this.quotaManager.estimateCostForQuery(query, engine, params.max_assets || 1000);
            }
            return costs;
        }
        else if (params.query && params.engines) {
            // Estimate cost for single query with engines
            return this.quotaManager.estimateCost(params.query, params.engines, params.max_assets || 1000);
        }
        else {
            throw new Error('Either queries or (query and engines) must be provided');
        }
    }
}
exports.UniMapSkill = UniMapSkill;
//# sourceMappingURL=index.js.map