package v2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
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

const (
	maxVerifyAssets = 1000
	// maxNaabuRate 是允许调用方设置的最高发包速率（pps）。naabu 不设上限时
	// 一个请求就能把目标打瘫，也可能压垮本机带宽。
	maxNaabuRate           = 10000
	maxQueryEngines        = 20
	maxQueryLength         = 4096
	maxPageSize            = 1000
	maxAssetsLimit         = 10000
	maxAsyncTimeoutSeconds = 1800
)

// nucleiSeverities 是 nuclei -severity 接受的取值。
var nucleiSeverities = map[string]bool{
	"critical": true,
	"high":     true,
	"medium":   true,
	"low":      true,
	"info":     true,
	"unknown":  true,
}

// normalizeNucleiSeverity 校验并规范化 severity 列表（逗号分隔）。不接受
// 其他取值，避免把调用方输入原样拼进命令行。
func normalizeNucleiSeverity(raw string) (string, error) {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		value := strings.ToLower(strings.TrimSpace(part))
		if value == "" {
			continue
		}
		if !nucleiSeverities[value] {
			return "", fmt.Errorf("severity must be a comma-separated list of critical, high, medium, low, info, unknown")
		}
		out = append(out, value)
	}
	if len(out) == 0 {
		return "", fmt.Errorf("severity must not be empty")
	}
	return strings.Join(out, ","), nil
}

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

// SetVerifier 覆盖资产验证器，主要给测试与自定义部署注入。
func (h *Handler) SetVerifier(v assetVerifier) {
	h.verifier = v
}

// SetVerifierOptions 设置端口验证的探测参数，对应配置里的 verifier 段。
//
// 只在当前验证器还是内置的 PortVerifier 时生效：SetVerifier 换过一个实现之后，
// 不该把选项硬塞给一个不认识它们的对象。
func (h *Handler) SetVerifierOptions(opts verifier.Options) {
	if portVerifier, ok := h.verifier.(*verifier.PortVerifier); ok {
		portVerifier.Configure(opts)
	}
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

// SetAsyncQueryLimits 设置异步任务的容量与默认超时，对应
// system.async_query.max_tasks 与 timeout_seconds。<=0 的两项由任务管理器归一成
// 内置默认值，所以调用方可以直接把配置原样传进来。
func (h *Handler) SetAsyncQueryLimits(maxTasks int, timeout time.Duration) {
	h.asyncQueries.SetMaxTasks(maxTasks)
	h.asyncQueries.SetDefaultTimeout(timeout)
}

func (h *Handler) RegisterRoutes(r *mux.Router, apiAuth *auth.AuthMiddleware) {
	h.apiAuth = apiAuth
	api := r.PathPrefix("/api/v2").Subrouter()

	readAPI := api
	executeAPI := api
	writeAPI := api
	// scanAPI 是"会向目标发主动流量"的那一档，单独一把锁：
	// 拿着 api:execute 的 key 不能替你去打 nuclei。
	scanAPI := api
	if apiAuth != nil {
		readAPI = api.PathPrefix("").Subrouter()
		readAPI.Use(apiAuth.RequireAPIKey(string(auth.PermissionAPIRead)))
		executeAPI = api.PathPrefix("").Subrouter()
		executeAPI.Use(apiAuth.RequireAPIKey(string(auth.PermissionAPIExecute)))
		writeAPI = api.PathPrefix("").Subrouter()
		writeAPI.Use(apiAuth.RequireAPIKey(string(auth.PermissionAPIWrite)))
		scanAPI = api.PathPrefix("").Subrouter()
		scanAPI.Use(apiAuth.RequireAPIKey(string(auth.PermissionAPIScan)))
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
	// 端口验证会向目标发 TCP 探测，属于主动流量，和 pdtools 同一档。
	scanAPI.HandleFunc("/verify", h.handleVerify).Methods("POST")

	// 认证管理
	readAPI.HandleFunc("/auth/status", h.handleAuthStatus).Methods("GET")
	writeAPI.HandleFunc("/auth/{engine}/apikey", h.handleSetAPIKey).Methods("POST")

	// ICP 备案查询
	executeAPI.HandleFunc("/icp/query", h.handleICPQuery).Methods("POST")

	// 企业工商与风险查询（风鸟上游）
	executeAPI.HandleFunc("/company/query", h.handleCompanyQuery).Methods("POST")

	// 域名可达性验证（参考包 Mode 9.3–9.5）：不需要凭据，也不查任何引擎
	// 但它会向目标发真实 HTTP 请求，同样归到 api:scan。
	scanAPI.HandleFunc("/reachability/check", h.handleReachabilityCheck).Methods("POST")

	// ProjectDiscovery 工具
	scanAPI.HandleFunc("/pdtools/subfinder", h.handleSubfinder).Methods("POST")
	scanAPI.HandleFunc("/pdtools/naabu", h.handleNaabu).Methods("POST")
	scanAPI.HandleFunc("/pdtools/httpx", h.handleHttpx).Methods("POST")
	scanAPI.HandleFunc("/pdtools/nuclei", h.handleNuclei).Methods("POST")
	scanAPI.HandleFunc("/pdtools/workflow", h.handleWorkflow).Methods("POST")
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
	if !h.validateQueryBounds(w, req.Queries, req.PageSize, req.MaxAssets) {
		return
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
	req.Queries = expandSingleQuery(req.Queries, req.Query, req.Engines)
	if len(req.Queries) == 0 {
		h.writeError(w, http.StatusBadRequest, "missing_queries", "queries must be provided", nil)
		return
	}
	if !h.validateQueryBounds(w, req.Queries, req.PageSize, req.MaxAssets) {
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
	req.Queries = expandSingleQuery(req.Queries, req.Query, req.Engines)
	if !h.validateQueryBounds(w, req.Queries, req.PageSize, req.MaxAssets) {
		return
	}
	if req.TimeoutSeconds < 0 || req.TimeoutSeconds > maxAsyncTimeoutSeconds {
		h.writeError(w, http.StatusBadRequest, "invalid_timeout", fmt.Sprintf("timeout_seconds must be between 0 and %d", maxAsyncTimeoutSeconds), nil)
		return
	}
	if !h.authorizeScan(w, r, req.Mode, req.VerifyAlive) {
		return
	}
	task, err := h.asyncQueries.StartFor(service.QueryRequest{
		Queries: req.Queries, Mode: executor.QueryMode(req.Mode), PageSize: req.PageSize,
		MaxAssets: req.MaxAssets, VerifyAlive: req.VerifyAlive,
		MinReliability: processor.ReliabilityLevel(req.MinReliability),
	}, time.Duration(req.TimeoutSeconds)*time.Second, auth.GetAPIKeyID(r))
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
	// 先查归属再决定动作：DELETE 也要先过归属校验，否则别人能在 403 之前
	// 就把任务停掉。
	task, ok := h.asyncQueries.Get(id)
	if !ok {
		h.writeError(w, http.StatusNotFound, "task_not_found", "query task not found", nil)
		return
	}
	// 任务表是进程级共享的：同一个 key 之外的人不该看到或取消别人的任务。
	// 未鉴权部署里两边都是空串，按放行处理；admin 可以查看全部任务。
	if !canAccessTask(r, task) {
		h.writeError(w, http.StatusForbidden, "task_forbidden", "query task belongs to another API key", nil)
		return
	}
	if r.Method == http.MethodDelete {
		if task, ok = h.asyncQueries.Cancel(id); !ok {
			h.writeError(w, http.StatusNotFound, "task_not_found", "query task not found", nil)
			return
		}
	}
	h.writeSuccess(w, task)
}

// canAccessTask 判断当前请求是否有权读/取消这个任务。
func canAccessTask(r *http.Request, task *service.QueryTask) bool {
	if task == nil || task.OwnerID == "" {
		return true
	}
	requester := auth.GetAPIKeyID(r)
	if requester == "" {
		return false
	}
	if requester == task.OwnerID {
		return true
	}
	for _, permission := range auth.GetAPIKeyPermissions(r) {
		if permission == string(auth.PermissionAdmin) {
			return true
		}
	}
	return false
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
		quotas = append(quotas, toQuotaResponse(q))
	}

	h.writeSuccess(w, map[string]interface{}{
		"quotas": quotas,
		"total":  len(quotas),
	})
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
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

	h.writeSuccess(w, toQuotaResponse(q))
}

func toQuotaResponse(q *engine.QuotaStatus) QuotaResponse {
	return QuotaResponse{
		Engine:        q.Engine,
		HasAPIKey:     q.HasAPIKey,
		APIKeyBalance: q.APIKeyBalance,
		BalanceKnown:  q.BalanceKnown,
		LastCheckTime: unixOrZero(q.LastCheckTime),
		ExpiresAt:     unixOrZero(q.ExpiresAt),
		Error:         q.Error,
	}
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
	prober := h.reachProber
	if prober == nil {
		prober = reachability.NewProber()
	}
	// 先判空再取上限：之前这里先调 DomainLimit()，探测器没装配时会 panic。
	if len(domains) > prober.DomainLimit() {
		h.writeError(w, http.StatusBadRequest, "too_many_domains", reachability.TooManyDomainsMessage(prober.DomainLimit()), nil)
		return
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
		Scope      []string `json:"scope"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}
	if req.Domain == "" {
		h.writeError(w, http.StatusBadRequest, "missing_domain", "domain is required", nil)
		return
	}
	if !h.validateTargetsInScope(w, req.Scope, req.Domain) {
		return
	}

	ctx := r.Context()
	result, err := h.pdTools.RunSubfinder(ctx, req.Domain, pdtools.SubfinderOptions{
		Recursive:  req.Recursive,
		AllSources: req.AllSources,
		Sources:    req.Sources,
	})
	if err != nil {
		h.writePDToolsError(w, err, "subfinder_failed", "subfinder execution failed")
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
		Target   string   `json:"target"`
		Ports    string   `json:"ports"`
		TopPorts int      `json:"top_ports"`
		Rate     int      `json:"rate"`
		Scope    []string `json:"scope"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}
	if req.Target == "" {
		h.writeError(w, http.StatusBadRequest, "missing_target", "target is required", nil)
		return
	}
	if !h.validateTargetsInScope(w, req.Scope, req.Target) {
		return
	}
	// top_ports / rate 直接进 naabu 参数，不设上界就等于让调用方决定扫描器
	// 跑多狠。上界取 naabu 自身端口空间和 10000 pps。
	if req.TopPorts < 0 || req.TopPorts > 65535 {
		h.writeError(w, http.StatusBadRequest, "invalid_top_ports", "top_ports must be between 0 and 65535", nil)
		return
	}
	if req.Rate < 0 || req.Rate > maxNaabuRate {
		h.writeError(w, http.StatusBadRequest, "invalid_rate", "rate must be between 0 and 10000 packets per second", nil)
		return
	}

	ctx := r.Context()
	result, err := h.pdTools.RunNaabu(ctx, req.Target, pdtools.NaabuOptions{
		Ports:    req.Ports,
		TopPorts: req.TopPorts,
		Rate:     req.Rate,
	})
	if err != nil {
		h.writePDToolsError(w, err, "naabu_failed", "naabu execution failed")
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
		Scope          []string `json:"scope"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}
	if len(req.Targets) == 0 {
		h.writeError(w, http.StatusBadRequest, "missing_targets", "targets is required", nil)
		return
	}
	if !h.validateTargetsInScope(w, req.Scope, req.Targets...) {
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
		h.writePDToolsError(w, err, "httpx_failed", "httpx execution failed")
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
		Scope         []string `json:"scope"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}
	if len(req.Targets) == 0 {
		h.writeError(w, http.StatusBadRequest, "missing_targets", "targets is required", nil)
		return
	}
	if !h.validateTargetsInScope(w, req.Scope, req.Targets...) {
		return
	}

	ctx := r.Context()
	extraArgs := []string{}
	if req.Severity != "" {
		severity, err := normalizeNucleiSeverity(req.Severity)
		if err != nil {
			h.writeError(w, http.StatusBadRequest, "invalid_severity", err.Error(), nil)
			return
		}
		extraArgs = append(extraArgs, "-severity", severity)
	}

	result, err := h.pdTools.RunNuclei(ctx, req.Targets, req.TemplatesPath, extraArgs)
	if err != nil {
		h.writePDToolsError(w, err, "nuclei_failed", "nuclei execution failed")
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

	// scope 是包装层字段：WorkflowRequest 属于 pdtools 包，授权声明不该塞进
	// 它的结构里——那是这个 HTTP 面自己的要求。
	var body struct {
		pdtools.WorkflowRequest
		Scope []string `json:"scope"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}
	req := body.WorkflowRequest
	if req.Target == "" {
		h.writeError(w, http.StatusBadRequest, "missing_target", "target is required", nil)
		return
	}
	if !h.validateTargetsInScope(w, body.Scope, req.Target) {
		return
	}

	ctx := r.Context()
	result, err := h.pdTools.RunWorkflow(ctx, req)
	if err != nil {
		h.writePDToolsError(w, err, "workflow_failed", "workflow execution failed")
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
	_ = json.NewEncoder(w).Encode(NewSuccessResponse(data))
}

func (h *Handler) writeError(w http.ResponseWriter, status int, code, message string, details interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(NewErrorResponse(code, message, details))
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
	if !h.validateQueryBounds(w, queries, req.PageSize, req.MaxAssets) {
		return
	}

	// Set mode
	mode := executor.QueryMode(req.Mode)
	if mode == "" {
		mode = executor.ModePassive
	}

	// Set min reliability
	minReliability := processor.ReliabilityLevel(req.MinReliability)
	if !h.authorizeScan(w, r, string(mode), req.VerifyAlive) {
		return
	}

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

	allowPrivate := allowsPrivateVerify(h.verifier)
	assets := make([]*model.Asset, len(req.Assets))
	for i, a := range req.Assets {
		addr, err := netip.ParseAddr(strings.TrimSpace(a.IP))
		if err != nil || !addr.IsValid() || a.Port < 1 || a.Port > 65535 {
			h.writeError(w, http.StatusBadRequest, "invalid_asset", "each asset must contain a valid IP address and port (1-65535)", map[string]interface{}{"index": i})
			return
		}
		if !allowPrivate && verifier.IsRestrictedIP(addr) {
			h.writeError(w, http.StatusBadRequest, "invalid_asset", "private, loopback, or restricted IP addresses are not allowed", map[string]interface{}{"index": i})
			return
		}
		assets[i] = &model.Asset{IP: addr.Unmap().String(), Port: a.Port}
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

type privateIPAllowChecker interface {
	AllowsPrivateIP() bool
}

func allowsPrivateVerify(v assetVerifier) bool {
	checker, ok := v.(privateIPAllowChecker)
	return ok && checker.AllowsPrivateIP()
}

func (h *Handler) validateQueryBounds(w http.ResponseWriter, queries map[string]string, pageSize, maxAssets int) bool {
	if len(queries) > maxQueryEngines {
		h.writeError(w, http.StatusBadRequest, "too_many_engines", fmt.Sprintf("at most %d engine queries allowed per request", maxQueryEngines), nil)
		return false
	}
	for eng, q := range queries {
		if len(q) > maxQueryLength {
			h.writeError(w, http.StatusBadRequest, "query_too_long", fmt.Sprintf("query for %s exceeds %d characters", eng, maxQueryLength), nil)
			return false
		}
	}
	if pageSize < 0 || pageSize > maxPageSize {
		h.writeError(w, http.StatusBadRequest, "invalid_page_size", fmt.Sprintf("page_size must be between 0 and %d", maxPageSize), nil)
		return false
	}
	if maxAssets < 0 || maxAssets > maxAssetsLimit {
		h.writeError(w, http.StatusBadRequest, "invalid_max_assets", fmt.Sprintf("max_assets must be between 0 and %d", maxAssetsLimit), nil)
		return false
	}
	return true
}

func expandSingleQuery(queries map[string]string, query string, engines []string) map[string]string {
	if len(queries) > 0 || query == "" {
		return queries
	}
	expanded := make(map[string]string, len(engines))
	for _, name := range engines {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			expanded[trimmed] = query
		}
	}
	return expanded
}

func (h *Handler) authorizeScan(w http.ResponseWriter, r *http.Request, mode string, verifyAlive bool) bool {
	if requiresScanPermission(mode, verifyAlive) &&
		auth.HasAuthContext(r.Context()) && !auth.HasPermissionInContext(r.Context(), string(auth.PermissionAPIScan)) {
		h.writeError(w, http.StatusForbidden, "forbidden", "insufficient permissions: api:scan required for active/aggressive or verify_alive queries", nil)
		return false
	}
	return true
}

func (h *Handler) writePDToolsError(w http.ResponseWriter, err error, failCode, failMsg string) {
	if pdtools.IsValidationError(err) {
		h.writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), nil)
		return
	}
	h.writeError(w, http.StatusInternalServerError, failCode, failMsg, nil)
}

func requiresScanPermission(mode string, verifyAlive bool) bool {
	if verifyAlive {
		return true
	}
	m := strings.ToLower(strings.TrimSpace(mode))
	return m == string(executor.ModeActive) || m == string(executor.ModeAggressive)
}

func extractTargetHost(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return ""
		}
		s = u.Hostname()
	} else {
		if strings.Contains(s, "@") {
			return ""
		}
		if prefix, err := netip.ParsePrefix(s); err == nil {
			return prefix.Masked().String()
		}
		if idx := strings.IndexAny(s, "/?#"); idx >= 0 {
			s = s[:idx]
		}
		if host, _, err := net.SplitHostPort(s); err == nil {
			s = host
		}
	}
	s = strings.Trim(strings.TrimSpace(s), "[]")
	return strings.TrimSuffix(strings.ToLower(s), ".")
}

func targetMatchesScopeEntry(targetHost, scopeItem string) bool {
	scopeNorm := extractTargetHost(scopeItem)
	if scopeNorm == "" || targetHost == "" {
		return false
	}
	if prefix, err := netip.ParsePrefix(scopeNorm); err == nil {
		if tPrefix, pErr := netip.ParsePrefix(targetHost); pErr == nil {
			return prefix.Overlaps(tPrefix) && prefix.Bits() <= tPrefix.Bits()
		}
		if addr, aErr := netip.ParseAddr(targetHost); aErr == nil {
			return prefix.Contains(addr.Unmap())
		}
		return false
	}
	if sAddr, err := netip.ParseAddr(scopeNorm); err == nil {
		if tAddr, tErr := netip.ParseAddr(targetHost); tErr == nil {
			return sAddr.Unmap() == tAddr.Unmap()
		}
		return false
	}
	if _, err := netip.ParseAddr(targetHost); err == nil {
		return false
	}
	if _, err := netip.ParsePrefix(targetHost); err == nil {
		return false
	}
	if strings.HasPrefix(scopeNorm, "*.") {
		base := strings.TrimPrefix(scopeNorm, "*.")
		if base == "" || strings.Contains(base, "*") || !strings.Contains(base, ".") {
			return false
		}
		return targetHost == base || strings.HasSuffix(targetHost, "."+base)
	}
	return targetHost == scopeNorm || strings.HasSuffix(targetHost, "."+scopeNorm)
}

func (h *Handler) validateTargetsInScope(w http.ResponseWriter, scope []string, targets ...string) bool {
	if !h.requireScanScope(w, scope) {
		return false
	}
	for _, rawTarget := range targets {
		host := extractTargetHost(rawTarget)
		if host == "" {
			h.writeError(w, http.StatusBadRequest, "invalid_target", "target host is invalid", nil)
			return false
		}
		if host == "localhost" || strings.HasSuffix(host, ".localhost") {
			h.writeError(w, http.StatusBadRequest, "invalid_target", "localhost target is not allowed", nil)
			return false
		}
		if prefix, err := netip.ParsePrefix(host); err == nil {
			if verifier.IsRestrictedPrefix(prefix) {
				h.writeError(w, http.StatusBadRequest, "invalid_target", "private or restricted CIDR target is not allowed", nil)
				return false
			}
		} else if addr, err := netip.ParseAddr(host); err == nil {
			if verifier.IsRestrictedIP(addr) {
				h.writeError(w, http.StatusBadRequest, "invalid_target", "private, loopback, or restricted IP target is not allowed", nil)
				return false
			}
		} else if _, err := pdtools.ValidateDomainTarget(host); err != nil {
			h.writeError(w, http.StatusBadRequest, "invalid_target", "target host is invalid", nil)
			return false
		}
		matched := false
		for _, item := range scope {
			if targetMatchesScopeEntry(host, item) {
				matched = true
				break
			}
		}
		if !matched {
			h.writeError(w, http.StatusBadRequest, "target_out_of_scope", "target is outside declared scope", map[string]interface{}{"target": rawTarget})
			return false
		}
	}
	return true
}

// requireScanScope 要求主动扫描请求显式声明授权范围。
//
// 它不校验范围是否真被授权（那由调用方与授权文件决定，服务端没有那份事实），
// 只保证"我要对谁发流量"是请求里不可省略的一行。缺这一行就 400：默认值是
// "谁都不打"，而不是"随便打"。
func (h *Handler) requireScanScope(w http.ResponseWriter, scope []string) bool {
	for _, item := range scope {
		if strings.TrimSpace(item) != "" {
			return true
		}
	}
	h.writeError(w, http.StatusBadRequest, "missing_scope",
		"scope is required: list the targets you are authorized to test", nil)
	return false
}
