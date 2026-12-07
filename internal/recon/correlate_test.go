package recon

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 关联推断必须给置信度、写清依据，并且明说它不是事实。
func TestCorrelateProducesScoredRelationsWithCaveats(t *testing.T) {
	assets := []Asset{
		{Key: "203.0.113.1:443", Cert: "cert-abc", Icon: "icon-xyz", Title: "腾讯云控制台登录入口"},
		{Key: "203.0.113.2:443", Cert: "cert-abc", Icon: "icon-xyz", Title: "腾讯云控制台登录入口"},
		{Key: "203.0.113.3:443", Cert: "cert-abc"},
	}
	budget := NewBudget(DefaultLimits(), time.Unix(0, 0))

	relations, err := Correlate(assets, budget, StageCorrelate)
	require.NoError(t, err)

	kinds := map[string][]Relation{}
	for _, relation := range relations {
		kinds[relation.Kind] = append(kinds[relation.Kind], relation)
		require.NotEmpty(t, relation.Basis)
		assert.Contains(t, relation.Caveat, "not a fact")
		assert.Contains(t, relation.Caveat, "does not widen authorized testing scope")
		assert.NotEmpty(t, relation.From)
		assert.NotEmpty(t, relation.To)
	}

	// 三台主机共享同一张证书：星形连接，两条边，都从 key 最小的那条出发。
	require.Len(t, kinds[RelationSameCertificate], 2)
	assert.Equal(t, "203.0.113.1:443", kinds[RelationSameCertificate][0].From)
	assert.Equal(t, "203.0.113.2:443", kinds[RelationSameCertificate][0].To)
	assert.InDelta(t, 0.5, kinds[RelationSameCertificate][0].Confidence, 0.001)

	require.Len(t, kinds[RelationSameIconHash], 1)
	assert.InDelta(t, 0.35, kinds[RelationSameIconHash][0].Confidence, 0.001)

	require.Len(t, kinds[RelationSameTitle], 1)
	assert.InDelta(t, 0.3, kinds[RelationSameTitle][0].Confidence, 0.001)
}

// 通用标题（首页、登录之类）不能参与推断，否则一堆无关资产会被连成一张网。
func TestCorrelateIgnoresGenericTitles(t *testing.T) {
	assets := []Asset{
		{Key: "a:443", Title: "登录"},
		{Key: "b:443", Title: "登录"},
		{Key: "c:443", Title: "首页"},
		{Key: "d:443", Title: "home"},
	}
	relations, err := Correlate(assets, NewBudget(DefaultLimits(), time.Unix(0, 0)), StageCorrelate)
	require.NoError(t, err)
	assert.Empty(t, relations)
}

// 关联关系的条数也受预算约束；到顶时返回已经算出来的部分并报错。
func TestCorrelateStopsAtRelationBudget(t *testing.T) {
	assets := make([]Asset, 0, 6)
	for i := 0; i < 6; i++ {
		assets = append(assets, Asset{Key: string(rune('a'+i)) + ":443", Cert: "shared"})
	}
	budget := NewBudget(Limits{MaxCandidates: 2}, time.Unix(0, 0))

	relations, err := Correlate(assets, budget, StageCorrelate)
	require.ErrorIs(t, err, ErrBudgetExhausted)
	assert.Len(t, relations, 2)
}

// 没有指纹就没有关联：缺少属性不是"疑似相关"。
func TestCorrelateNeedsSharedAttributes(t *testing.T) {
	relations, err := Correlate([]Asset{{Key: "a:443"}, {Key: "b:443"}}, NewBudget(DefaultLimits(), time.Unix(0, 0)), StageCorrelate)
	require.NoError(t, err)
	assert.Empty(t, relations)
}
