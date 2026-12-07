package processor

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
)

func titledAsset(ip, title string) model.UnifiedAsset {
	return model.UnifiedAsset{IP: ip, Title: title}
}

func TestAssessKeywordConfidenceRanksByUniqueIPsAndTitleHits(t *testing.T) {
	cases := []struct {
		name      string
		assets    []model.UnifiedAsset
		wantLevel string
	}{
		{
			name: "多个 IP 且标题普遍命中",
			assets: []model.UnifiedAsset{
				titledAsset("192.0.2.1", "正元智慧一卡通"),
				titledAsset("192.0.2.2", "正元智慧一卡通登录"),
				titledAsset("192.0.2.3", "正元智慧"),
			},
			wantLevel: KeywordConfidenceHigh,
		},
		{
			name: "两个 IP 一半标题命中",
			assets: []model.UnifiedAsset{
				titledAsset("192.0.2.1", "正元智慧"),
				titledAsset("192.0.2.2", "Welcome to nginx"),
			},
			wantLevel: KeywordConfidenceMedium,
		},
		{
			name: "同一个 IP 上的多次命中",
			assets: []model.UnifiedAsset{
				titledAsset("192.0.2.1", "正元智慧"),
				titledAsset("192.0.2.1", "正元智慧 登录"),
			},
			wantLevel: KeywordConfidenceLow,
		},
		{
			name: "很多 IP 但标题都不含关键词",
			assets: []model.UnifiedAsset{
				titledAsset("192.0.2.1", "Welcome"),
				titledAsset("192.0.2.2", "Index of /"),
				titledAsset("192.0.2.3", "Apache"),
				titledAsset("192.0.2.4", "nginx"),
			},
			wantLevel: KeywordConfidenceLow,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := AssessKeywordConfidence("正元智慧", tc.assets)
			assert.Equal(t, tc.wantLevel, got.Level)
			assert.NotEmpty(t, got.Reason, "判定要给出理由，不能只给档位")
			assert.Equal(t, len(tc.assets), got.TotalAssets)
		})
	}
}

// 空结果不能被报成"没问题"：模糊查询返回空，既可能是目标不存在，也可能是关键词
// 被索引切分掉了。
func TestAssessKeywordConfidenceDoesNotCallEmptyResultsFine(t *testing.T) {
	got := AssessKeywordConfidence("正元智慧", nil)

	assert.Equal(t, KeywordConfidenceLow, got.Level)
	assert.Contains(t, got.Reason, "不能读成")
}

func TestAssessKeywordConfidenceCountsTitlesCeilings(t *testing.T) {
	assets := []model.UnifiedAsset{
		titledAsset("192.0.2.1", "正元智慧"),
		titledAsset("192.0.2.2", "正元智慧"),
		titledAsset("192.0.2.3", ""),
	}

	got := AssessKeywordConfidence("正元智慧", assets)

	assert.Equal(t, 3, got.UniqueIPs)
	// 没有标题的那条既不算命中也不算分母：拿空标题当"没命中"会把比例稀释，
	// 拿它当命中又会让比例虚高。
	assert.InDelta(t, 1.0, got.TitleHitRatio, 0.001)
	assert.Equal(t, KeywordConfidenceHigh, got.Level)
}

func TestIsFuzzyKeywordQuery(t *testing.T) {
	fuzzy := []string{"正元智慧", `"campus card"`, "nginx"}
	fields := []string{
		`body="一卡通"`,
		`title="login" && port="443"`,
		`ip:"127.0.0.1"`,
		"nginx country:JP",
		"app=nginx",
		"",
	}

	for _, query := range fuzzy {
		assert.True(t, IsFuzzyKeywordQuery(query), "%q 应该算模糊关键词查询", query)
	}
	for _, query := range fields {
		assert.False(t, IsFuzzyKeywordQuery(query), "%q 不该算模糊关键词查询", query)
	}
}
