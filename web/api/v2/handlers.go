package v2

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
	"github.com/ElaineRosa6/unimap-v2/internal/reachability"
	"github.com/ElaineRosa6/unimap-v2/internal/runtime"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/verifier"
	"github.com/gorilla/mux"
)

const maxVerifyAssets = 1000

type assetVerifier interface {
	VerifyBatch(context.Context, []*model.Asset) []*model.Asset
}

type credentialManager interface {
	SetAPIKey(context.Context, string, string, string) error
}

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
	fengniaoClient *fengniao.Client
	reachProber    *reachability.Prober
	apiAuth        *auth.AuthMiddleware
	registry       *engine.EngineRegistry
	verifier       assetVerifier
	credentials    credentialManager
	asyncQueries   *service.AsyncQueryManager
}

func NewHandler(v2QueryService *service.V2QueryService, serverInfo ServerInfo) *Handler {
	return &Handler{
		v2QueryService: v2QueryService,
		serverInfo:     serverInfo,
		verifier:       verifier.NewPortVerifier(),
		reachProber:    reachability.NewProber(),
		asyncQueries:   service.NewAsyncQueryManager(v2QueryService),
	}
}

// SetVerifier overrides the asset verifier, primarily for custom deployments and tests.
func (h *Handler) SetVerifier(v assetVerifier) {
	h.verifier = v
}

// SetCredentialManager attaches encrypted credential persistence and adapter hot updates.
func (h *Handler) SetCredentialManager(manager credentialManager) {
	h.credentials = manager
}

// SetRegistry 设置引擎注册表
func (h *Handler) SetRegistry(registry *engine.EngineRegistry) {
	h.registry = registry
}

// SetPDTools 设置 ProjectDiscovery 工具管理器
func (h *Handler) SetPDTools(mgr *pdtools.Manager) {
	h.pdTools = mgr
}

// SetICPClient 设置 ICP 查询客户端
func (h *Handler) SetICPClient(client *icp.Client) {
	h.icpClient = client
}

// SetFengniaoClient 设置企业查询（风鸟上游）客户端。
func (h *Handler) SetFengniaoClient(client *fengniao.Client) {
	h.fengniaoClient = client
}

// SetReachabilityProber 替换可达性探测器，主要给测试注入假传输层用。
func (h *Handler) SetReachabilityProber(prober *reachability.Prober) {
	if prober != nil {
		h.reachProber = prober
	}
}

func (h *Handler) RegisterRoutes(r *mux.Router, apiAuth *auth.AuthMiddleware) {
	h.apiAuth = apiAuth
	api := r.PathPrefix("/api/v2").Subrouter()

	readAPI := api
	executeAPI := api
	writeAPI := api
	if apiAuth != nil {
		readAPI = api.PathPrefix("").Subrouter()
		readAPI.Use(apiAuth.RequireAPIKey(string(auth.PermissionAPIRead)))
		executeAPI = api.PathPrefix("").Subrouter()
		executeAPI.Use(apiAuth.RequireAPIKey(string(auth.PermissionAPIExecute)))
		writeAPI = api.PathPrefix("").Subrouter()
		writeAPI.Use(apiAuth.RequireAPIKey(string(auth.PermissionAPIWrite)))
	}

	// 查询相关
	executeAPI.HandleFunc("/query", h.handleQuery).Methods("POST")
	executeAPI.HandleFunc("/query/sync", h.handleQuerySync).Methods("POST")
	executeAPI.HandleFunc("/search", h.handleSearch).Methods("POST")
	executeAPI.HandleFunc("/query/async", h.handleAsyncQuery).Methods("POST")
	executeAPI.HandleFunc("/query/tasks/{id}", h.handleQueryTask).Methods("GET", "DELETE")

	// 配额和引擎
	readAPI.HandleFunc("/quota", h.handleQuota).Methods("GET")
	readAPI.HandleFunc("/quota/{engine}", h.handleQuotaEngine).Methods("GET")
	readAPI.HandleFunc("/engines", h.handleEngines).Methods("GET")
	readAPI.HandleFunc("/capabilities", h.handleCapabilities).Methods("GET")
	readAPI.HandleFunc("/capabilities/{engine}", h.handleCapabilitiesEngine).Methods("GET")
	readAPI.HandleFunc("/health", h.handleHealth).Methods("GET")
	readAPI.HandleFunc("/route/preview", h.handleRoutePreview).Methods("GET", "POST")

	// 资产验证
	executeAPI.HandleFunc("/verify", h.handleVerify).Methods("POST")

	// 认证管理
	readAPI.HandleFunc("/auth/status", h.handleAuthStatus).Methods("GET")
	writeAPI.HandleFunc("/auth/{engine}/apikey", h.handleSetAPIKey).Methods("POST")

	// ICP 备案查询
	executeAPI.HandleFunc("/icp/query", h.handleICPQuery).Methods("POST")

	// 企业工商与风险查询（风鸟上游）
	executeAPI.HandleFunc("/company/query", h.handleCompanyQuery).Methods("POST")

	// 域名可达性验证（参考包 Mode 9.3–9.5）：不需要凭据，也不查任何引擎
	executeAPI.HandleFunc("/reachability/check", h.handleReachabilityCheck).Methods("POST")

	// ProjectDiscovery 工具
	executeAPI.HandleFunc("/pdtools/subfinder", h.handleSubfinder).Methods("POST")
	executeAPI.HandleFunc("/pdtools/naabu", h.handleNaabu).Methods("POST")
	executeAPI.HandleFunc("/pdtools/httpx", h.handleHttpx).Methods("POST")
	executeAPI.HandleFunc("/pdtools/nuclei", h.handleNuclei).Methods("POST")
	executeAPI.HandleFunc("/pdtools/workflow", h.handleWorkflow).Methods("POST")
	readAPI.HandleFunc("/pdtools/tools", h.handleListTools).Methods("GET")
}

func (h *Handler) handleQuery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query     string            `json:"query"`
		Queries   map[string]string `json:"queries,omitempty"`
		Engines   []string          `json:"engines,omitempty"`
		PageSize  int               `json:"page_size,omitempty"`
		MaxAssets int               `json:"max_assets,omitempty"`
		Page      int               `json:"page,omitempty"`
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
	response, err := h.v2QueryService.Execute(ctx, service.QueryRequest{
		Queries:   req.Queries,
		PageSize:  req.PageSize,
		MaxAssets: req.MaxAssets,
		Page:      req.Page,
		Mode:      executor.ModePassive,
	})
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "query_failed", "query execution failed", nil)
		return
	}

	assets := make([]AssetResponse, len(response.ProcessedAssets))
	for i, processed := range response.ProcessedAssets {
		asset := processed.UnifiedAsset
		assets[i] = AssetResponse{
			IP:           asset.IP,
			Port:         asset.Port,
			Protocol:     asset.Protocol,
			URL:          asset.URL,
			Host:         asset.Host,
			Title:        asset.Title,
			Server:       asset.Server,
			Banner:       asset.BodySnippet,
			Source:       asset.Source,
			CountryCode:  asset.CountryCode,
			Region:       asset.Region,
			City:         asset.City,
			Extra:        asset.Extra,
			Reliability:  processed.Reliability.String(),
			SourceCount:  processed.SourceCount,
			Sources:      processed.Sources,
			Hosts:        processed.Hosts,
			Verified:     processed.Verified,
			Verification: processed.Verification,
			Annotations:  processed.Annotations,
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
		SourceStats: response.DetailedEngineStats,
		Outcome:     string(response.Outcome),
		Errors:      response.Errors,
	}

	h.writeSuccess(w, v2Response)
}

func (h *Handler) handleQuerySync(w http.ResponseWriter, r *http.Request) {
	h.handleQuery(w, r)
}

func (h *Handler) handleRoutePreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query       string            `json:"query"`
		Queries     map[string]string `json:"queries"`
		Engines     []string          `json:"engines"`
		Mode        string            `json:"mode"`
		PageSize    int               `json:"page_size"`
		MaxAssets   int               `json:"max_assets"`
		Page        int               `json:"page"`
		VerifyAlive bool              `json:"verify_alive"`
	}
	if r.Method == http.MethodPost {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
			return
		}
	} else {
		req.Query = r.URL.Query().Get("query")
		req.Mode = r.URL.Query().Get("mode")
		if raw := r.URL.Query().Get("engines"); raw != "" {
			req.Engines = strings.Split(raw, ",")
		}
	}
	if len(req.Queries) == 0 && req.Query != "" {
		req.Queries = make(map[string]string, len(req.Engines))
		for _, name := range req.Engines {
			name = strings.TrimSpace(name)
			if name != "" {
				req.Queries[name] = req.Query
			}
		}
	}
	if len(req.Queries) == 0 {
		h.writeError(w, http.StatusBadRequest, "missing_queries", "queries must be provided", nil)
		return
	}
	plan := h.v2QueryService.Preview(service.QueryRequest{
		Queries: req.Queries, Mode: executor.QueryMode(req.Mode), PageSize: req.PageSize,
		MaxAssets: req.MaxAssets, Page: req.Page, VerifyAlive: req.VerifyAlive,
	})
	h.writeSuccess(w, plan)
}

func (h *Handler) handleAsyncQuery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query          string            `json:"query"`
		Queries        map[string]string `json:"queries"`
		Engines        []string          `json:"engines"`
		Mode           string            `json:"mode"`
		PageSize       int               `json:"page_size"`
		MaxAssets      int               `json:"max_assets"`
		VerifyAlive    bool              `json:"verify_alive"`
		MinReliability int               `json:"min_reliability"`
		TimeoutSeconds int               `json:"timeout_seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}
	if len(req.Queries) == 0 && req.Query != "" {
		req.Queries = make(map[string]string, len(req.Engines))
		for _, name := range req.Engines {
			name = strings.TrimSpace(name)
			if name != "" {
				req.Queries[name] = req.Query
			}
		}
	}
	task, err := h.asyncQueries.Start(service.QueryRequest{
		Queries: req.Queries, Mode: executor.QueryMode(req.Mode), PageSize: req.PageSize,
		MaxAssets: req.MaxAssets, VerifyAlive: req.VerifyAlive,
		MinReliability: processor.ReliabilityLevel(req.MinReliability),
	}, time.Duration(req.TimeoutSeconds)*time.Second)
	if err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), nil)
		return
	}
	w.Header().Set("Location", "/api/v2/query/tasks/"+task.ID)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(NewSuccessResponse(task))
}

func (h *Handler) handleQueryTask(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	var task *service.QueryTask
	var ok bool
	if r.Method == http.MethodDelete {
		task, ok = h.asyncQueries.Cancel(id)
	} else {
		task, ok = h.asyncQueries.Get(id)
	}
	if !ok {
		h.writeError(w, http.StatusNotFound, "task_not_found", "query task not found", nil)
		return
	}
	h.writeSuccess(w, task)
}

func (h *Handler) handleQuota(w http.ResponseWriter, r *http.Request) {
	quotaStatus := h.v2QueryService.GetQuotaStatus(r.Context())
	engines := h.v2QueryService.GetAvailableEngines()
	quotas := make([]QuotaResponse, 0, len(engines))
	for _, engineName := range engines {
		q, ok := quotaStatus[engineName]
		if !ok || q == nil {
			continue
		}
		quotas = append(quotas, QuotaResponse{
			Engine:        q.Engine,
			HasAPIKey:     q.HasAPIKey,
			APIKeyBalance: q.APIKeyBalance,
			BalanceKnown:  q.BalanceKnown,
			LastCheckTime: q.LastCheckTime.Unix(),
			ExpiresAt:     q.ExpiresAt.Unix(),
			Error:         q.Error,
		})
	}

	h.writeSuccess(w, map[string]interface{}{
		"quotas": quotas,
		"total":  len(quotas),
	})
}

func (h *Handler) handleQuotaEngine(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	engineName := strings.ToLower(vars["engine"])

	q, err := h.v2QueryService.GetQuotaStatusFor(r.Context(), engineName)
	if errors.Is(err, engine.ErrAdapterNotFound) {
		h.writeError(w, http.StatusNotFound, "engine_not_found", "engine "+engineName+" not found", nil)
		return
	}
	if err != nil {
		h.writeError(w, http.StatusBadGateway, "quota_query_failed", "quota query for engine "+engineName+" failed", nil)
		return
	}

	h.writeSuccess(w, QuotaResponse{
		Engine:        q.Engine,
		HasAPIKey:     q.HasAPIKey,
		APIKeyBalance: q.APIKeyBalance,
		BalanceKnown:  q.BalanceKnown,
		LastCheckTime: q.LastCheckTime.Unix(),
		ExpiresAt:     q.ExpiresAt.Unix(),
	})
}

func (h *Handler) handleEngines(w http.ResponseWriter, r *http.Request) {
	engines := h.v2QueryService.GetAvailableEngines()
	h.writeSuccess(w, map[string]interface{}{
		"engines": engines,
	})
}

func (h *Handler) handleHealth(w http.ResponseWriter, r *http.Request) {
	components := runtime.Components(h.icpClient, h.fengniaoClient, h.pdTools)
	usable := make(map[string]bool, len(components))
	for name, component := range components {
		usable[name] = component.Usable()
	}

	h.writeSuccess(w, HealthResponse{
		Status:     "healthy",
		Version:    h.serverInfo.GetVersion(),
		Uptime:     int64(h.serverInfo.GetUptime().Seconds()),
		Components: usable,
		Details:    map[string]interface{}{"components": components},
	})
}

// handleICPQuery 处理 ICP 备案查询。关键词可以是域名、单位名称或备案号，
// 与 query_icp 技能走同一个客户端，因此两条路径的返回结构一致。
func (h *Handler) handleICPQuery(w http.ResponseWriter, r *http.Request) {
	if h.icpClient == nil || !h.icpClient.IsEnabled() {
		h.writeError(w, http.StatusServiceUnavailable, "icp_disabled", "ICP query is not configured", nil)
		return
	}

	var req struct {
		Search   string   `json:"search"`
		Domain   string   `json:"domain"` // 旧字段名，等同 search
		Types    []string `json:"types"`
		Page     int      `json:"page"`
		PageSize int      `json:"page_size"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}

	search := strings.TrimSpace(req.Search)
	if search == "" {
		search = strings.TrimSpace(req.Domain)
	}
	if search == "" {
		h.writeError(w, http.StatusBadRequest, "missing_search", "search is required: a domain, company name or filing licence number", nil)
		return
	}

	result, err := h.icpClient.Search(r.Context(), search, req.Types, req.Page, req.PageSize)
	if err != nil {
		var invalid *icp.InvalidInputError
		if errors.As(err, &invalid) {
			h.writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), nil)
			return
		}
		// 上游不可用（未启动、验证码拦住、超时）都在这里，原样带上原因，
		// 否则调用方只能看到"查询失败"四个字。
		h.writeError(w, http.StatusBadGateway, "icp_query_failed", err.Error(), nil)
		return
	}

	h.writeSuccess(w, result)
}

// handleCompanyQuery 处理企业工商与风险维度查询，与 query_company 技能走同一个
// 客户端，两条路径的返回结构一致。ambiguous 和 no_match 是成功返回：它们要求
// 调用方选主体，不是服务端故障。
func (h *Handler) handleCompanyQuery(w http.ResponseWriter, r *http.Request) {
	if h.fengniaoClient == nil || !h.fengniaoClient.IsEnabled() {
		h.writeError(w, http.StatusServiceUnavailable, "company_query_disabled", "company query is not configured", nil)
		return
	}

	var req struct {
		Company   string `json:"company"`
		EntID     string `json:"entid"`
		Dimension string `json:"dimension"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}

	dimension, err := fengniao.ParseDimension(req.Dimension)
	if strings.TrimSpace(req.Company) == "" && strings.TrimSpace(req.EntID) == "" {
		h.writeError(w, http.StatusBadRequest, "missing_company", "company is required: a Chinese company name, or an entid returned by an earlier call", nil)
		return
	}

	// dimension 也可以写成尽调方案（due_diligence / 尽调）：那是一次查多个维度，
	// 与技能走同一条路径。
	profile, isProfile := fengniao.ParseProfile(req.Dimension)
	if !isProfile && err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), nil)
		return
	}

	var result *fengniao.QueryResult
	var queryErr error
	if isProfile {
		result, queryErr = h.fengniaoClient.QueryProfile(r.Context(), fengniao.ProfileRequest{
			Keyword: req.Company, EntID: req.EntID, Profile: profile,
		})
	} else {
		result, queryErr = h.fengniaoClient.Query(r.Context(), fengniao.QueryRequest{
			Keyword: req.Company, EntID: req.EntID, Dimension: dimension,
		})
	}
	err = queryErr
	if err != nil {
		var invalid *fengniao.InvalidInputError
		if errors.As(err, &invalid) {
			h.writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), nil)
			return
		}
		// 凭据被拒、额度用尽、上游故障都在这里，原样带上原因和判定，否则调用方
		// 只能看到"查询失败"四个字，也无法区分该改配置还是该等上游。
		h.writeError(w, http.StatusBadGateway, "company_query_failed", err.Error(), map[string]interface{}{
			"outcome": string(fengniao.OutcomeOf(err)),
		})
		return
	}

	h.writeSuccess(w, result)
}

// handleReachabilityCheck 处理域名可达性验证（参考包 Mode 9.3–9.5）：DNS 解析、
// HTTP(S) 可达、页面类型和重点标签。它和 check_reachability 技能共用同一个探测器
// 与汇总函数，两条路径的响应结构因此一致。这里不发引擎查询、不用任何凭据。
func (h *Handler) handleReachabilityCheck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Domains []string `json:"domains"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}

	domains := make([]string, 0, len(req.Domains))
	for _, domain := range req.Domains {
		if trimmed := strings.TrimSpace(domain); trimmed != "" {
			domains = append(domains, trimmed)
		}
	}
	if len(domains) == 0 {
		h.writeError(w, http.StatusBadRequest, "missing_domains", "domains is required: a non-empty list of domains or URLs", nil)
		return
	}
	if len(domains) > reachability.MaxDomains {
		h.writeError(w, http.StatusBadRequest, "too_many_domains", reachability.TooManyDomainsMessage(), nil)
		return
	}

	prober := h.reachProber
	if prober == nil {
		prober = reachability.NewProber()
	}
	h.writeSuccess(w, reachability.BuildReport(prober.CheckAll(r.Context(), domains)))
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
		Target   string `json:"target"`
		Ports    string `json:"ports"`
		TopPorts int    `json:"top_ports"`
		Rate     int    `json:"rate"`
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

// handleSearch 使用 Executor 执行查询（带可靠性评分）
func (h *Handler) handleSearch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Queries        []SearchQueryRequest `json:"queries"`
		Mode           string               `json:"mode,omitempty"`
		PageSize       int                  `json:"page_size,omitempty"`
		MaxAssets      int                  `json:"max_assets,omitempty"`
		Page           int                  `json:"page,omitempty"`
		VerifyAlive    bool                 `json:"verify_alive,omitempty"`
		MinReliability int                  `json:"min_reliability,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}

	if len(req.Queries) == 0 {
		h.writeError(w, http.StatusBadRequest, "missing_queries", "queries must be provided", nil)
		return
	}

	queries := make(map[string]string, len(req.Queries))
	for _, q := range req.Queries {
		queries[q.Engine] = q.Query
	}

	// Set mode
	mode := executor.QueryMode(req.Mode)
	if mode == "" {
		mode = executor.ModePassive
	}

	// Set min reliability
	minReliability := processor.ReliabilityLevel(req.MinReliability)

	// Execute
	execReq := service.QueryRequest{
		Queries:        queries,
		Mode:           mode,
		PageSize:       req.PageSize,
		MaxAssets:      req.MaxAssets,
		Page:           req.Page,
		VerifyAlive:    req.VerifyAlive,
		MinReliability: minReliability,
	}

	ctx := r.Context()
	resp, err := h.v2QueryService.Execute(ctx, execReq)
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "search_failed", "search execution failed", nil)
		return
	}

	// Convert to response
	assets := make([]ProcessedAssetResponse, len(resp.ProcessedAssets))
	for i, a := range resp.ProcessedAssets {
		assets[i] = ProcessedAssetResponse{
			IP:           a.IP,
			Port:         a.Port,
			Protocol:     a.Protocol,
			URL:          a.URL,
			Host:         a.Host,
			Title:        a.Title,
			Server:       a.Server,
			Banner:       a.BodySnippet,
			Source:       a.Source,
			Sources:      a.Sources,
			Hosts:        a.Hosts,
			CountryCode:  a.CountryCode,
			Region:       a.Region,
			City:         a.City,
			Reliability:  a.Reliability.String(),
			SourceCount:  a.SourceCount,
			Verified:     a.Verified,
			Verification: a.Verification,
			Annotations:  a.Annotations,
			Extra:        a.Extra,
		}
	}

	h.writeSuccess(w, SearchResponse{
		Assets:            assets,
		KeywordConfidence: resp.KeywordConfidence,
		Stats:             resp.Stats,
		EngineStats:       resp.DetailedEngineStats,
		Outcome:           string(resp.Outcome),
		Errors:            resp.Errors,
	})
}

// handleCapabilities 返回所有引擎的能力
func (h *Handler) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	if h.registry == nil {
		h.writeError(w, http.StatusServiceUnavailable, "registry_not_available", "engine registry is not configured", nil)
		return
	}

	capabilities := h.registry.GetCapabilities()
	engines := make([]EngineCapabilityResponse, 0, len(capabilities))
	for name, cap := range capabilities {
		engines = append(engines, EngineCapabilityResponse{
			Name:            name,
			PrecisionTiers:  cap.PrecisionTiers,
			QuerySyntax:     cap.QuerySyntax,
			SupportedFields: cap.SupportedFields,
			Strengths:       cap.Strengths,
			RateLimit:       cap.RateLimit,
			CostModel:       cap.CostModel,
		})
	}

	h.writeSuccess(w, map[string]interface{}{
		"engines": engines,
		"total":   len(engines),
	})
}

// handleCapabilitiesEngine 返回特定引擎的能力
func (h *Handler) handleCapabilitiesEngine(w http.ResponseWriter, r *http.Request) {
	if h.registry == nil {
		h.writeError(w, http.StatusServiceUnavailable, "registry_not_available", "engine registry is not configured", nil)
		return
	}

	vars := mux.Vars(r)
	engineName := strings.ToLower(vars["engine"])

	capabilities := h.registry.GetCapabilities()
	cap, exists := capabilities[engineName]
	if !exists {
		h.writeError(w, http.StatusNotFound, "engine_not_found", "engine "+engineName+" not found", nil)
		return
	}

	h.writeSuccess(w, EngineCapabilityResponse{
		Name:            engineName,
		PrecisionTiers:  cap.PrecisionTiers,
		QuerySyntax:     cap.QuerySyntax,
		SupportedFields: cap.SupportedFields,
		Strengths:       cap.Strengths,
		RateLimit:       cap.RateLimit,
		CostModel:       cap.CostModel,
	})
}

// handleVerify 验证资产存活状态
func (h *Handler) handleVerify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Assets []VerifyAssetRequest `json:"assets"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}

	if len(req.Assets) == 0 {
		h.writeError(w, http.StatusBadRequest, "missing_assets", "assets must be provided", nil)
		return
	}
	if len(req.Assets) > maxVerifyAssets {
		h.writeError(w, http.StatusBadRequest, "too_many_assets", "at most 1000 assets can be verified per request", nil)
		return
	}
	if h.verifier == nil {
		h.writeError(w, http.StatusServiceUnavailable, "verifier_not_available", "asset verifier is not configured", nil)
		return
	}

	assets := make([]*model.Asset, len(req.Assets))
	for i, a := range req.Assets {
		if net.ParseIP(a.IP) == nil || a.Port < 1 || a.Port > 65535 {
			h.writeError(w, http.StatusBadRequest, "invalid_asset", "each asset must contain a valid IP address and port (1-65535)", map[string]interface{}{"index": i})
			return
		}
		assets[i] = &model.Asset{IP: a.IP, Port: a.Port}
	}

	verifiedAssets := h.verifier.VerifyBatch(r.Context(), assets)
	results := make([]VerifyResultResponse, 0, len(verifiedAssets))
	for _, asset := range verifiedAssets {
		if asset == nil || asset.Verification == nil {
			continue
		}
		verification := asset.Verification
		results = append(results, VerifyResultResponse{
			IP:             asset.IP,
			Port:           asset.Port,
			Verified:       verification.Status == string(verifier.StatusOpen),
			Status:         verification.Status,
			Confidence:     verification.Confidence,
			ResponseTimeMs: verification.ResponseTimeMs,
			Service:        verification.Service,
			Version:        verification.Version,
			VerifiedAt:     verification.VerifiedAt,
		})
	}

	h.writeSuccess(w, map[string]interface{}{
		"results": results,
		"total":   len(results),
	})
}

// handleAuthStatus 返回所有引擎的认证状态
func (h *Handler) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	if h.registry == nil {
		h.writeError(w, http.StatusServiceUnavailable, "registry_not_available", "engine registry is not configured", nil)
		return
	}

	statuses := make([]AuthStatusResponse, 0)
	for _, name := range h.registry.ListAdapters() {
		adapter, err := h.registry.GetAdapter(name)
		if err != nil {
			continue
		}
		statuses = append(statuses, AuthStatusResponse{
			Engine:        name,
			Authenticated: adapter.IsAuthenticated(),
		})
	}

	h.writeSuccess(w, map[string]interface{}{
		"statuses": statuses,
		"total":    len(statuses),
	})
}

// handleSetAPIKey 为引擎设置 API Key
func (h *Handler) handleSetAPIKey(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	engineName := strings.ToLower(vars["engine"])

	var req struct {
		APIKey string `json:"api_key"`
		Email  string `json:"email,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}

	if req.APIKey == "" {
		h.writeError(w, http.StatusBadRequest, "missing_api_key", "api_key is required", nil)
		return
	}

	// Validate engine exists
	if h.registry == nil || !h.registry.HasAdapter(engineName) {
		h.writeError(w, http.StatusNotFound, "engine_not_found", "engine "+engineName+" not found", nil)
		return
	}
	if h.credentials == nil {
		h.writeError(w, http.StatusServiceUnavailable, "credential_store_not_available", "credential store is not configured", nil)
		return
	}
	if err := h.credentials.SetAPIKey(r.Context(), engineName, req.APIKey, req.Email); err != nil {
		handleCredentialError(h, w, err)
		return
	}
	h.writeSuccess(w, map[string]interface{}{
		"engine":  engineName,
		"message": "API key encrypted and adapter updated",
	})
}

func handleCredentialError(h *Handler, w http.ResponseWriter, err error) {
	var badRequest interface{ BadRequest() bool }
	if errors.As(err, &badRequest) && badRequest.BadRequest() {
		h.writeError(w, http.StatusBadRequest, "credential_update_failed", err.Error(), nil)
		return
	}
	h.writeError(w, http.StatusInternalServerError, "credential_store_failed", "credential store update failed", nil)
}
