package icp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
)

const okBody = `{"code":200,"params":{"list":[
  {"domain":"example.com","unitName":"示例科技有限公司","licence":"京ICP备00000000号","natureName":"企业"},
  {"domain":"api.example.com","unitName":"示例科技有限公司","licence":"京ICP备00000000号-1"}
],"total":2}}`

// requestRecorder 记录上游收到的请求。八种类型是并发查询的，httptest 的
// handler 会在不同 goroutine 里写入，所以写入必须自带同步；读取一律返回
// 快照，避免调用方拿到正在被追加的底层切片（race 检测器会报 growslice 与
// append 竞争）。
type requestRecorder struct {
	mu       sync.Mutex
	requests []*http.Request
}

func (r *requestRecorder) add(request *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = append(r.requests, request)
}

// snapshot 返回记录到的请求副本，顺序即到达顺序。
func (r *requestRecorder) snapshot() []*http.Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*http.Request(nil), r.requests...)
}

func (r *requestRecorder) len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.requests)
}

// stubUpstream 起一个假的 ICP_Query 服务，并记录收到的请求。base_url 由它填，
// 其余配置由调用方决定。
func stubUpstream(t *testing.T, config Config, status int, body string) (*Client, *requestRecorder) {
	t.Helper()
	requests := &requestRecorder{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.add(r.Clone(r.Context()))
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)

	config.BaseURL = server.URL
	return NewClient(config), requests
}

// recordedPaths 是上游实际被请求的路径，按字典序排好——各类型是并发发出的，
// 到达顺序不代表入参顺序，只有结果分组的顺序才有保证。
func recordedPaths(requests []*http.Request) []string {
	paths := make([]string, 0, len(requests))
	for _, request := range requests {
		paths = append(paths, request.URL.Path)
	}
	sort.Strings(paths)
	return paths
}

func TestSearchBuildsUpstreamRequest(t *testing.T) {
	client, requests := stubUpstream(t, Config{Enabled: true}, http.StatusOK, okBody)

	result, err := client.Search(context.Background(), "example.com", []string{"web"}, 2, 5)
	if err != nil {
		t.Fatalf("Search returned error: %v", err)
	}

	if requests.len() != 1 {
		t.Fatalf("expected 1 upstream request, got %d", requests.len())
	}
	got := requests.snapshot()[0]
	if got.Method != http.MethodGet {
		t.Errorf("expected GET, got %s", got.Method)
	}
	if got.URL.Path != "/query/web" {
		t.Errorf("expected path /query/web, got %s", got.URL.Path)
	}
	query := got.URL.Query()
	if query.Get("search") != "example.com" {
		t.Errorf("expected search=example.com, got %q", query.Get("search"))
	}
	if query.Get("pageNum") != "2" || query.Get("pageSize") != "5" {
		t.Errorf("expected pageNum=2&pageSize=5, got pageNum=%s&pageSize=%s", query.Get("pageNum"), query.Get("pageSize"))
	}

	if result.Search != "example.com" || result.Page != 2 || result.PageSize != 5 {
		t.Errorf("unexpected echo of request: %+v", result)
	}
	if result.Total != 2 || len(result.Groups) != 1 {
		t.Fatalf("expected 1 group with 2 records, got %d groups total %d", len(result.Groups), result.Total)
	}
	group := result.Groups[0]
	if group.Type != "web" || group.Label != "网站备案" || group.Error != "" {
		t.Errorf("unexpected group metadata: %+v", group)
	}
	if len(group.Results) != 2 || group.Results[0].UnitName != "示例科技有限公司" {
		t.Errorf("unexpected records: %+v", group.Results)
	}
}

func TestSearchSendsAPIKeyOnlyWhenConfigured(t *testing.T) {
	plain, requests := stubUpstream(t, Config{Enabled: true}, http.StatusOK, okBody)
	if _, err := plain.Search(context.Background(), "example.com", nil, 0, 0); err != nil {
		t.Fatalf("Search returned error: %v", err)
	}
	if key := requests.snapshot()[0].Header.Get("X-ICP-API-Key"); key != "" {
		t.Errorf("expected no API key header, got %q", key)
	}

	authed, authedRequests := stubUpstream(t, Config{Enabled: true, APIKey: "secret"}, http.StatusOK, okBody)
	if _, err := authed.Search(context.Background(), "example.com", nil, 0, 0); err != nil {
		t.Fatalf("Search returned error: %v", err)
	}
	if key := authedRequests.snapshot()[0].Header.Get("X-ICP-API-Key"); key != "secret" {
		t.Errorf("expected API key header, got %q", key)
	}
}

func TestSearchUsesConfiguredDefaultTypeAndPaging(t *testing.T) {
	client, requests := stubUpstream(t, Config{Enabled: true, DefaultType: "app"}, http.StatusOK, okBody)

	result, err := client.Search(context.Background(), "example.com", nil, 0, 0)
	if err != nil {
		t.Fatalf("Search returned error: %v", err)
	}

	if got := requests.snapshot()[0].URL.Path; got != "/query/app" {
		t.Errorf("expected default type app, got %s", got)
	}
	query := requests.snapshot()[0].URL.Query()
	if query.Get("pageNum") != "1" || query.Get("pageSize") != fmt.Sprint(DefaultPageSize) {
		t.Errorf("expected pageNum=1&pageSize=%d, got %s/%s", DefaultPageSize, query.Get("pageNum"), query.Get("pageSize"))
	}
	if result.Page != 1 || result.PageSize != DefaultPageSize {
		t.Errorf("unexpected paging echo: %+v", result)
	}
}

func TestSearchDefaultsToWebsiteType(t *testing.T) {
	client, requests := stubUpstream(t, Config{Enabled: true}, http.StatusOK, okBody)

	if _, err := client.Search(context.Background(), "example.com", nil, 0, 0); err != nil {
		t.Fatalf("Search returned error: %v", err)
	}
	if got := requests.snapshot()[0].URL.Path; got != "/query/web" {
		t.Errorf("expected unset default_type to fall back to web, got %s", got)
	}
}

func TestSearchCapsPageSize(t *testing.T) {
	client, requests := stubUpstream(t, Config{Enabled: true}, http.StatusOK, okBody)

	result, err := client.Search(context.Background(), "example.com", []string{"web"}, 1, MaxPageSize+50)
	if err != nil {
		t.Fatalf("Search returned error: %v", err)
	}
	if got := requests.snapshot()[0].URL.Query().Get("pageSize"); got != fmt.Sprint(MaxPageSize) {
		t.Errorf("expected pageSize capped at %d, got %s", MaxPageSize, got)
	}
	if result.PageSize != MaxPageSize {
		t.Errorf("expected echoed page size capped at %d, got %d", MaxPageSize, result.PageSize)
	}
}

func TestSearchDeduplicatesTypesPreservingOrder(t *testing.T) {
	client, requests := stubUpstream(t, Config{Enabled: true}, http.StatusOK, okBody)

	result, err := client.Search(context.Background(), "腾讯", []string{"app", "web", "app", " "}, 1, 1)
	if err != nil {
		t.Fatalf("Search returned error: %v", err)
	}

	if got := strings.Join(recordedPaths(requests.snapshot()), ","); got != "/query/app,/query/web" {
		t.Errorf("expected each type queried once, got %s", got)
	}
	if len(result.Groups) != 2 || result.Groups[0].Type != "app" || result.Groups[1].Type != "web" {
		t.Errorf("expected groups in request order, got %+v", result.Groups)
	}
}

func TestSearchIsolatesPerTypeFailures(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/bweb") {
			fmt.Fprint(w, `{"code":500,"message":"验证码识别失败"}`)
			return
		}
		fmt.Fprint(w, okBody)
	}))
	defer server.Close()

	result, err := NewClient(Config{Enabled: true, BaseURL: server.URL}).
		Search(context.Background(), "example.com", []string{"web", "bweb"}, 1, 1)
	if err != nil {
		t.Fatalf("a single failing type must not fail the whole query: %v", err)
	}

	if result.Groups[0].Error != "" {
		t.Errorf("web should have succeeded, got error %q", result.Groups[0].Error)
	}
	if !strings.Contains(result.Groups[1].Error, "验证码识别失败") {
		t.Errorf("expected upstream reason on the failing type, got %q", result.Groups[1].Error)
	}
	if result.Groups[1].Results == nil {
		t.Error("a failing type must still carry an empty results array, not null")
	}
	// 失败的类型不计入总数：total 是"查到多少条备案"，不是"问了多少次"。
	if result.Total != 2 {
		t.Errorf("expected total to count only successful types, got %d", result.Total)
	}
}

// 上游的每一种故障都落在对应类型的 Error 上，而不是让整次查询失败——
// 八种类型里通常只有一两种能命中，一个类型报错不该丢掉另外几个的结果。
func TestSearchReportsUpstreamErrorsPerType(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		wantSub string
	}{
		{"http error status", http.StatusServiceUnavailable, "service down", "HTTP 503"},
		{"code 101 with msg", http.StatusOK, `{"code":101,"msg":"请求参数错误"}`, "请求参数错误"},
		{"code 102 unknown type", http.StatusOK, `{"code":102,"msg":"不是支持的查询类型"}`, "不是支持的查询类型"},
		{"code without message falls back to body", http.StatusOK, `{"code":500}`, `{"code":500}`},
		{"non-json body", http.StatusOK, "<html>502 Bad Gateway</html>", "decode ICP response failed"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := stubUpstream(t, Config{Enabled: true}, tc.status, tc.body)

			result, err := client.Search(context.Background(), "example.com", []string{"web"}, 1, 1)
			if err != nil {
				t.Fatalf("upstream failure must be reported per type, got call error: %v", err)
			}
			if !strings.Contains(result.Groups[0].Error, tc.wantSub) {
				t.Errorf("expected group error to mention %q, got %q", tc.wantSub, result.Groups[0].Error)
			}
		})
	}
}

func TestSearchAcceptsLegacyTopLevelList(t *testing.T) {
	client, _ := stubUpstream(t, Config{Enabled: true}, http.StatusOK, `{"code":200,"list":[{"domain":"example.com"}],"total":1}`)

	result, err := client.Search(context.Background(), "example.com", []string{"web"}, 1, 1)
	if err != nil {
		t.Fatalf("Search returned error: %v", err)
	}
	if result.Total != 1 || result.Groups[0].Results[0].Domain != "example.com" {
		t.Errorf("legacy top-level list was not read: %+v", result)
	}
}

// 参数问题与上游故障是两回事：参数错是调用方改一下就能成功的，必须在发出
// 任何请求之前就报出来，并且可以被 errors.As 认出来。
func TestSearchRejectsInvalidInput(t *testing.T) {
	client, requests := stubUpstream(t, Config{Enabled: true}, http.StatusOK, okBody)

	cases := []struct {
		name    string
		keyword string
		types   []string
		wantSub string
	}{
		{"blank keyword", "   ", nil, "search keyword is required"},
		{"overlong keyword", strings.Repeat("a", MaxKeywordLength+1), nil, "characters or fewer"},
		{"unknown type", "example.com", []string{"nope"}, `invalid ICP query type "nope"`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := requests.len()

			result, err := client.Search(context.Background(), tc.keyword, tc.types, 1, 1)

			var invalid *InvalidInputError
			if !errors.As(err, &invalid) {
				t.Fatalf("expected InvalidInputError, got %v", err)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("expected %q, got %q", tc.wantSub, err.Error())
			}
			if result != nil {
				t.Error("expected no result")
			}
			if requests.len() != before {
				t.Error("invalid input must be rejected before calling the upstream")
			}
		})
	}
}

func TestSearchWithoutUpstream(t *testing.T) {
	result, err := NewClient(Config{}).Search(context.Background(), "example.com", nil, 1, 1)

	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
	if result != nil {
		t.Error("expected no result")
	}
}

func TestClientDisablesItselfWithoutBaseURL(t *testing.T) {
	if client := NewClient(Config{Enabled: true}); client.IsEnabled() {
		t.Error("enabled without base_url must not count as configured")
	}
	if client := NewClient(Config{BaseURL: "http://127.0.0.1:16181"}); client.IsEnabled() {
		t.Error("base_url without the enabled switch must not count as configured")
	}
	// 末尾斜杠会让路径变成 //query/web，构造时就去掉。
	if client := NewClient(Config{Enabled: true, BaseURL: "http://127.0.0.1:16181/"}); !client.IsEnabled() || client.baseURL != "http://127.0.0.1:16181" {
		t.Errorf("expected trailing slash trimmed, got %q", client.baseURL)
	}
}

func TestParseTypeNormalizes(t *testing.T) {
	parsed, err := ParseType("  Web ")
	if err != nil {
		t.Fatalf("ParseType returned error: %v", err)
	}
	if parsed != TypeWeb {
		t.Errorf("expected %s, got %s", TypeWeb, parsed)
	}
	if _, err := ParseType(" webx "); err == nil {
		t.Error("expected an unknown type to be rejected")
	}
	if len(AllTypes()) != 8 {
		t.Errorf("expected 8 types, got %d", len(AllTypes()))
	}
	for _, queryType := range AllTypes() {
		if TypeLabel(queryType) == string(queryType) {
			t.Errorf("type %s has no Chinese label", queryType)
		}
	}
}

func TestErrorSnippetCollapsesAndTruncates(t *testing.T) {
	if got := errorSnippet("  a\n\tb  "); got != "a b" {
		t.Errorf("expected collapsed whitespace, got %q", got)
	}
	if got := errorSnippet("   "); got != "(empty response)" {
		t.Errorf("expected empty marker, got %q", got)
	}
	long := errorSnippet(strings.Repeat("x", errorSnippetLimit+50))
	if len(long) != errorSnippetLimit+len("…") || !strings.HasSuffix(long, "…") {
		t.Errorf("expected truncation to %d bytes plus ellipsis, got %d bytes", errorSnippetLimit, len(long))
	}
}

// 上游对错误文案分别用 msg 和 message，验证码失败时还常两个都为空。
func TestSearchResponseErrorText(t *testing.T) {
	response := searchResponse{Msg: "  来自 msg  "}
	if got := response.errorText("body"); got != "来自 msg" {
		t.Errorf("expected msg to win, got %q", got)
	}

	response = searchResponse{Message: "来自 message"}
	if got := response.errorText("body"); got != "来自 message" {
		t.Errorf("expected message to be used when msg is empty, got %q", got)
	}

	if got := (searchResponse{}).errorText("  raw body  "); got != "raw body" {
		t.Errorf("expected body fallback, got %q", got)
	}

	if got := (searchResponse{}).errorText("   "); got != "(empty response)" {
		t.Errorf("expected empty marker, got %q", got)
	}
}
