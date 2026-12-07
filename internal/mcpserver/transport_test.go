package mcpserver_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/mcpserver"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSkill 是最小的 Skill 实现：只用来验证传输层行为（无会话、异步、快照、
// 注解），不碰任何上游，也不依赖本机配置。
type fakeSkill struct {
	name   string
	delay  time.Duration
	result any
	err    error
}

func (s *fakeSkill) Name() string                 { return s.name }
func (s *fakeSkill) Description() string          { return "fake skill for transport tests" }
func (s *fakeSkill) Version() string              { return "test" }
func (s *fakeSkill) GetSchema() skill.SkillSchema { return skill.SkillSchema{Name: s.name} }
func (s *fakeSkill) IsEnabled() bool              { return true }

func (s *fakeSkill) Execute(ctx context.Context, _ map[string]interface{}) (interface{}, error) {
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.result, s.err
}

func connect(t *testing.T, url string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "transport-test", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:             url,
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func postJSON(t *testing.T, url, body string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBufferString(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	payload, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, payload
}

// 传输层默认必须是无状态的：实测带状态时，GET 的 SSE 流一关闭，随后的 POST
// tools/list 就报 session not found。这条用例把"不发 session id、也不需要
// session 就能列工具"钉死，避免以后有人把 Stateful 打开又不解释。
func TestTransportIsStatelessByDefault(t *testing.T) {
	registry := skill.NewSkillRegistry()
	registry.Register(skill.NewQuerySkill(&queryServiceSpy{}, nil))
	server := httptest.NewServer(mcpserver.NewHandler(registry))
	defer server.Close()

	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"stateless-test","version":"0"}}}`
	resp, _ := postJSON(t, server.URL, initBody, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Empty(t, resp.Header.Get("Mcp-Session-Id"), "stateless 模式不应签发 session id")

	listBody := `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`
	listResp, listPayload := postJSON(t, server.URL, listBody, nil)
	require.Equal(t, http.StatusOK, listResp.StatusCode, "不带任何 session 也必须能列工具")
	var envelope struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(listPayload, &envelope))
	assert.NotEmpty(t, envelope.Result.Tools)

	// 没有会话就没有独立 SSE 流：GET 必须是 405，而不是一个永远挂着的连接。
	getReq, err := http.NewRequest(http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	getReq.Header.Set("Accept", "text/event-stream")
	getResp, err := http.DefaultClient.Do(getReq)
	require.NoError(t, err)
	defer getResp.Body.Close()
	assert.Equal(t, http.StatusMethodNotAllowed, getResp.StatusCode)
}

func TestAsyncCallReturnsTaskAndGetTaskReturnsResult(t *testing.T) {
	registry := skill.NewSkillRegistry()
	registry.Register(&fakeSkill{name: "expand_entity", delay: 20 * time.Millisecond, result: map[string]any{"subjects": 2}})
	server := httptest.NewServer(mcpserver.NewHandler(registry))
	defer server.Close()
	session := connect(t, server.URL)
	ctx := context.Background()

	call, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "expand_entity",
		Arguments: map[string]any{"async": true, "domain": []string{"example.test"}},
	})
	require.NoError(t, err)
	require.False(t, call.IsError)

	var started map[string]any
	require.NoError(t, json.Unmarshal([]byte(call.Content[0].(*mcp.TextContent).Text), &started))
	taskID, _ := started["task_id"].(string)
	require.NotEmpty(t, taskID, "async=true 必须立刻返回 task_id")
	assert.Equal(t, "running", started["state"])

	deadline := time.Now().Add(3 * time.Second)
	for {
		out, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name:      "get_task",
			Arguments: map[string]any{"task_id": taskID},
		})
		require.NoError(t, err)
		require.False(t, out.IsError)

		var status struct {
			State  string         `json:"state"`
			Result map[string]any `json:"result"`
		}
		encoded, err := json.Marshal(out.StructuredContent)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(encoded, &status))

		if status.State == "done" {
			assert.EqualValues(t, 2, status.Result["subjects"])
			return
		}
		require.NotEqual(t, "failed", status.State, "异步任务不该失败")
		if time.Now().After(deadline) {
			t.Fatalf("task %s did not finish in time", taskID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// 亚秒级技能请求 async 必须被明确拒绝：假装异步会让调用方以为可以先走。
func TestAsyncRejectedForFastTools(t *testing.T) {
	registry := skill.NewSkillRegistry()
	registry.Register(&fakeSkill{name: "self_check", result: map[string]any{"ok": true}})
	server := httptest.NewServer(mcpserver.NewHandler(registry))
	defer server.Close()
	session := connect(t, server.URL)

	call, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "self_check",
		Arguments: map[string]any{"async": true},
	})
	require.NoError(t, err)
	assert.True(t, call.IsError)
}

func TestPersistWritesRawAndManifest(t *testing.T) {
	dir := t.TempDir()
	registry := skill.NewSkillRegistry()
	registry.Register(&fakeSkill{name: "query_assets", result: map[string]any{"assets": []any{"a"}, "total": 1}})
	server := httptest.NewServer(mcpserver.NewHandlerWithOptions(registry, mcpserver.Options{PersistenceDir: dir}))
	defer server.Close()
	session := connect(t, server.URL)

	call, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "query_assets",
		Arguments: map[string]any{"persist": true, "engine": "fofa"},
	})
	require.NoError(t, err)
	require.False(t, call.IsError)

	meta := call.GetMeta()
	require.NotNil(t, meta, "persist=true 必须在 _meta 里回快照位置")
	raw, ok := meta["snapshot"].(map[string]any)
	require.True(t, ok, "snapshot meta must be an object")
	rawPath, _ := raw["raw_path"].(string)
	require.NotEmpty(t, rawPath)

	content, err := os.ReadFile(rawPath)
	require.NoError(t, err)
	sum := sha256.Sum256(content)
	assert.Equal(t, hex.EncodeToString(sum[:]), raw["raw_sha256"], "记录里的 sha256 必须等于落盘字节的 sha256")

	manifestPath := filepath.Join(filepath.Dir(rawPath), "manifest.json")
	manifestBytes, err := os.ReadFile(manifestPath)
	require.NoError(t, err, "manifest.json 必须和 raw.json 同目录")
	var manifest map[string]any
	require.NoError(t, json.Unmarshal(manifestBytes, &manifest))
	assert.Equal(t, "query_assets", manifest["tool"])
	assert.Equal(t, raw["raw_sha256"], manifest["raw_sha256"])
}

func TestPersistWithoutDirectoryFailsLoudly(t *testing.T) {
	registry := skill.NewSkillRegistry()
	registry.Register(&fakeSkill{name: "query_assets", result: map[string]any{"assets": []any{}}})
	server := httptest.NewServer(mcpserver.NewHandler(registry))
	defer server.Close()
	session := connect(t, server.URL)

	call, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "query_assets",
		Arguments: map[string]any{"persist": true},
	})
	require.NoError(t, err)
	assert.True(t, call.IsError, "没有落盘目录时必须报错，不能假装成功")
}

// 只读注解必须真的发到客户端：非交互客户端在审批策略为 never 时靠它决定
// 能不能自动放行只读工具。
func TestToolAnnotationsArePublished(t *testing.T) {
	registry := skill.NewSkillRegistry()
	registry.Register(skill.NewQuerySkill(&queryServiceSpy{}, nil))
	registry.Register(skill.NewQuotaSkill(nil, nil))
	registry.Register(skill.NewEngineSkill(nil))
	server := httptest.NewServer(mcpserver.NewHandler(registry))
	defer server.Close()
	session := connect(t, server.URL)

	tools, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	for _, tool := range tools.Tools {
		require.NotNil(t, tool.Annotations, "%s 缺少行为注解", tool.Name)
	}

	queryTool := toolByName(t, tools, "query_assets")
	require.NotNil(t, queryTool)
	assert.True(t, queryTool.Annotations.ReadOnlyHint, "query_assets 是只读查询")
	require.NotNil(t, queryTool.Annotations.OpenWorldHint)
	assert.True(t, *queryTool.Annotations.OpenWorldHint)
	assert.True(t, queryTool.Annotations.IdempotentHint)

	taskTool := toolByName(t, tools, "get_task")
	require.NotNil(t, taskTool)
	assert.True(t, taskTool.Annotations.ReadOnlyHint)
}
