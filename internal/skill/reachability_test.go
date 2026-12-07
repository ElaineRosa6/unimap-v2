package skill_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/reachability"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reachabilityProberSpy 记录技能交给探测器的域名，并回一份固定结果。
type reachabilityProberSpy struct {
	domains []string
	calls   int
	results []reachability.Result
	// limits 由测试按需设置；留零值时技能用内置默认值。
	limits reachability.Limits
}

func (s *reachabilityProberSpy) CheckAll(_ context.Context, domains []string) []reachability.Result {
	s.calls++
	s.domains = domains
	return s.results
}

// Limits 回探测器的算力边界。没被测试覆盖的项留零值，由技能的默认值兜底。
func (s *reachabilityProberSpy) Limits() reachability.Limits {
	limits := reachability.Limits{
		Timeout:     reachability.DefaultTimeout,
		Concurrency: reachability.DefaultConcurrency,
		MaxDomains:  reachability.MaxDomains,
	}
	if s.limits.MaxDomains > 0 {
		limits.MaxDomains = s.limits.MaxDomains
	}
	return limits
}

func TestReachabilitySkillPassesDomainsThrough(t *testing.T) {
	spy := &reachabilityProberSpy{results: []reachability.Result{
		{Domain: "vpn.example.com", Resolved: true, Reachable: true, Grade: reachability.GradePublic, PageKind: reachability.PageLogin, Tags: []reachability.Tag{{Name: "sensitive_business", Reason: "域名含 \"vpn\""}}},
		{Domain: "gone.example.com", Grade: reachability.GradeUnresolved, PageKind: reachability.PageUnknown, Error: "no such host"},
	}}
	reachabilitySkill := skill.NewReachabilitySkill(spy)

	output, err := reachabilitySkill.Execute(context.Background(), map[string]interface{}{
		"domains": []interface{}{"vpn.example.com", "gone.example.com"},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"vpn.example.com", "gone.example.com"}, spy.domains)

	report, ok := output.(reachability.Report)
	require.True(t, ok, "技能应当返回探测汇总，实际 %T", output)
	assert.Equal(t, 2, report.Checked)
	assert.Equal(t, 1, report.Counts["public"])
	assert.Equal(t, 1, report.Counts["unresolved"])
	assert.Equal(t, 0, report.Counts["unreachable"], "没有出现的分级也要以 0 出现")
	assert.Equal(t, []string{"vpn.example.com"}, report.Priority)
	assert.Len(t, report.Results, 2)
}

func TestReachabilitySkillRejectsBadInput(t *testing.T) {
	cases := []struct {
		name     string
		params   map[string]interface{}
		wantCode string
	}{
		{name: "没有 domains", params: map[string]interface{}{}, wantCode: "MISSING_PARAMETER"},
		{name: "domains 不是数组", params: map[string]interface{}{"domains": "vpn.example.com"}, wantCode: "MISSING_PARAMETER"},
		{name: "超过单次上限", params: map[string]interface{}{"domains": tooManyDomains()}, wantCode: "INVALID_PARAMETER"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			spy := &reachabilityProberSpy{}
			_, err := skill.NewReachabilitySkill(spy).Execute(context.Background(), testCase.params)

			var skillErr *skill.SkillError
			require.ErrorAs(t, err, &skillErr)
			assert.Equal(t, testCase.wantCode, skillErr.Code)
			assert.Zero(t, spy.calls, "输入不合法时不该发任何探测请求")
		})
	}
}

func TestReachabilitySkillWithoutProber(t *testing.T) {
	_, err := skill.NewReachabilitySkill(nil).Execute(context.Background(), map[string]interface{}{
		"domains": []interface{}{"vpn.example.com"},
	})

	var skillErr *skill.SkillError
	require.ErrorAs(t, err, &skillErr)
	assert.Equal(t, "REACHABILITY_UNAVAILABLE", skillErr.Code)
}

func TestReachabilitySkillSchemaMatchesBehaviour(t *testing.T) {
	reachabilitySkill := skill.NewReachabilitySkill(&reachabilityProberSpy{})

	assert.Equal(t, "check_reachability", reachabilitySkill.Name())
	assert.True(t, reachabilitySkill.IsEnabled())
	assert.NotEmpty(t, reachabilitySkill.Description())

	schema := reachabilitySkill.GetSchema()
	require.NotEmpty(t, schema.Parameters)
	assert.Equal(t, "domains", schema.Parameters[0].Name)
	assert.True(t, schema.Parameters[0].Required)

	// 上限写进 schema 描述，模型才知道一次最多能塞多少；数量本身来自包常量。
	assert.Contains(t, schema.Parameters[0].Description, fmt.Sprintf("%d", reachability.MaxDomains))
}

func tooManyDomains() []interface{} {
	domains := make([]interface{}, 0, reachability.MaxDomains+1)
	for index := 0; index <= reachability.MaxDomains; index++ {
		domains = append(domains, fmt.Sprintf("host-%d.example.com", index))
	}
	return domains
}
