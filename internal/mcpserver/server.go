// Package mcpserver exposes UniMap skills through the standard MCP
// Streamable HTTP transport.
package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/appversion"
	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/hostinfo"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/ElaineRosa6/unimap-v2/internal/snapshot"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const serverName = "unimap-v2"

// 一次调用可能跑几十秒到几分钟的技能。只有这些接受 async=true：
// 其余技能都是亚秒级，异步化只会让调用方多一次往返。
var asyncableTools = map[string]bool{
	"query_assets":       true,
	"query_icp":          true,
	"query_company":      true,
	"check_reachability": true,
	"search_github":      true,
	"expand_entity":      true,
}

// 传输层控制参数：它们不属于任何技能，必须在调用技能前摘掉，
// 否则会被技能的参数校验当成未知字段（或被原样写进上游请求）。
const (
	argAsync   = "async"
	argPersist = "persist"
)

// Options 是传输层行为的外部开关。
type Options struct {
	// Stateful 打开 Streamable HTTP 的服务端会话状态。
	//
	// 默认关闭（零值即 stateless）：这套工具全是一问一答，不需要 server→client
	// 推送；带状态只会多出"initialize 之后 session 找不到/已过期"这一类故障
	// （实测：GET 的 SSE 流一关闭，随后的 POST tools/list 直接报 session not found）。
	// 需要独立 SSE 流（standing stream）时再打开。
	Stateful bool
	// PersistenceDir 是快照落盘的根目录；为空时 persist=true 会显式报错。
	PersistenceDir string
	// AsyncTimeout 是异步任务的最长执行时间，默认 10 分钟。
	AsyncTimeout time.Duration
	// TaskTTL 是异步结果保留时长，默认 30 分钟。
	TaskTTL time.Duration
	// MaxTasks 是异步任务表保留的记录上限，默认 200。
	MaxTasks int
}

func (o Options) asyncTimeout() time.Duration {
	if o.AsyncTimeout > 0 {
		return o.AsyncTimeout
	}
	return 10 * time.Minute
}

// NewHandler 用默认选项创建 handler（stateless、不落快照）。
func NewHandler(registry *skill.SkillRegistry) http.Handler {
	return NewHandlerWithOptions(registry, Options{})
}

// NewHandlerWithOptions 创建 Streamable HTTP handler。
//
// 一个 handler 背后只有一个 mcp.Server 实例，对并发会话安全（server 无状态；
// 会话状态由传输层管理，本包默认关闭）。
func NewHandlerWithOptions(registry *skill.SkillRegistry, opts Options) http.Handler {
	if registry == nil {
		registry = skill.NewSkillRegistry()
	}

	server := newServer(registry, opts)
	return mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{
			// POST 一律回 JSON：客户端拿到的是完整结果，不用解析 SSE 帧。
			// 需要进度就走 async + get_task，比在 POST 上挂流更稳。
			JSONResponse:                 true,
			PropagateRequestCancellation: true,
			Stateless:                    !opts.Stateful,
		},
	)
}

// NewServer 创建 MCP server 并注册全部已启用技能（含 get_task）。
// 供测试与需要自己挂载传输的场景使用。
func NewServer(registry *skill.SkillRegistry, opts Options) *mcp.Server {
	if registry == nil {
		registry = skill.NewSkillRegistry()
	}
	return newServer(registry, opts)
}

func newServer(registry *skill.SkillRegistry, opts Options) *mcp.Server {
	server := mcp.NewServer(
		&mcp.Implementation{
			Name:        serverName,
			Description: "UniMap native asset discovery skills",
			Version:     appversion.Short(),
		},
		&mcp.ServerOptions{},
	)

	tasks := newTaskStore(opts.TaskTTL, opts.MaxTasks)
	for _, sk := range registry.ListEnabled() {
		registerSkill(server, sk, opts, tasks)
	}
	registerTaskTool(server, tasks)
	return server
}

func registerSkill(server *mcp.Server, sk skill.Skill, opts Options, tasks *taskStore) {
	descriptor := skill.DescribeSkill(sk)
	tool := &mcp.Tool{
		Name:        descriptor.Name,
		Description: descriptor.Description,
		InputSchema: descriptor.InputSchema,
		Title:       toolTitle(descriptor.Name),
	}
	// 有 Returns 定义的技能把返回契约一并发出，MCP 客户端才能拿到
	// outputSchema 而不是只能从描述里猜结果长什么样。
	if len(descriptor.OutputSchema) > 0 {
		tool.OutputSchema = descriptor.OutputSchema
	}
	// 只读/破坏性声明：非交互客户端（如审批策略为 never 的场景）靠它决定
	// 哪些调用可以自动放行。没有这个声明，只读工具也会被当成需要审批。
	if annotation, ok := skill.AnnotationsFor(descriptor.Name); ok {
		tool.Annotations = mcpAnnotations(annotation)
	}

	server.AddTool(tool, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		// 会话信息只能在这里读到：技能拿到的是 context，不是 MCP 请求。宿主层
		// 的自检因此必须在调用链上把它带下去，而不是回头去猜。
		ctx = hostinfo.With(ctx, hostInfoFrom(request))
		return callSkill(ctx, sk, descriptor.Name, request, opts, tasks)
	})
}

func callSkill(ctx context.Context, sk skill.Skill, name string, request *mcp.CallToolRequest, opts Options, tasks *taskStore) (*mcp.CallToolResult, error) {
	if err := skill.AuthorizeSkill(ctx, sk); err != nil {
		return toolError(err), nil
	}

	args, err := decodeArguments(request)
	if err != nil {
		return toolError(err), nil
	}

	wantPersist, _ := args[argPersist].(bool)
	wantAsync, _ := args[argAsync].(bool)
	delete(args, argPersist)
	delete(args, argAsync)

	// 异步只对长任务开放。别的技能请求 async 时要明确拒绝，
	// 而不是假装异步（那会让调用方以为可以走了）。
	if wantAsync {
		if !asyncableTools[name] {
			return toolError(fmt.Errorf("%s 不支持 async：它是亚秒级调用，直接同步执行即可", name)), nil
		}
		if opts.PersistenceDir == "" && wantPersist {
			return toolError(fmt.Errorf("persist=true 需要服务端配置 persistence.directory")), nil
		}
		if authorizer, ok := sk.(interface {
			Authorize(context.Context, map[string]interface{}) error
		}); ok {
			if authErr := authorizer.Authorize(ctx, args); authErr != nil {
				return toolError(authErr), nil
			}
		}
		entry, err := tasks.create(name, auth.APIKeyIDFromContext(ctx))
		if err != nil {
			return toolError(err), nil
		}
		go func(baseCtx context.Context, snapshotOfArgs map[string]any) {
			runCtx, cancel := context.WithTimeout(context.WithoutCancel(baseCtx), opts.asyncTimeout())
			defer cancel()
			result, execErr := sk.Execute(runCtx, snapshotOfArgs)
			var record *snapshot.Record
			if execErr == nil && wantPersist {
				if rec, snapErr := snapshot.Write(opts.PersistenceDir, name, snapshotOfArgs, result); snapErr == nil {
					record = rec
				} else {
					execErr = snapErr
				}
			}
			tasks.finish(entry.id, result, execErr, record)
		}(ctx, args)
		payload := map[string]any{
			"task_id": entry.id,
			"tool":    name,
			"state":   string(taskRunning),
			"hint":    "用 get_task 拿结果；任务结果在 TTL 到期前可反复读取",
		}
		return resultOf(payload, nil), nil
	}

	result, execErr := sk.Execute(ctx, args)
	if execErr != nil {
		return toolError(execErr), nil
	}

	var record *snapshot.Record
	if wantPersist {
		if opts.PersistenceDir == "" {
			return toolError(fmt.Errorf("persist=true 需要服务端配置 persistence.directory")), nil
		}
		rec, snapErr := snapshot.Write(opts.PersistenceDir, name, args, result)
		if snapErr != nil {
			return toolError(snapErr), nil
		}
		record = rec
	}
	return resultOf(result, record), nil
}

func registerTaskTool(server *mcp.Server, tasks *taskStore) {
	tool := &mcp.Tool{
		Name:        "get_task",
		Description: "读取异步任务（async=true 启动的那类）的状态与结果。state=running 时继续等；done 时 result 里是技能的原始返回；failed 时 error 里是原因。结果在服务端保留 TTL（默认 30 分钟）。",
		Title:       "读取异步任务状态与结果",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"task_id":{"type":"string","description":"async=true 调用返回的 task_id"}},"required":["task_id"]}`),
		Annotations: mcpAnnotations(skill.ToolAnnotation{
			ReadOnly: true, Idempotent: true, OpenWorld: false,
			Note: "读取异步任务状态与结果（只读，不发上游请求）",
		}),
	}
	server.AddTool(tool, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, err := decodeArguments(request)
		if err != nil {
			return toolError(err), nil
		}
		id, _ := args["task_id"].(string)
		if id == "" {
			return toolError(fmt.Errorf("task_id is required")), nil
		}
		entry, ok := tasks.get(id)
		if !ok {
			return toolError(fmt.Errorf("task %s 不存在或已过期", id)), nil
		}
		callerID := auth.APIKeyIDFromContext(ctx)
		if entry.ownerID != "" && callerID != entry.ownerID && !auth.HasPermissionInContext(ctx, "admin") {
			return toolError(fmt.Errorf("task %s 不存在或已过期", id)), nil
		}
		return resultOf(tasks.view(entry), nil), nil
	})
}

// resultOf 把技能返回值包成 MCP 结果：content 里给 JSON 文本（兼容只读文本的
// 客户端），structuredContent 里给原始结构，快照信息放 _meta 而不是塞进业务
// 返回值——返回值是技能的契约，不能因为传输层想多带一个字段就变形。
func resultOf(result any, record *snapshot.Record) *mcp.CallToolResult {
	encoded, err := json.Marshal(result)
	if err != nil {
		return toolError(fmt.Errorf("encode tool result: %w", err))
	}
	out := &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(encoded)}},
		// StructuredContent is intentionally the original Skill result so MCP
		// clients can consume structured data without a second UniMap envelope.
		StructuredContent: result,
	}
	if record != nil {
		out.Meta = mcp.Meta{"snapshot": record}
	}
	return out
}

func mcpAnnotations(annotation skill.ToolAnnotation) *mcp.ToolAnnotations {
	out := &mcp.ToolAnnotations{
		ReadOnlyHint:   annotation.ReadOnly,
		IdempotentHint: annotation.Idempotent,
		Title:          annotation.Note,
	}
	// DestructiveHint 只在非只读时有意义；只读工具给 nil，让默认值生效
	// （协议默认 true，对只读工具无意义，写 false 反而多一个字段要解释）。
	if !annotation.ReadOnly {
		destructive := annotation.Destructive
		out.DestructiveHint = &destructive
	}
	openWorld := annotation.OpenWorld
	out.OpenWorldHint = &openWorld
	return out
}

func toolTitle(name string) string {
	if annotation, ok := skill.AnnotationsFor(name); ok && annotation.Note != "" {
		return annotation.Note
	}
	return name
}

// hostInfoFrom 把 MCP 请求上的会话信息翻成本项目的词汇。它只读请求里已有的字段
// （协议 >= 2026-07-28 从请求的 _meta 读，更早的版本回落会话里的 initialize），
// 不额外发起任何调用，也不缓存。
func hostInfoFrom(request *mcp.CallToolRequest) hostinfo.Info {
	if request == nil {
		return hostinfo.Info{}
	}
	info := hostinfo.Info{Session: true, ProtocolVersion: request.ProtocolVersion()}
	if client := request.ClientInfo(); client != nil {
		info.ClientName = client.Name
		info.ClientTitle = client.Title
		info.ClientVersion = client.Version
	}
	if capabilities := request.ClientCapabilities(); capabilities != nil {
		// Roots 有新老两个字段：客户端声明了任意一个都算支持。这两个字段在 SDK 里
		// 都标了 deprecated（SEP-2577 的十二个月过渡期），但线上解码进的就是它们：
		// 只读 RootsV2 会把"客户端声明了 roots"报成不支持，那是行为变化。
		//nolint:staticcheck // 过渡期内按协议字段如实上报客户端声明
		info.Roots = capabilities.Roots.ListChanged || capabilities.RootsV2 != nil
		//nolint:staticcheck // sampling 同样在过渡期内，仍按客户端声明上报
		info.Sampling = capabilities.Sampling != nil
		info.Elicitation = capabilities.Elicitation != nil
		info.Experimental = sortedKeys(capabilities.Experimental)
		info.Extensions = sortedKeys(capabilities.Extensions)
	}
	return info
}

func sortedKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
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
