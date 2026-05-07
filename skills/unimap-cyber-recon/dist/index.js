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
        const decision = await this.decisionEngine.decide(params);
        const resp = await axios_1.default.post(`${this.serverUrl}/api/v1/search`, {
            query: params.query,
            engines: decision.engines.map(e => e.engine),
            max_assets: params.max_assets || 1000,
            verify_alive: params.verify_alive ?? true,
            capture_screenshot: params.capture_screenshot ?? false,
        }, {
            headers: {
                'Content-Type': 'application/json',
                ...(this.authCoordinator['config'].apiKey
                    ? { Authorization: `Bearer ${this.authCoordinator['config'].apiKey}` }
                    : {}),
            },
        });
        const result = resp.data;
        for (const engine of decision.engines) {
            this.quotaManager.consumeQuota(engine.engine, result.assets.length);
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
        return this.quotaManager.estimateCost(params.query, params.engines, params.max_assets || 1000);
    }
}
exports.UniMapSkill = UniMapSkill;
//# sourceMappingURL=index.js.map