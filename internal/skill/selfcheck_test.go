package skill_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/health"
	"github.com/ElaineRosa6/unimap-v2/internal/selfcheck"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// selfCheckSnapshot 是一份固定的本地事实：技能只负责把它交给自检，判定在
// internal/selfcheck 里做。
func selfCheckSnapshot() selfcheck.Snapshot {
	return selfcheck.Snapshot{
		Now:        time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC),
		ConfigPath: "configs/config.yaml",
		Integrations: []selfcheck.Integration{
			{Name: "fofa", Enabled: true, CredentialSlots: 1, Registered: true, Authenticated: true},
		},
		Credentials: []selfcheck.Credential{{Integration: "fofa", ID: "fofa#legacy", Usable: true}},
		Skills:      []string{"self_check"},
		PDTools:     health.Component{State: health.StateDisabled, Detail: "no PD tool is enabled in the pdtools configuration"},
		Endpoints: []selfcheck.Endpoint{
			{Integration: "fofa", URL: "https://fofa.info", Valid: true, Note: "地址语法在本地检查通过"},
		},
	}
}

// selfCheckSource 让其它契约用例也能拿到同一份固定事实。
func selfCheckSource(context.Context) selfcheck.Snapshot { return selfCheckSnapshot() }

// 技能返回的报告必须与 CLI 用的是同一次判定：判据是同一份 Snapshot 得到同一份
// JSON，而不是"看起来差不多"。
func TestSelfCheckSkillReturnsTheSameReportAsTheCLI(t *testing.T) {
	result, err := skill.NewSelfCheckSkill(selfCheckSource).Execute(context.Background(), map[string]interface{}{})
	require.NoError(t, err)
	report, ok := result.(selfcheck.Report)
	require.True(t, ok, "self_check 必须返回 selfcheck.Report")

	fromSkill, err := json.Marshal(report)
	require.NoError(t, err)
	expected, err := json.Marshal(selfcheck.Collect(selfCheckSnapshot()))
	require.NoError(t, err)
	assert.JSONEq(t, string(expected), string(fromSkill))

	// 这个用例里没有 MCP 会话，宿主层因此只能是 unverified——不许写成通过。
	assert.Equal(t, health.StateUnverified, selfCheckItemState(t, report, selfcheck.ItemHostSession))
}

func TestSelfCheckSkillTakesNoParametersAndIsAlwaysEnabled(t *testing.T) {
	target := skill.NewSelfCheckSkill(selfCheckSource)

	assert.Empty(t, target.GetSchema().Parameters, "自检没有参数：给它参数只会让'缺什么'变成猜测")
	assert.True(t, target.IsEnabled())
	require.NotEmpty(t, skill.DescribeSkill(target).OutputSchema)
}

func TestSelfCheckSkillWithoutASourceFailsLoudly(t *testing.T) {
	_, err := skill.NewSelfCheckSkill(nil).Execute(context.Background(), nil)
	require.Error(t, err)

	var skillErr *skill.SkillError
	require.ErrorAs(t, err, &skillErr)
	assert.Equal(t, "SELF_CHECK_UNAVAILABLE", skillErr.Code)
}

func selfCheckItemState(t *testing.T, report selfcheck.Report, name string) health.State {
	t.Helper()
	for _, item := range report.Items {
		if item.Name == name {
			return item.State
		}
	}
	t.Fatalf("report has no item %q", name)
	return ""
}
