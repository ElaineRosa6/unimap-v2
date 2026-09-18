package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
)

// PageSize 与 MaxAssets 是两个不同的量：前者是上游页宽，后者是调用方的总量
// 预算。混用它们正是过去"设一个 max_assets 就以为控制了所有引擎请求量"的原因。
func TestSearchOptionsKeepPageSizeAndMaxAssetsApart(t *testing.T) {
	tests := []struct {
		name     string
		opts     SearchOptions
		wantSize int
	}{
		{"page size wins when there is no budget", SearchOptions{PageSize: 7}, 7},
		{"missing page size falls back instead of defaulting per engine", SearchOptions{}, 50},
		{"budget bounds the width", SearchOptions{PageSize: 50, MaxAssets: 3}, 3},
		{"engine limit still applies", SearchOptions{PageSize: 5000}, 1000},
		{"a non-positive width is treated as unset, never sent upstream", SearchOptions{PageSize: -5}, 50},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.opts.EffectivePageSize(50, 1000); got != tc.wantSize {
				t.Fatalf("EffectivePageSize() = %d, want %d", got, tc.wantSize)
			}
		})
	}
	if got := (SearchOptions{}).EffectivePage(); got != 1 {
		t.Fatalf("EffectivePage() = %d, want the first page", got)
	}
	if got := (SearchOptions{Page: 4}).EffectivePage(); got != 4 {
		t.Fatalf("EffectivePage() = %d, want the requested page", got)
	}
}

// 没有上游总数时只能说"不知道"，不能说"已经取完"，也不能说"被截断"。
func TestFinishPaginationRefusesToGuessCompleteness(t *testing.T) {
	unknown := &SearchResult{Assets: nil, Pagination: Pagination{Page: 1, PageSize: 50}}
	unknown.FinishPagination()
	if unknown.Pagination.UpstreamTotalKnown || unknown.Pagination.HasMoreKnown {
		t.Fatalf("missing total must stay unknown: %+v", unknown.Pagination)
	}
	if unknown.Pagination.StopReason != StopReasonUnknown {
		t.Fatalf("stop reason = %q, want %q", unknown.Pagination.StopReason, StopReasonUnknown)
	}
	if unknown.Pagination.Truncated {
		t.Fatal("unknown completeness must not be reported as truncation")
	}

	// 上游说总共 2 条，这一页就把 2 条都给了：没有下一页，也没有截断。
	lastPage := &SearchResult{
		Assets: []*model.Asset{{IP: "192.0.2.1"}, {IP: "192.0.2.2"}},
		Pagination: Pagination{
			Page: 1, PageSize: 50, UpstreamTotal: 2, UpstreamTotalKnown: true,
		},
	}
	lastPage.FinishPagination()
	if lastPage.Pagination.HasMore || lastPage.Pagination.Truncated {
		t.Fatalf("a fully returned page must not look truncated: %+v", lastPage.Pagination)
	}
	if lastPage.Pagination.StopReason != StopReasonComplete {
		t.Fatalf("stop reason = %q, want %q", lastPage.Pagination.StopReason, StopReasonComplete)
	}
}

// F5：Quake 过去用 MaxAssets（默认 100）当 size，而 FOFA/Hunter 用 PageSize，
// 同一个请求在不同引擎上抓的条数并不一样。这里钉住 start/size 的来源。
func TestQuakeSearchSendsRequestedPageAndWidth(t *testing.T) {
	var body struct {
		Start int `json:"start"`
		Size  int `json:"size"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":"0","data":[],"meta":{"pagination":{"total":20}}}`))
	}))
	defer server.Close()

	adapter := NewQuakeAdapter("test-key")
	adapter.baseURL = server.URL
	result, err := adapter.Search(context.Background(), `ip:"127.0.0.1"`, SearchOptions{Page: 2, PageSize: 7})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if body.Start != 7 || body.Size != 7 {
		t.Fatalf("upstream got start=%d size=%d, want start=7 size=7 (page 2 x width 7)", body.Start, body.Size)
	}
	if result.Pagination.Page != 2 || result.Pagination.PageSize != 7 {
		t.Fatalf("reported page/page_size = %d/%d, want 2/7", result.Pagination.Page, result.Pagination.PageSize)
	}
	if !result.Pagination.UpstreamTotalKnown || result.Pagination.UpstreamTotal != 20 || !result.Pagination.HasMore {
		t.Fatalf("upstream total must survive: %+v", result.Pagination)
	}
	if result.Pagination.StopReason != StopReasonPageLimit {
		t.Fatalf("stop reason = %q, want %q", result.Pagination.StopReason, StopReasonPageLimit)
	}
}

// ZoomEye 的 pagesize 同样不能来自 MaxAssets。
func TestZoomEyeSearchSendsRequestedPageAndWidth(t *testing.T) {
	var body struct {
		Page     int `json:"page"`
		PageSize int `json:"pagesize"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":60000,"total":20,"data":[]}`))
	}))
	defer server.Close()

	adapter := NewZoomEyeAdapter("test-key")
	adapter.baseURL = server.URL
	_, err := adapter.Search(context.Background(), `ip:"203.0.113.1"`, SearchOptions{Page: 2, PageSize: 7})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if body.Page != 2 || body.PageSize != 7 {
		t.Fatalf("upstream got page=%d pagesize=%d, want page=2 pagesize=7", body.Page, body.PageSize)
	}
}

// 没有显式页宽时，各引擎必须落到同一个默认值，而不是各自默认 100。
func TestSearchWidthDefaultsAndBudgetBoundApplyToUpstream(t *testing.T) {
	tests := []struct {
		name     string
		opts     SearchOptions
		wantSize int
	}{
		{"default width", SearchOptions{}, 50},
		{"budget bounds the requested page", SearchOptions{PageSize: 50, MaxAssets: 3}, 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var body struct {
				Size int `json:"size"`
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewDecoder(r.Body).Decode(&body)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"code":"0","data":[],"meta":{"pagination":{"total":0}}}`))
			}))
			defer server.Close()

			adapter := NewQuakeAdapter("test-key")
			adapter.baseURL = server.URL
			if _, err := adapter.Search(context.Background(), `ip:"127.0.0.1"`, tc.opts); err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if body.Size != tc.wantSize {
				t.Fatalf("upstream size = %d, want %d", body.Size, tc.wantSize)
			}
		})
	}
}

// 空结果页不是"枚举结束"的证据，只是这一页没有数据。
func TestEmptyPageIsNotEvidenceThatEnumerationEnded(t *testing.T) {
	result := &SearchResult{
		Assets: nil,
		Pagination: Pagination{
			Page: 1, PageSize: 50, UpstreamTotal: 1234, UpstreamTotalKnown: true,
		},
	}
	result.FinishPagination()
	if !result.Pagination.HasMore || result.Pagination.StopReason != StopReasonPageLimit {
		t.Fatalf("an empty page that the upstream says has more must not look complete: %+v", result.Pagination)
	}
}
