package icp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pagingUpstream 起一个真的按 pageNum/pageSize 切片的假上游，用来验证跨页
// 行为——只有上游真的翻页，"无重叠、无漏页"才有意义。
func pagingUpstream(t *testing.T, total int) *Client {
	t.Helper()

	records := make([]Record, total)
	for i := range records {
		records[i] = Record{Domain: fmt.Sprintf("site%03d.example.com", i+1), UnitName: "示例科技有限公司"}
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("pageNum"))
		size, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
		if page <= 0 {
			page = 1
		}
		if size <= 0 {
			size = DefaultPageSize
		}
		start := (page - 1) * size
		if start > len(records) {
			start = len(records)
		}
		end := start + size
		if end > len(records) {
			end = len(records)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 200,
			"params": map[string]interface{}{
				"list":  records[start:end],
				"total": len(records),
			},
		})
	}))
	t.Cleanup(server.Close)

	return NewClient(Config{Enabled: true, BaseURL: server.URL})
}

// 一次枚举的每一页都必须带同一个有效 page_size：调用方要用上一页返回的
// page_size 请求下一页，否则会出现重叠或漏页。
func TestPagingEnumeratesWithoutOverlapOrGaps(t *testing.T) {
	client := pagingUpstream(t, 45)

	first, err := client.Search(context.Background(), "example.com", []string{"web"}, 1, 100)
	require.NoError(t, err)
	assert.Equal(t, MaxPageSize, first.PageSize, "超出上限的请求会被 clamp")
	assert.Equal(t, 100, first.RequestedPageSize)
	assert.NotEmpty(t, first.PageSizeNote, "clamp 这件事必须如实告诉调用方")
	require.Len(t, first.Groups[0].Results, MaxPageSize)

	second, err := client.Search(context.Background(), "example.com", []string{"web"}, 2, first.PageSize)
	require.NoError(t, err)
	assert.Equal(t, first.PageSize, second.PageSize, "第二页必须沿用同一个有效 page_size")
	require.Len(t, second.Groups[0].Results, 45-MaxPageSize)

	seen := make(map[string]bool, 45)
	for _, group := range []TypeGroup{first.Groups[0], second.Groups[0]} {
		for _, record := range group.Results {
			require.False(t, seen[record.Domain], "跨页出现重复记录: %s", record.Domain)
			seen[record.Domain] = true
		}
	}
	assert.Len(t, seen, 45, "两页合起来必须覆盖全部 45 条，无重叠也无漏页")
	assert.Equal(t, 45, first.Groups[0].Total, "上游总数要带回来，调用方才能判断还要不要翻页")
}

// 成功空页不等于枚举结束：它可能是上游限流被吞掉的结果，所以状态是
// empty_unverified，而且上游报告的总数不能被抹成 0。
func TestSuccessfulEmptyPageIsUnverifiedNotTheEnd(t *testing.T) {
	client := pagingUpstream(t, 45)

	third, err := client.Search(context.Background(), "example.com", []string{"web"}, 3, MaxPageSize)
	require.NoError(t, err)
	require.Len(t, third.Groups, 1)
	assert.Equal(t, OutcomeEmptyUnverified, third.Groups[0].Outcome)
	assert.Empty(t, third.Groups[0].Results)
	assert.Empty(t, third.Groups[0].Error)
	assert.Equal(t, 45, third.Groups[0].Total, "空页也要保留上游总数，不能当成 0 条")
}

// 旧调用方传 41–100 时只能被 clamp 到当前上限，不能被放大成别的数字。
func TestPageSizeClampIsReportedNotScaled(t *testing.T) {
	client, requests := stubUpstream(t, Config{Enabled: true}, http.StatusOK, okBody)

	result, err := client.Search(context.Background(), "example.com", []string{"web"}, 1, 100)
	require.NoError(t, err)
	assert.Equal(t, 100, result.RequestedPageSize)
	assert.Equal(t, MaxPageSize, result.PageSize)
	assert.Contains(t, result.PageSizeNote, strconv.Itoa(MaxPageSize))
	assert.Equal(t, strconv.Itoa(MaxPageSize), requests.snapshot()[0].URL.Query().Get("pageSize"))

	upper, err := client.Search(context.Background(), "example.com", []string{"web"}, 1, 41)
	require.NoError(t, err)
	assert.Equal(t, MaxPageSize, upper.PageSize, "41 只能收敛到上限，不能放大")
	assert.Equal(t, 41, upper.RequestedPageSize)
}

// 同一次调用里所有类型必须共用同一个有效 page_size，否则多类型翻页会错位。
func TestAllTypesShareOneEffectivePageSize(t *testing.T) {
	client, requests := stubUpstream(t, Config{Enabled: true}, http.StatusOK, okBody)

	_, err := client.Search(context.Background(), "example.com", []string{"app", "web", "mapp"}, 1, 100)
	require.NoError(t, err)

	snapshot := requests.snapshot()
	require.Len(t, snapshot, 3)
	for _, request := range snapshot {
		assert.Equal(t, strconv.Itoa(MaxPageSize), request.URL.Query().Get("pageSize"), "%s 用了别的页宽", request.URL.Path)
	}
}
