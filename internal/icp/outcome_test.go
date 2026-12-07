package icp

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 上游的失败必须能分类，而不是只剩一句文案：调用方要据此决定退避重试、
// 换个关键词，还是等待上游恢复。
func TestGroupOutcomesClassifyUpstreamResponses(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   GroupOutcome
	}{
		{"records returned", http.StatusOK, okBody, OutcomeOK},
		{"successful empty list", http.StatusOK, `{"code":200,"params":{"list":[],"total":0}}`, OutcomeEmptyUnverified},
		{"http too many requests", http.StatusTooManyRequests, `{"message":"slow down"}`, OutcomeRateLimited},
		{"throttled message", http.StatusOK, `{"code":500,"message":"操作过于频繁，请稍后重试"}`, OutcomeRateLimited},
		{"captcha interception", http.StatusOK, `{"code":500,"message":"验证码识别失败"}`, OutcomeRateLimited},
		{"upstream 500", http.StatusInternalServerError, "boom", OutcomeUpstreamError},
		{"business error", http.StatusOK, `{"code":500,"message":"参数错误"}`, OutcomeUpstreamError},
		{"malformed body", http.StatusOK, `not json`, OutcomeUpstreamError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := stubUpstream(t, Config{Enabled: true}, tc.status, tc.body)

			result, err := client.Search(context.Background(), "example.com", []string{"web"}, 1, 5)
			require.NoError(t, err, "单类型失败不是整次调用失败")
			require.Len(t, result.Groups, 1)
			assert.Equal(t, tc.want, result.Groups[0].Outcome)

			if tc.want == OutcomeOK || tc.want == OutcomeEmptyUnverified {
				assert.Empty(t, result.Groups[0].Error)
			} else {
				assert.NotEmpty(t, result.Groups[0].Error, "失败状态要带上游原因")
			}
		})
	}
}

// 超时与取消必须区分开：一个该稍后重试，一个说明调用方自己放弃了。
func TestGroupOutcomesDistinguishTimeoutAndCancellation(t *testing.T) {
	slow := blockUntilClientGivesUp()
	defer slow.Close()

	timedOut, err := NewClient(Config{Enabled: true, BaseURL: slow.URL, Timeout: 1}).
		Search(context.Background(), "qq.com", []string{"web"}, 1, 5)
	require.NoError(t, err)
	assert.Equal(t, OutcomeTimeout, timedOut.Groups[0].Outcome)

	blocked := blockUntilClientGivesUp()
	defer blocked.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()

	canceled, err := NewClient(Config{Enabled: true, BaseURL: blocked.URL, Timeout: 30}).
		Search(ctx, "qq.com", []string{"web"}, 1, 5)
	require.NoError(t, err)
	assert.Equal(t, OutcomeCanceled, canceled.Groups[0].Outcome)
}

// F3 回归：成功的空分组过去被描述成"确定没有匹配"。现在既不能报错，也不能
// 声称已确认，必须落在 empty_unverified 上。
func TestSuccessfulEmptyGroupIsUnverifiedNotDefinitive(t *testing.T) {
	client, _ := stubUpstream(t, Config{Enabled: true}, http.StatusOK, `{"code":200,"params":{"list":[],"total":0}}`)

	result, err := client.Search(context.Background(), "example.com", []string{"web"}, 1, 20)
	require.NoError(t, err)
	require.Len(t, result.Groups, 1)
	assert.Equal(t, OutcomeEmptyUnverified, result.Groups[0].Outcome)
	assert.NotEqual(t, OutcomeOK, result.Groups[0].Outcome, "零条记录不能当成已确认")
	assert.Empty(t, result.Groups[0].Error)
	assert.Zero(t, result.Groups[0].Total)
}
