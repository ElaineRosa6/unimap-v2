package v2

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gorilla/mux"
	"github.com/unimap-icp-hunter/project/internal/service"
)

// ServerInfo defines the interface for server information
type ServerInfo interface {
	GetVersion() string
	GetUptime() time.Duration
}

type Handler struct {
	v2QueryService *service.V2QueryService
	serverInfo     ServerInfo
}

func NewHandler(v2QueryService *service.V2QueryService, serverInfo ServerInfo) *Handler {
	return &Handler{
		v2QueryService: v2QueryService,
		serverInfo:     serverInfo,
	}
}

func (h *Handler) RegisterRoutes(r *mux.Router) {
	api := r.PathPrefix("/api/v2").Subrouter()

	api.HandleFunc("/query", h.handleQuery).Methods("POST")
	api.HandleFunc("/query/sync", h.handleQuerySync).Methods("POST")
	api.HandleFunc("/quota", h.handleQuota).Methods("GET")
	api.HandleFunc("/quota/{engine}", h.handleQuotaEngine).Methods("GET")
	api.HandleFunc("/engines", h.handleEngines).Methods("GET")
	api.HandleFunc("/health", h.handleHealth).Methods("GET")
}

func (h *Handler) handleQuery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query    string            `json:"query"`
		Queries  map[string]string `json:"queries,omitempty"`
		Engines  []string          `json:"engines,omitempty"`
		PageSize int               `json:"page_size,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}

	// Validate input
	if len(req.Queries) == 0 {
		if req.Query == "" {
			h.writeError(w, http.StatusBadRequest, "missing_query", "either 'query' or 'queries' must be provided", nil)
			return
		}
		// If only query is provided, use engines list to create queries
		if len(req.Engines) == 0 {
			h.writeError(w, http.StatusBadRequest, "missing_engines", "engines must be specified when using 'query'", nil)
			return
		}
		req.Queries = make(map[string]string)
		for _, engine := range req.Engines {
			req.Queries[engine] = req.Query
		}
	}

	ctx := r.Context()
	response, err := h.v2QueryService.ExecuteNativeQuery(ctx, req.Queries, req.PageSize)
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "query_failed", err.Error(), nil)
		return
	}

	// Convert assets to AssetResponse format
	assets := make([]AssetResponse, len(response.Assets))
	for i, asset := range response.Assets {
		assets[i] = AssetResponse{
			IP:          asset.IP,
			Port:        asset.Port,
			Protocol:    asset.Protocol,
			URL:         asset.URL,
			Host:        asset.Host,
			Title:       asset.Title,
			Server:      asset.Server,
			Banner:      asset.BodySnippet, // Map BodySnippet to Banner
			Source:      asset.Source,
			CountryCode: asset.CountryCode,
			Region:      asset.Region,
			City:        asset.City,
			Extra:       asset.Extra,
		}
	}

	// Determine engines list from queries
	engines := make([]string, 0, len(req.Queries))
	for engine := range req.Queries {
		engines = append(engines, engine)
	}

	v2Response := QueryResponse{
		Query:       req.Query,
		Engines:     engines,
		Assets:      assets,
		TotalCount:  response.TotalCount,
		EngineStats: response.EngineStats,
		Errors:      response.Errors,
	}

	h.writeSuccess(w, v2Response)
}

func (h *Handler) handleQuerySync(w http.ResponseWriter, r *http.Request) {
	h.handleQuery(w, r)
}

func (h *Handler) handleQuota(w http.ResponseWriter, r *http.Request) {
	quotaStatus := h.v2QueryService.GetQuotaStatus(r.Context())

	quotas := make([]QuotaResponse, 0, len(quotaStatus))
	for _, q := range quotaStatus {
		quotas = append(quotas, QuotaResponse{
			Engine:         q.Engine,
			HasAPIKey:      q.HasAPIKey,
			APIKeyBalance:  q.APIKeyBalance,
			IsBrowserLogged: q.IsBrowserLogged,
			LastCheckTime:  q.LastCheckTime.Unix(),
			ExpiresAt:      q.ExpiresAt.Unix(),
		})
	}

	if len(quotas) == 0 {
		engines := h.v2QueryService.GetAvailableEngines()
		for _, e := range engines {
			quotas = append(quotas, QuotaResponse{
				Engine:    e,
				HasAPIKey: false,
			})
		}
	}

	h.writeSuccess(w, map[string]interface{}{
		"quotas": quotas,
		"total":  len(quotas),
	})
}

func (h *Handler) handleQuotaEngine(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	engineName := vars["engine"]

	quotaStatus := h.v2QueryService.GetQuotaStatus(r.Context())

	q, ok := quotaStatus[engineName]
	if !ok {
		h.writeError(w, http.StatusNotFound, "engine_not_found", "engine "+engineName+" not found or not authenticated", nil)
		return
	}

	h.writeSuccess(w, QuotaResponse{
		Engine:         q.Engine,
		HasAPIKey:      q.HasAPIKey,
		APIKeyBalance:  q.APIKeyBalance,
		IsBrowserLogged: q.IsBrowserLogged,
		LastCheckTime:  q.LastCheckTime.Unix(),
		ExpiresAt:      q.ExpiresAt.Unix(),
	})
}

func (h *Handler) handleEngines(w http.ResponseWriter, r *http.Request) {
	// Get available engines from v2 query service
	engines := h.v2QueryService.GetAvailableEngines()
	
	h.writeSuccess(w, map[string]interface{}{
		"engines": engines,
	})
}

func (h *Handler) handleHealth(w http.ResponseWriter, r *http.Request) {
	h.writeSuccess(w, HealthResponse{
		Status:     "healthy",
		Version:    h.serverInfo.GetVersion(),
		Uptime:     int64(h.serverInfo.GetUptime().Seconds()),
		Components: map[string]bool{"database": true, "cache": true},
		Details:    map[string]interface{}{},
	})
}

func (h *Handler) writeSuccess(w http.ResponseWriter, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(NewSuccessResponse(data))
}

func (h *Handler) writeError(w http.ResponseWriter, status int, code, message string, details interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(NewErrorResponse(code, message, details))
}