"use strict";
var __importDefault = (this && this.__importDefault) || function (mod) {
    return (mod && mod.__esModule) ? mod : { "default": mod };
};
Object.defineProperty(exports, "__esModule", { value: true });
exports.AuthCoordinator = void 0;
const axios_1 = __importDefault(require("axios"));
class AuthCoordinator {
    constructor(config) {
        this.config = config;
    }
    getApiKey() {
        return this.config.apiKey;
    }
    async getQuotaStatus(engine) {
        const url = engine
            ? `${this.config.serverUrl}/api/v2/quota/${engine}`
            : `${this.config.serverUrl}/api/v2/quota`;
        const resp = await axios_1.default.get(url, {
            headers: this.getAuthHeaders(),
        });
        return resp.data;
    }
    async getEngineInfo(engine) {
        const resp = await axios_1.default.get(`${this.config.serverUrl}/api/v2/engines`, {
            headers: this.getAuthHeaders(),
        });
        const engines = resp.data.engines || [];
        const found = engines.find((e) => e.name === engine);
        if (!found) {
            throw new Error(`Engine ${engine} not found`);
        }
        return found;
    }
    async listEngines() {
        const resp = await axios_1.default.get(`${this.config.serverUrl}/api/v2/engines`, {
            headers: this.getAuthHeaders(),
        });
        return resp.data.engines || [];
    }
    getAuthHeaders() {
        const headers = {
            'Content-Type': 'application/json',
        };
        if (this.config.apiKey) {
            headers['Authorization'] = `Bearer ${this.config.apiKey}`;
        }
        return headers;
    }
}
exports.AuthCoordinator = AuthCoordinator;
//# sourceMappingURL=auth-coordinator.js.map