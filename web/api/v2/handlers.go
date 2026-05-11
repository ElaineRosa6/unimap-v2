package v2

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gorilla/mux"
)

type Handler struct{}

func NewHandler() *Handler {
	return &Handler{}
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

type QueryAppService interface {
	ExecuteQuery(query string, engines []string, pageSize int) (interface{}, []string, map[string]int, error)
	ResolveEngines(engines []string) []string
	GetQuotaInfo() map[string]interface{}
	GetHealthInfo() map[string]interface{}
}

type ServerInfo interface {
	GetVersion() string
	GetUptime() time.Duration
}

func (h *Handler) handleQuery(w http.ResponseWriter, r *http.Request) {
	var req QueryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return
	}

	if req.Query == "" {
		h.writeError(w, http.StatusBadRequest, "missing_query", "query field is required", nil)
		return
	}

	h.writeSuccess(w, map[string]interface{}{
		"message": "v2 query endpoint - integration with QueryAppService required",
		"query":   req.Query,
		"engines": req.Engines,
	})
}

func (h *Handler) handleQuerySync(w http.ResponseWriter, r *http.Request) {
	h.handleQuery(w, r)
}

func (h *Handler) handleQuota(w http.ResponseWriter, r *http.Request) {
	h.writeSuccess(w, map[string]interface{}{
		"message": "v2 quota endpoint - integration with QueryAppService required",
	})
}

func (h *Handler) handleQuotaEngine(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	engine := vars["engine"]
	h.writeSuccess(w, map[string]interface{}{
		"engine":  engine,
		"message": "v2 quota endpoint - integration with QueryAppService required",
	})
}

func (h *Handler) handleEngines(w http.ResponseWriter, r *http.Request) {
	h.writeSuccess(w, map[string]interface{}{
		"engines": []string{"fofa", "hunter", "quake", "zoomeye"},
		"message": "v2 engines endpoint - integration with QueryAppService required",
	})
}

func (h *Handler) handleHealth(w http.ResponseWriter, r *http.Request) {
	h.writeSuccess(w, HealthResponse{
		Status:     "healthy",
		Version:    "2.0.0",
		Uptime:     0,
		Components: map[string]bool{},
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
