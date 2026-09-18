package skill_test

import (
	"context"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// quotaDenySpy 模拟配额耗尽：它必须让调用在到达引擎之前就被拒。
type quotaDenySpy struct {
	checked []string
	reason  string
}

func (s *quotaDenySpy) CheckQuota(engineName string) (bool, string) {
	s.checked = append(s.checked, engineName)
	return false, s.reason
}

func (s *quotaDenySpy) GetQuotaStatus(context.Context, string) (map[string]interface{}, error) {
	return map[string]interface{}{}, nil
}

func TestQuerySkillShortCircuitsOnExhaustedQuota(t *testing.T) {
	queryService := &queryServiceSpy{}
	denied := &quotaDenySpy{reason: "daily quota exhausted for test"}

	_, err := skill.NewQuerySkill(queryService, denied).Execute(context.Background(), map[string]interface{}{
		"queries": map[string]interface{}{"fofa": "title=login"},
	})

	require.Error(t, err)
	var skillErr *skill.SkillError
	require.ErrorAs(t, err, &skillErr)
	assert.Equal(t, "QUOTA_EXCEEDED", skillErr.Code)
	assert.Contains(t, skillErr.Message, "daily quota exhausted for test")
	assert.Equal(t, []string{"fofa"}, denied.checked)
	assert.Zero(t, queryService.nativeCalls, "配额短路必须在到达引擎 facade 之前发生")
}

// 参数类型写错不能变成 panic 或半个请求：技能要么按缺省值处理，要么明确报错。
func TestSkillsHandleWrongParameterTypesWithoutPanicking(t *testing.T) {
	t.Run("icp types given as a string falls back to the default type", func(t *testing.T) {
		spy := &icpSearcherSpy{result: newSearchResult()}

		_, err := skill.NewICPSkill(spy).Execute(context.Background(), map[string]interface{}{
			"search": "example.com",
			"types":  "web",
		})

		require.NoError(t, err)
		assert.Empty(t, spy.types, "非数组的 types 应被忽略并走默认类型")
	})

	t.Run("query_assets without parameters reports a missing parameter", func(t *testing.T) {
		queryService := &queryServiceSpy{}

		_, err := skill.NewQuerySkill(queryService, &quotaSpy{}).Execute(context.Background(), nil)

		require.Error(t, err)
		var skillErr *skill.SkillError
		require.ErrorAs(t, err, &skillErr)
		assert.Equal(t, "MISSING_PARAMETER", skillErr.Code)
		assert.Zero(t, queryService.nativeCalls)
	})
}
