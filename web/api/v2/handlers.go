package v2

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gorilla/mux"
	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
)

// ServerInfo defines the interface for server information
type ServerInfo interface {
	GetVersion() string
	GetUptime() time.Duration
}

type Handler struct {
	v2QueryService *service.V2QueryService
	serverInfo     ServerInfo
	pdTools        *pdtools.Manager
	icpClient      *icp.Client
	apiAuth        *auth.AuthMiddleware
}

func NewHandler(v2QueryService *service.V2QueryService, serverInfo ServerInfo) *Handler {
	return &Handler{
		v2QueryService: v2QueryService,
		serverInfo:     serverInfo,
	}
}

// SetPDTools 设置 ProjectDiscovery 工具管理器
func (h *Handler) SetPDTools(mgr *pdtools.Manager) {
	h.pdTools = mgr
}

// SetICPClient 设置 ICP 查询客户端
func (h *Handler) SetICPClient(client *icp.Client) {
	h.icpClient = client
}

func (h *Handler) RegisterRoutes(r *mux.Router, apiAuth *auth.AuthMiddleware) {
	h.apiAuth = apiAuth
	api := r.PathPrefix("/api/v2").Subrouter()

	// 查询相关
	if apiAuth != nil {
		api.Use(apiAuth.RequireAPIKey(""))
	}
	api.HandleFunc("/query", h.handleQuery).Methods("POST")
	api.HandleFunc("/query/sync", h.handleQuerySync).Methods("POST")

	// 配额和引擎
	api.HandleFunc("/quota", h.handleQuota).Methods("GET")
	api.HandleFunc("/quota/{engine}", h.handleQuotaEngine).Methods("GET")
	api.HandleFunc("/engines", h.handleEngines).Methods("GET")
	api.HandleFunc("/health", h.handleHealth).Methods("GET")

	// ICP 备案查询
	api.HandleFunc("/icp/query", h.handleICPQuery).Methods("POST")

	// ProjectDiscovery 工具
	api.HandleFunc("/pdtools/subfinder", h.handleSubfinder).Methods("POST")
	api.HandleFunc("/pdtools/naabu", h.handleNaabu).Methods("POST")
	api.HandleFunc("/pdtools/httpx", h.handleHttpx).Methods("POST")
	api.HandleFunc("/pdtools/nuclei", h.handleNuclei).Methods("POST")
	api.HandleFunc("/pdtools/workflow", h.handleWorkflow).Methods("POST")
	api.HandleFunc("/pdtools/tools", h.handleListTools).Methods("GET")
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

	if len(req.Queries) == 0 {
		if req.Query == "" {
			h.writeError(w, http.StatusBadRequest, "missing_query", "either 'query' or 'queries' must be provided", nil)
			return
		}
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
		h.writeError(w, http.StatusInternalServerError, "query_failed", "query execution failed", nil)
		return
	}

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
			Banner:      asset.BodySnippet,
			Source:      asset.Source,
			CountryCode: asset.CountryCode,
			Region:      asset.Region,
			City:        asset.City,
			Extra:       asset.Extra,
		}
	}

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
			Engine:          q.Engine,
			HasAPIKey:       q.HasAPIKey,
			APIKeyBalance:   q.APIKeyBalance,
			IsBrowserLogged: q.IsBrowserLogged,
			LastCheckTime:   q.LastCheckTime.Unix(),
			ExpiresAt:       q.ExpiresAt.Unix(),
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
		h.writeError(w, http.StatusNotFound, "engine_not_found", "engine "+engineName+" not found", nil)
		return
	}

	h.writeSuccess(w, QuotaResponse{
		Engine:          q.Engine,
		HasAPIKey:       q.HasAPIKey,
		APIKeyBalance:   q.APIKeyBalance,
		IsBrowserLogged: q.IsBrowserLogged,
		LastCheckTime:   q.LastCheckTime.Unix(),
		ExpiresAt:       q.ExpiresAt.Unix(),
	})
}

func (h *Handler) handleEngines(w http.ResponseWriter, r *http.Request) {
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

// handleICPQuery 处理 ICP 备案查询
func (h *Handler) handleICPQuery(w http.ResponseWriter, r *http.Request) {
	if h.icpClient == nil || !h.icpClient.IsEnabled() {
		h.writeError(w, http.StatusServiceUnavailable, "icp_disabled", "ICP query is not configured", nil)
		return
	}

	var req struct {
		Domain string `json:"domain"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}

	if req.Domain == "" {
		h.writeError(w, http.StatusBadRequest, "missing_domain", "domain is required", nil)
		return
	}

	if err := icp.ValidateDomain(req.Domain); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_domain", err.Error(), nil)
		return
	}

	ctx := r.Context()
	result, err := h.icpClient.Query(ctx, req.Domain)
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "icp_query_failed", "ICP query failed", nil)
		return
	}

	h.writeSuccess(w, result)
}

// handleSubfinder 处理子域名发现请求
func (h *Handler) handleSubfinder(w http.ResponseWriter, r *http.Request) {
	if h.pdTools == nil || !h.pdTools.IsToolAvailable(pdtools.ToolSubfinder) {
		h.writeError(w, http.StatusServiceUnavailable, "tool_unavailable", "subfinder is not available", nil)
		return
	}

	var req struct {
		Domain     string   `json:"domain"`
		Recursive  bool     `json:"recursive"`
		AllSources bool     `json:"all_sources"`
		Sources    []string `json:"sources"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}

	if req.Domain == "" {
		h.writeError(w, http.StatusBadRequest, "missing_domain", "domain is required", nil)
		return
	}

	ctx := r.Context()
	result, err := h.pdTools.RunSubfinder(ctx, req.Domain, pdtools.SubfinderOptions{
		Recursive:  req.Recursive,
		AllSources: req.AllSources,
		Sources:    req.Sources,
	})
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "subfinder_failed", "subfinder execution failed", nil)
		return
	}

	h.writeSuccess(w, result)
}

// handleNaabu 处理端口扫描请求
func (h *Handler) handleNaabu(w http.ResponseWriter, r *http.Request) {
	if h.pdTools == nil || !h.pdTools.IsToolAvailable(pdtools.ToolNaabu) {
		h.writeError(w, http.StatusServiceUnavailable, "tool_unavailable", "naabu is not available", nil)
		return
	}

	var req struct {
		Target    string `json:"target"`
		Ports     string `json:"ports"`
		TopPorts  int    `json:"top_ports"`
		Rate      int    `json:"rate"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}

	if req.Target == "" {
		h.writeError(w, http.StatusBadRequest, "missing_target", "target is required", nil)
		return
	}

	ctx := r.Context()
	result, err := h.pdTools.RunNaabu(ctx, req.Target, pdtools.NaabuOptions{
		Ports:    req.Ports,
		TopPorts: req.TopPorts,
		Rate:     req.Rate,
	})
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "naabu_failed", "naabu execution failed", nil)
		return
	}

	h.writeSuccess(w, result)
}

// handleHttpx 处理 HTTP 探测请求
func (h *Handler) handleHttpx(w http.ResponseWriter, r *http.Request) {
	if h.pdTools == nil || !h.pdTools.IsToolAvailable(pdtools.ToolHttpx) {
		h.writeError(w, http.StatusServiceUnavailable, "tool_unavailable", "httpx is not available", nil)
		return
	}

	var req struct {
		Targets        []string `json:"targets"`
		Title          bool     `json:"title"`
		StatusCode     bool     `json:"status_code"`
		TechDetect     bool     `json:"tech_detect"`
		FollowRedirect bool     `json:"follow_redirect"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}

	if len(req.Targets) == 0 {
		h.writeError(w, http.StatusBadRequest, "missing_targets", "targets is required", nil)
		return
	}

	ctx := r.Context()
	result, err := h.pdTools.RunHttpx(ctx, req.Targets, pdtools.HttpxOptions{
		Title:          req.Title,
		StatusCode:     req.StatusCode,
		TechDetect:     req.TechDetect,
		FollowRedirect: req.FollowRedirect,
	})
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "httpx_failed", "httpx execution failed", nil)
		return
	}

	h.writeSuccess(w, result)
}

// handleNuclei 处理漏洞扫描请求
func (h *Handler) handleNuclei(w http.ResponseWriter, r *http.Request) {
	if h.pdTools == nil || !h.pdTools.IsToolAvailable(pdtools.ToolNuclei) {
		h.writeError(w, http.StatusServiceUnavailable, "tool_unavailable", "nuclei is not available", nil)
		return
	}

	var req struct {
		Targets       []string `json:"targets"`
		TemplatesPath string   `json:"templates_path"`
		Severity      string   `json:"severity"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}

	if len(req.Targets) == 0 {
		h.writeError(w, http.StatusBadRequest, "missing_targets", "targets is required", nil)
		return
	}

	ctx := r.Context()
	extraArgs := []string{}
	if req.Severity != "" {
		extraArgs = append(extraArgs, "-severity", req.Severity)
	}

	result, err := h.pdTools.RunNuclei(ctx, req.Targets, req.TemplatesPath, extraArgs)
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "nuclei_failed", "nuclei execution failed", nil)
		return
	}

	h.writeSuccess(w, result)
}

// handleWorkflow 处理工作流请求
func (h *Handler) handleWorkflow(w http.ResponseWriter, r *http.Request) {
	if h.pdTools == nil {
		h.writeError(w, http.StatusServiceUnavailable, "tools_unavailable", "PD tools not configured", nil)
		return
	}

	var req pdtools.WorkflowRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}

	if req.Target == "" {
		h.writeError(w, http.StatusBadRequest, "missing_target", "target is required", nil)
		return
	}

	ctx := r.Context()
	result, err := h.pdTools.RunWorkflow(ctx, req)
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "workflow_failed", "workflow execution failed", nil)
		return
	}

	h.writeSuccess(w, result)
}

// handleListTools 处理列出可用工具请求
func (h *Handler) handleListTools(w http.ResponseWriter, r *http.Request) {
	if h.pdTools == nil {
		h.writeSuccess(w, map[string]interface{}{
			"tools": []string{},
		})
		return
	}

	tools := h.pdTools.GetAvailableTools()
	toolNames := make([]string, len(tools))
	for i, t := range tools {
		toolNames[i] = string(t)
	}

	h.writeSuccess(w, map[string]interface{}{
		"tools": toolNames,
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
