package github

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

// RateLimitResource 是一个资源类别的额度。
type RateLimitResource struct {
	Resource  string    `json:"resource"`
	Limit     int       `json:"limit"`
	Remaining int       `json:"remaining"`
	Used      int       `json:"used"`
	Reset     time.Time `json:"reset,omitempty"`
}

// RateLimitStatus 是一次额度查询的结果。配额按账号算，所以这份数据回答的是"还要
// 等多久、哪个资源先恢复"，不是"换哪把 token"。
type RateLimitStatus struct {
	Outcome      Outcome             `json:"outcome"`
	Message      string              `json:"message,omitempty"`
	CredentialID string              `json:"credential_id,omitempty"`
	Attempted    []string            `json:"attempted_credentials,omitempty"`
	Resources    []RateLimitResource `json:"resources"`
}

// RateLimit 读取 GET /rate_limit。这个端点本身不消耗搜索配额（它属于 core 桶），
// 所以调用它来回答"现在还能不能搜"是安全的。
//
// 与 Search 一样：失败通过 Result 词汇交回去，error 只留给调用方式不对。
func (c *Client) RateLimit(ctx context.Context) (RateLimitStatus, error) {
	if c == nil {
		return RateLimitStatus{}, errors.New("github client is nil")
	}
	status := RateLimitStatus{Outcome: OutcomeSucceeded, Resources: []RateLimitResource{}, Attempted: []string{}}
	candidates := c.candidates(false)
	if len(candidates) == 0 {
		outcome, message, _ := c.exhausted(ChannelCommits)
		status.Outcome = outcome
		status.Message = message
		return status, nil
	}
	for index, token := range candidates {
		response, err := c.do(ctx, "/rate_limit", nil, token, "application/vnd.github+json")
		status.Attempted = append(status.Attempted, credentialIDOf(token))
		if err != nil {
			status.Outcome, status.Message = transportOutcome(err)
			return status, nil
		}
		outcome, kind, message, retryAfter := c.outcomeFor(response)
		if outcome != OutcomeSucceeded {
			c.noteFailure(response.credential, kind, message, retryAfter)
			status.Outcome = outcome
			status.Message = message
			if kind == engine.FailureInvalidCredential && index+1 < len(candidates) {
				continue
			}
			return status, nil
		}
		if err := status.decode(response.body); err != nil {
			status.Outcome = OutcomeUpstreamError
			status.Message = "GitHub answered 200 but the rate-limit payload could not be read: " + err.Error()
			return status, nil
		}
		status.Outcome = OutcomeSucceeded
		status.Message = ""
		status.CredentialID = response.credential
		return status, nil
	}
	return status, nil
}

func (s *RateLimitStatus) decode(body []byte) error {
	var payload struct {
		Resources map[string]struct {
			Limit     int   `json:"limit"`
			Remaining int   `json:"remaining"`
			Used      int   `json:"used"`
			Reset     int64 `json:"reset"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return errors.New("response is not the documented rate-limit payload")
	}
	resources := make([]RateLimitResource, 0, len(payload.Resources))
	for name, quota := range payload.Resources {
		resource := RateLimitResource{
			Resource:  name,
			Limit:     quota.Limit,
			Remaining: quota.Remaining,
			Used:      quota.Used,
		}
		if quota.Reset > 0 {
			resource.Reset = time.Unix(quota.Reset, 0)
		}
		resources = append(resources, resource)
	}
	sort.Slice(resources, func(i, j int) bool { return resources[i].Resource < resources[j].Resource })
	s.Resources = resources
	return nil
}
