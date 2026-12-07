package skill

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/gorilla/mux"
)

// SkillAPIServer exposes skills over a custom REST API.
// This is NOT wire-compatible with the standard MCP protocol (stdio/SSE);
// the name "Skill API" honestly describes what it is.
type SkillAPIServer struct {
	registry *SkillRegistry
	mux      *mux.Router
}

func NewSkillAPIServer(registry *SkillRegistry) *SkillAPIServer {
	return &SkillAPIServer{
		registry: registry,
		mux:      mux.NewRouter(),
	}
}

func (s *SkillAPIServer) RegisterRoutes() {
	// Primary /skill/v1/ + legacy /mcp/v1/ aliases
	for _, prefix := range []string{"/skill/v1", "/mcp/v1"} {
		s.mux.HandleFunc(prefix+"/tools", s.listTools).Methods("GET", "POST")
		s.mux.HandleFunc(prefix+"/tools/{name}", s.getTool).Methods("GET")
		s.mux.HandleFunc(prefix+"/execute", s.executeTool).Methods("POST")
		s.mux.HandleFunc(prefix+"/call", s.callTool).Methods("POST")
		s.mux.HandleFunc(prefix+"/schema", s.getSchema).Methods("GET")
		s.mux.HandleFunc(prefix+"/schema/{name}", s.getToolSchema).Methods("GET")
	}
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
	Name         string            `json:"name"`
	Description  string            `json:"description"`
	InputSchema  json.RawMessage   `json:"inputSchema"`
	OutputSchema json.RawMessage   `json:"outputSchema,omitempty"`
	Annotations  map[string]string `json:"annotations,omitempty"`
}

func (s *SkillAPIServer) listTools(w http.ResponseWriter, r *http.Request) {
	tools := s.registry.ListEnabled()
	toolList := make([]ToolInfo, len(tools))

	for i, sk := range tools {
		toolList[i] = toolInfoFromDescriptor(DescribeSkill(sk))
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
	if err != nil || !sk.IsEnabled() {
		s.writeError(w, http.StatusNotFound, "TOOL_NOT_FOUND", "tool not found or disabled: "+name)
		return
	}

	s.writeResponse(w, SkillAPIResponse{
		Success: true,
		Data: map[string]interface{}{
			"tool": toolInfoFromDescriptor(DescribeSkill(sk)),
		},
	})
}

func (s *SkillAPIServer) executeTool(w http.ResponseWriter, r *http.Request) {
	s.runToolRequest(w, r, false)
}

func (s *SkillAPIServer) callTool(w http.ResponseWriter, r *http.Request) {
	s.runToolRequest(w, r, true)
}

func (s *SkillAPIServer) runToolRequest(w http.ResponseWriter, r *http.Request, errorAsHTTPStatus bool) {
	var req SkillAPIRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
		return
	}
	if req.Name == "" {
		s.writeError(w, http.StatusBadRequest, "MISSING_NAME", "tool name is required")
		return
	}
	if !s.authorizeSkill(w, r, req.Name) {
		return
	}

	result, err := s.executeSkill(r.Context(), req.Name, req.Arguments)
	if err != nil {
		var se *SkillError
		if errors.As(err, &se) && se.Code == "FORBIDDEN" {
			s.writeError(w, http.StatusForbidden, "FORBIDDEN", se.Message)
			return
		}
		if errorAsHTTPStatus {
			s.writeError(w, http.StatusInternalServerError, "EXECUTION_ERROR", err.Error())
			return
		}
		s.writeResponse(w, SkillAPIResponse{
			Success: false,
			Error:   &SkillAPIError{Code: "EXECUTION_ERROR", Message: err.Error()},
			ID:      req.ID,
		})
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
	if err != nil || !sk.IsEnabled() {
		s.writeError(w, http.StatusNotFound, "TOOL_NOT_FOUND", "tool not found or disabled: "+name)
		return
	}

	s.writeResponse(w, SkillAPIResponse{
		Success: true,
		Data: map[string]interface{}{
			"schema": sk.GetSchema(),
		},
	})
}

func (s *SkillAPIServer) authorizeSkill(w http.ResponseWriter, r *http.Request, name string) bool {
	sk, err := s.registry.Get(name)
	if err != nil {
		return true // let executeSkill report TOOL_NOT_FOUND consistently
	}
	if err := AuthorizeSkill(r.Context(), sk); err != nil {
		s.writeError(w, http.StatusForbidden, "FORBIDDEN", err.Error())
		return false
	}
	return true
}

func (s *SkillAPIServer) executeSkill(ctx context.Context, name string, args map[string]interface{}) (interface{}, error) {
	sk, err := s.registry.Get(name)
	if err != nil {
		return nil, err
	}
	if !sk.IsEnabled() {
		return nil, fmt.Errorf("skill is disabled: %s", name)
	}

	return sk.Execute(ctx, args)
}

func toolInfoFromDescriptor(descriptor ToolDescriptor) ToolInfo {
	return ToolInfo{
		Name:         descriptor.Name,
		Description:  descriptor.Description,
		InputSchema:  descriptor.InputSchema,
		OutputSchema: descriptor.OutputSchema,
		Annotations: map[string]string{
			"version": descriptor.Version,
		},
	}
}

func (s *SkillAPIServer) writeResponse(w http.ResponseWriter, resp SkillAPIResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *SkillAPIServer) writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(SkillAPIResponse{
		Success: false,
		Error: &SkillAPIError{
			Code:    code,
			Message: message,
		},
	})
}
