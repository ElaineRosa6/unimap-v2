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
    async checkAuthStatus(engine) {
        const resp = await axios_1.default.get(`${this.config.serverUrl}/api/v1/auth/status/${engine}`, {
            headers: this.getAuthHeaders(),
        });
        return resp.data;
    }
    async checkAllAuthStatus() {
        const resp = await axios_1.default.get(`${this.config.serverUrl}/api/v1/auth/status`, {
            headers: this.getAuthHeaders(),
        });
        return resp.data;
    }
    async setApiKey(engine, key, email) {
        await axios_1.default.post(`${this.config.serverUrl}/api/v1/auth/${engine}/apikey`, { key, email }, { headers: this.getAuthHeaders() });
    }
    async setCookies(engine, cookies, ttl) {
        await axios_1.default.post(`${this.config.serverUrl}/api/v1/auth/${engine}/cookies`, { cookies, ttl }, { headers: this.getAuthHeaders() });
    }
    async refreshCookie(engine) {
        await axios_1.default.post(`${this.config.serverUrl}/api/v1/auth/${engine}/refresh`, {}, { headers: this.getAuthHeaders() });
    }
    async getEngineInfo(engine) {
        const resp = await axios_1.default.get(`${this.config.serverUrl}/api/v1/engine/${engine}`, {
            headers: this.getAuthHeaders(),
        });
        return resp.data;
    }
    async listEngines() {
        const resp = await axios_1.default.get(`${this.config.serverUrl}/api/v1/engine`, {
            headers: this.getAuthHeaders(),
        });
        return resp.data;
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