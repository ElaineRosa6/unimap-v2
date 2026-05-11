package v2

type APIResponse struct {
	Success bool        `json:"success"`
	Data    interface{} `json:"data,omitempty"`
	Error   *APIError   `json:"error,omitempty"`
	Meta    *APIMeta    `json:"meta,omitempty"`
}

type APIError struct {
	Code    string      `json:"code"`
	Message string      `json:"message"`
	Details interface{} `json:"details,omitempty"`
}

type APIMeta struct {
	RequestID  string `json:"request_id,omitempty"`
	Timestamp  int64  `json:"timestamp,omitempty"`
	Page       int    `json:"page,omitempty"`
	PageSize   int    `json:"page_size,omitempty"`
	TotalCount int    `json:"total_count,omitempty"`
}

func NewSuccessResponse(data interface{}) APIResponse {
	return APIResponse{
		Success: true,
		Data:    data,
	}
}

func NewSuccessResponseWithMeta(data interface{}, meta *APIMeta) APIResponse {
	return APIResponse{
		Success: true,
		Data:    data,
		Meta:    meta,
	}
}

func NewErrorResponse(code, message string, details interface{}) APIResponse {
	return APIResponse{
		Success: false,
		Error: &APIError{
			Code:    code,
			Message: message,
			Details: details,
		},
	}
}

type QueryRequest struct {
	Query     string   `json:"query" binding:"required"`
	Engines   []string `json:"engines,omitempty"`
	MaxAssets int      `json:"max_assets,omitempty"`
	Page      int      `json:"page,omitempty"`
	PageSize  int      `json:"page_size,omitempty"`
}

type QueryResponse struct {
	Query       string           `json:"query"`
	Engines     []string         `json:"engines"`
	Assets      []AssetResponse  `json:"assets"`
	TotalCount  int              `json:"total_count"`
	EngineStats map[string]int   `json:"engine_stats"`
	Errors      []string         `json:"errors,omitempty"`
}

type AssetResponse struct {
	ID           string                 `json:"id"`
	IP           string                 `json:"ip"`
	Port         int                    `json:"port"`
	Protocol     string                 `json:"protocol"`
	URL          string                 `json:"url,omitempty"`
	Host         string                 `json:"host,omitempty"`
	Title        string                 `json:"title,omitempty"`
	Server       string                 `json:"server,omitempty"`
	Banner       string                 `json:"banner,omitempty"`
	Source       string                 `json:"source"`
	CountryCode  string                 `json:"country_code,omitempty"`
	Region       string                 `json:"region,omitempty"`
	City         string                 `json:"city,omitempty"`
	Extra        map[string]interface{} `json:"extra,omitempty"`
}

type QuotaResponse struct {
	Engine         string  `json:"engine"`
	HasAPIKey      bool    `json:"has_api_key"`
	APIKeyBalance  float64 `json:"api_key_balance,omitempty"`
	IsBrowserLogged bool   `json:"is_browser_logged"`
	LastCheckTime  int64   `json:"last_check_time,omitempty"`
	ExpiresAt      int64   `json:"expires_at,omitempty"`
}

type HealthResponse struct {
	Status     string                 `json:"status"`
	Version    string                 `json:"version"`
	Uptime     int64                  `json:"uptime"`
	Components map[string]bool        `json:"components"`
	Details    map[string]interface{} `json:"details,omitempty"`
}
