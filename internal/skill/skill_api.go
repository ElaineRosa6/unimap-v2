package skill

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gorilla/mux"
)

// SkillAPIServer exposes skills over a custom REST API.
// This is NOT wire-compatible with the standard MCP protocol (stdio/SSE);
// the name "Skill API" honestly describes what it is.
type SkillAPIServer struct {
	registry *SkillRegistry
	mux      *mux.Router
	skills   map[string]Skill
}

func NewSkillAPIServer(registry *SkillRegistry) *SkillAPIServer {
	return &SkillAPIServer{
		registry: registry,
		mux:      mux.NewRouter(),
		skills:   make(map[string]Skill),
	}
}

func (s *SkillAPIServer) RegisterRoutes() {
	// Primary: /skill/v1/
	s.mux.HandleFunc("/skill/v1/tools", s.listTools).Methods("GET", "POST")
	s.mux.HandleFunc("/skill/v1/tools/{name}", s.getTool).Methods("GET")
	s.mux.HandleFunc("/skill/v1/execute", s.executeTool).Methods("POST")
	s.mux.HandleFunc("/skill/v1/call", s.callTool).Methods("POST")
	s.mux.HandleFunc("/skill/v1/schema", s.getSchema).Methods("GET")
	s.mux.HandleFunc("/skill/v1/schema/{name}", s.getToolSchema).Methods("GET")
	// Legacy: /mcp/v1/ (backward compat)
	s.mux.HandleFunc("/mcp/v1/tools", s.listTools).Methods("GET", "POST")
	s.mux.HandleFunc("/mcp/v1/tools/{name}", s.getTool).Methods("GET")
	s.mux.HandleFunc("/mcp/v1/execute", s.executeTool).Methods("POST")
	s.mux.HandleFunc("/mcp/v1/call", s.callTool).Methods("POST")
	s.mux.HandleFunc("/mcp/v1/schema", s.getSchema).Methods("GET")
	s.mux.HandleFunc("/mcp/v1/schema/{name}", s.getToolSchema).Methods("GET")
}

func (s *SkillAPIServer) Handler() http.Handler {
	return s.mux
}

type SkillAPIRequest struct {
	Name      string                 `json:"name"`
	Method    string                 `json:"method"`
	Arguments map[string]interface{} `json:"arguments,omitempty"`
	ID        string                 `json:"id,omitempty"`
}

type SkillAPIResponse struct {
	Success bool                   `json:"success"`
	Data    interface{}            `json:"data,omitempty"`
	Error   *SkillAPIError         `json:"error,omitempty"`
	ID      string                 `json:"id,omitempty"`
	Meta    map[string]interface{} `json:"meta,omitempty"`
}

type SkillAPIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ToolInfo struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	InputSchema json.RawMessage   `json:"inputSchema"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

func (s *SkillAPIServer) listTools(w http.ResponseWriter, r *http.Request) {
	tools := s.registry.ListEnabled()
	toolList := make([]ToolInfo, len(tools))

	for i, sk := range tools {
		schema := sk.GetSchema()
		inputSchema := s.buildInputSchema(schema)

		toolList[i] = ToolInfo{
			Name:        sk.Name(),
			Description: sk.Description(),
			InputSchema: inputSchema,
			Annotations: map[string]string{
				"version": sk.Version(),
			},
		}
	}

	s.writeResponse(w, SkillAPIResponse{
		Success: true,
		Data:    map[string]interface{}{"tools": toolList},
		Meta: map[string]interface{}{
			"count": len(toolList),
		},
	})
}

func (s *SkillAPIServer) getTool(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	name := vars["name"]

	sk, err := s.registry.Get(name)
	if err != nil {
		s.writeError(w, http.StatusNotFound, "TOOL_NOT_FOUND", err.Error())
		return
	}

	schema := sk.GetSchema()
	s.writeResponse(w, SkillAPIResponse{
		Success: true,
		Data: map[string]interface{}{
			"tool": ToolInfo{
				Name:        sk.Name(),
				Description: sk.Description(),
				InputSchema: s.buildInputSchema(schema),
				Annotations: map[string]string{
					"version": sk.Version(),
				},
			},
		},
	})
}

func (s *SkillAPIServer) executeTool(w http.ResponseWriter, r *http.Request) {
	var req SkillAPIRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
		return
	}

	if req.Name == "" {
		s.writeError(w, http.StatusBadRequest, "MISSING_NAME", "tool name is required")
		return
	}

	ctx := context.Background()
	result, err := s.executeSkill(ctx, req.Name, req.Arguments)

	if err != nil {
		s.writeResponse(w, SkillAPIResponse{
			Success: false,
			Error: &SkillAPIError{
				Code:    "EXECUTION_ERROR",
				Message: err.Error(),
			},
			ID: req.ID,
		})
		return
	}

	s.writeResponse(w, SkillAPIResponse{
		Success: true,
		Data:    result,
		ID:      req.ID,
	})
}

func (s *SkillAPIServer) callTool(w http.ResponseWriter, r *http.Request) {
	var req SkillAPIRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
		return
	}

	if req.Name == "" {
		s.writeError(w, http.StatusBadRequest, "MISSING_NAME", "tool name is required")
		return
	}

	ctx := context.Background()
	result, err := s.executeSkill(ctx, req.Name, req.Arguments)

	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "EXECUTION_ERROR", err.Error())
		return
	}

	s.writeResponse(w, SkillAPIResponse{
		Success: true,
		Data:    result,
		ID:      req.ID,
	})
}

func (s *SkillAPIServer) getSchema(w http.ResponseWriter, r *http.Request) {
	skills := s.registry.ListEnabled()
	schemas := make([]SkillSchema, len(skills))

	for i, sk := range skills {
		schemas[i] = sk.GetSchema()
	}

	s.writeResponse(w, SkillAPIResponse{
		Success: true,
		Data:    map[string]interface{}{"schemas": schemas},
	})
}

func (s *SkillAPIServer) getToolSchema(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	name := vars["name"]

	sk, err := s.registry.Get(name)
	if err != nil {
		s.writeError(w, http.StatusNotFound, "TOOL_NOT_FOUND", err.Error())
		return
	}

	s.writeResponse(w, SkillAPIResponse{
		Success: true,
		Data: map[string]interface{}{
			"schema": sk.GetSchema(),
		},
	})
}

func (s *SkillAPIServer) executeSkill(ctx context.Context, name string, args map[string]interface{}) (interface{}, error) {
	sk, err := s.registry.Get(name)
	if err != nil {
		return nil, err
	}

	return sk.Execute(ctx, args)
}

func (s *SkillAPIServer) buildInputSchema(schema SkillSchema) json.RawMessage {
	properties := make(map[string]interface{})
	required := make([]string, 0)

	for _, param := range schema.Parameters {
		properties[param.Name] = map[string]interface{}{
			"type":        param.Type,
			"description": param.Description,
		}
		if param.Required {
			required = append(required, param.Name)
		}
	}

	inputSchema := map[string]interface{}{
		"type":       "object",
		"properties": properties,
	}

	if len(required) > 0 {
		inputSchema["required"] = required
	}

	data, _ := json.Marshal(inputSchema)
	return data
}

func (s *SkillAPIServer) writeResponse(w http.ResponseWriter, resp SkillAPIResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(resp)
}

func (s *SkillAPIServer) writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(SkillAPIResponse{
		Success: false,
		Error: &SkillAPIError{
			Code:    code,
			Message: message,
		},
	})
}

// SkillAPIClient is an HTTP client for the Skill API.
type SkillAPIClient struct {
	baseURL string
	client  *http.Client
}

func NewSkillAPIClient(baseURL string) *SkillAPIClient {
	return &SkillAPIClient{
		baseURL: strings.TrimSuffix(baseURL, "/"),
		client:  &http.Client{},
	}
}

func (c *SkillAPIClient) ListTools() ([]ToolInfo, error) {
	resp, err := c.client.Get(c.baseURL + "/skill/v1/tools")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result SkillAPIResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}

	if !result.Success {
		return nil, fmt.Errorf("list tools failed: %v", result.Error)
	}

	data, ok := result.Data.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("invalid response format")
	}

	toolsData, ok := data["tools"].([]interface{})
	if !ok {
		return nil, fmt.Errorf("invalid tools format")
	}

	tools := make([]ToolInfo, len(toolsData))
	for i, t := range toolsData {
		if toolMap, ok := t.(map[string]interface{}); ok {
			tools[i] = ToolInfo{
				Name:        sGetString(toolMap, "name"),
				Description: sGetString(toolMap, "description"),
				Annotations: sGetStringMap(toolMap, "annotations"),
			}
		}
	}

	return tools, nil
}

func (c *SkillAPIClient) ExecuteTool(ctx context.Context, name string, args map[string]interface{}) (interface{}, error) {
	reqBody := SkillAPIRequest{
		Name:      name,
		Arguments: args,
	}

	data, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/skill/v1/execute", strings.NewReader(string(data)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result SkillAPIResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}

	if !result.Success {
		return nil, fmt.Errorf("execute tool failed: %v", result.Error)
	}

	return result.Data, nil
}

func sGetString(m map[string]interface{}, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func sGetStringMap(m map[string]interface{}, key string) map[string]string {
	if v, ok := m[key].(map[string]string); ok {
		return v
	}
	if v, ok := m[key].(map[string]interface{}); ok {
		result := make(map[string]string)
		for k, val := range v {
			if s, ok := val.(string); ok {
				result[k] = s
			}
		}
		return result
	}
	return nil
}
