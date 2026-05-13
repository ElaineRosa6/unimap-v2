export interface Asset {
    id: string;
    ip: string;
    port: number;
    protocol: string;
    host: string;
    url: string;
    title: string;
    server: string;
    banner: string;
    source: string;
    sources: string[];
    query_id: string;
    discovery_time: string;
    last_seen: string;
    verified_time: string;
    time_gap_days: number;
    verification?: Verification;
    annotations?: Annotation;
    screenshot?: ScreenshotInfo;
    extra?: Record<string, unknown>;
}
export interface Verification {
    status: string;
    confidence: number;
    current_status: string;
    original_status: string;
    status_changed: boolean;
    response_time_ms: number;
    service: string;
    version: string;
    fingerprint: string;
    verified_at: string;
    expires_at: string;
}
export interface Annotation {
    is_expired: boolean;
    risk_level: string;
    risk_factors: string[];
    freshness: number;
    cross_verified: boolean;
    verification_status: string;
    verification_confidence: number;
    geo?: GeoInfo;
    tags?: string[];
}
export interface GeoInfo {
    country: string;
    province: string;
    city: string;
    lat: number;
    lon: number;
}
export interface ScreenshotInfo {
    path: string;
    captured_at: string;
}
export interface SearchRequest {
    queries?: Record<string, string>;
    query?: string;
    engines?: string[];
    max_assets?: number;
    verify_alive?: boolean;
    capture_screenshot?: boolean;
    channel?: 'api' | 'browser' | 'both';
}
export interface SearchResult {
    assets: Asset[];
    total: number;
    duplicates: number;
    stats?: SearchStats;
    quota_consumed?: Record<string, number>;
    error?: string;
}
export interface SearchStats {
    engines_used: string[];
    channel: string;
    execution_time: number;
    verified_count: number;
    alive_count: number;
    dead_count: number;
}
export interface QuotaStatus {
    engine: string;
    has_api_key: boolean;
    api_key_balance: number;
    is_browser_logged: boolean;
    last_check_time: string;
    expires_at: string;
}
export interface EngineInfo {
    name: string;
    type: 'api' | 'browser' | 'both';
    auth_method: 'api_key' | 'cookie' | 'none';
    query_syntax: string;
    rate_limit: {
        qps: number;
        requests_per_minute: number;
        requests_per_day: number;
    };
    cost_model: {
        cost_per_query: number;
        cost_per_asset: number;
        free_quota: number;
    };
    enabled: boolean;
}
//# sourceMappingURL=types.d.ts.map