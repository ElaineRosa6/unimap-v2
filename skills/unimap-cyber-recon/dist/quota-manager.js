"use strict";
var __importDefault = (this && this.__importDefault) || function (mod) {
    return (mod && mod.__esModule) ? mod : { "default": mod };
};
Object.defineProperty(exports, "__esModule", { value: true });
exports.QuotaManager = void 0;
const fs_1 = __importDefault(require("fs"));
class QuotaManager {
    constructor(configPath) {
        this.configPath = configPath;
        this.config = this.loadConfig(configPath);
        this.usage = {
            queriesToday: 0,
            assetsToday: 0,
            lastResetDate: new Date().toISOString().split('T')[0],
        };
    }
    loadConfig(configPath) {
        if (!fs_1.default.existsSync(configPath)) {
            return this.getDefaultConfig();
        }
        const raw = fs_1.default.readFileSync(configPath, 'utf-8');
        return JSON.parse(raw);
    }
    getDefaultConfig() {
        return {
            global: {
                max_queries_per_day: 100,
                max_assets_per_query: 1000,
                max_total_assets_per_day: 5000,
            },
            engines: {
                fofa: {
                    api_balance: 1500,
                    cost_per_query: 1,
                    cost_per_asset: 0.1,
                    auto_search_limit: 10,
                    browser_mode_available: true,
                },
                hunter: {
                    api_balance: 8000,
                    cost_per_query: 0.5,
                    cost_per_asset: 0.05,
                    auto_search_limit: 50,
                    browser_mode_available: true,
                },
                zoomeye: {
                    api_balance: 200,
                    cost_per_query: 2,
                    cost_per_asset: 0.2,
                    auto_search_limit: 5,
                    browser_mode_available: true,
                },
                quake: {
                    api_balance: 500,
                    cost_per_query: 1.5,
                    cost_per_asset: 0.15,
                    auto_search_limit: 20,
                    browser_mode_available: true,
                },
            },
        };
    }
    checkGlobalQuota() {
        const today = new Date().toISOString().split('T')[0];
        if (this.usage.lastResetDate !== today) {
            this.usage.queriesToday = 0;
            this.usage.assetsToday = 0;
            this.usage.lastResetDate = today;
        }
        if (this.usage.queriesToday >= this.config.global.max_queries_per_day) {
            return { allowed: false, reason: 'Daily query limit exceeded' };
        }
        return { allowed: true };
    }
    checkEngineQuota(engine, estimatedAssets) {
        const engineConfig = this.config.engines[engine];
        if (!engineConfig) {
            return { allowed: false, reason: `Engine ${engine} not configured` };
        }
        if (engineConfig.api_balance <= 0) {
            return { allowed: false, reason: `Engine ${engine} balance is insufficient` };
        }
        const estimatedCost = estimatedAssets * engineConfig.cost_per_asset;
        if (engineConfig.api_balance < estimatedCost) {
            return { allowed: false, reason: `Engine ${engine} balance insufficient for estimated cost` };
        }
        return { allowed: true };
    }
    consumeQuota(engine, assetsCount) {
        this.usage.queriesToday++;
        this.usage.assetsToday += assetsCount;
        const engineConfig = this.config.engines[engine];
        if (engineConfig) {
            const cost = assetsCount * engineConfig.cost_per_asset;
            engineConfig.api_balance -= cost;
        }
        this.saveConfig();
    }
    getQuotaStatus(engine) {
        const engineConfig = this.config.engines[engine];
        return {
            engine,
            has_api_key: !!engineConfig && engineConfig.api_balance > 0,
            api_key_balance: engineConfig?.api_balance ?? 0,
            is_browser_logged: engineConfig?.browser_mode_available ?? false,
            last_check_time: new Date().toISOString(),
            expires_at: '',
        };
    }
    estimateCost(query, engines, maxAssets) {
        const costs = {};
        for (const engine of engines) {
            const engineConfig = this.config.engines[engine];
            if (!engineConfig)
                continue;
            costs[engine] = engineConfig.cost_per_query + (maxAssets * engineConfig.cost_per_asset);
        }
        return costs;
    }
    // Estimate cost for a single native query on a specific engine
    estimateCostForQuery(query, engine, maxAssets) {
        const engineConfig = this.config.engines[engine];
        if (!engineConfig)
            return 0;
        return engineConfig.cost_per_query + (maxAssets * engineConfig.cost_per_asset);
    }
    saveConfig() {
        fs_1.default.writeFileSync(this.configPath, JSON.stringify(this.config, null, 2), 'utf-8');
    }
    getConfig() {
        return this.config;
    }
}
exports.QuotaManager = QuotaManager;
//# sourceMappingURL=quota-manager.js.map