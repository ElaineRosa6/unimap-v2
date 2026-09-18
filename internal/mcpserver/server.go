// Package mcpserver exposes UniMap skills through the standard MCP
// Streamable HTTP transport.
package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/ElaineRosa6/unimap-v2/internal/appversion"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const serverName = "unimap-v2"

// NewServer creates one MCP server over the supplied Skill registry. Each
// enabled Skill is registered as a tool; execution remains owned by Skill.
func NewServer(registry *skill.SkillRegistry) *mcp.Server {
	if registry == nil {
		registry = skill.NewSkillRegistry()
	}

	server := mcp.NewServer(
		&mcp.Implementation{
			Name:        serverName,
			Description: "UniMap native asset discovery skills",
			Version:     appversion.Short(),
		},
		&mcp.ServerOptions{},
	)

	for _, sk := range registry.ListEnabled() {
		registerSkill(server, sk)
	}
	return server
}

// NewHandler creates a reusable Streamable HTTP handler backed by one MCP
// server instance. The handler is safe for concurrent sessions.
func NewHandler(registry *skill.SkillRegistry) http.Handler {
	server := NewServer(registry)
	return mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{
			JSONResponse:                 true,
			PropagateRequestCancellation: true,
		},
	)
}

func registerSkill(server *mcp.Server, sk skill.Skill) {
	descriptor := skill.DescribeSkill(sk)
	tool := &mcp.Tool{
		Name:        descriptor.Name,
		Description: descriptor.Description,
		InputSchema: descriptor.InputSchema,
	}
	// 有 Returns 定义的技能把返回契约一并发出，MCP 客户端才能拿到
	// outputSchema 而不是只能从描述里猜结果长什么样。
	if len(descriptor.OutputSchema) > 0 {
		tool.OutputSchema = descriptor.OutputSchema
	}
	server.AddTool(tool, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return executeSkill(ctx, sk, request)
	})
}

func executeSkill(ctx context.Context, sk skill.Skill, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, err := decodeArguments(request)
	if err != nil {
		return toolError(err), nil
	}

	result, err := sk.Execute(ctx, args)
	if err != nil {
		return toolError(err), nil
	}

	encoded, err := json.Marshal(result)
	if err != nil {
		return toolError(fmt.Errorf("encode tool result: %w", err)), nil
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(encoded)}},
		// StructuredContent is intentionally the original Skill result so MCP
		// clients can consume structured data without a second UniMap envelope.
		StructuredContent: result,
	}, nil
}

func decodeArguments(request *mcp.CallToolRequest) (map[string]interface{}, error) {
	if request == nil || request.Params == nil {
		return map[string]interface{}{}, nil
	}
	if len(request.Params.Arguments) == 0 || string(request.Params.Arguments) == "null" {
		return map[string]interface{}{}, nil
	}

	var args map[string]interface{}
	if err := json.Unmarshal(request.Params.Arguments, &args); err != nil {
		return nil, fmt.Errorf("decode tool arguments: %w", err)
	}
	if args == nil {
		return map[string]interface{}{}, nil
	}
	return args, nil
}

func toolError(err error) *mcp.CallToolResult {
	message := "tool execution failed"
	if err != nil {
		message = err.Error()
	}
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: message}},
	}
}
