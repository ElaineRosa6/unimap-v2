package skill_test

import (
	"context"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/dork"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDorkSkillMetadata(t *testing.T) {
	target := skill.NewDorkSkill(nil)
	assert.Equal(t, "list_dorks", target.Name())
	assert.True(t, target.IsEnabled())
	assert.Contains(t, target.GetSchema().Description, "never sends a search request")
	// 描述里必须写明边界，否则调用方会把"给了模板"当成"搜过了"。
	assert.Contains(t, target.Description(), "inconclusive")
	assert.Contains(t, target.Description(), "not copied into the repository")
	// 定向查询的用法必须写在描述里：调用方拿具体资产当 target，而不是品牌词。
	assert.Contains(t, target.Description(), "targeted")
	assert.Contains(t, target.Description(), "brand")
}

// 没给 target 时下发模板原文：占位符保持原样，七个分组都在。
func TestDorkSkillHandsOutRawTemplatesWithoutATarget(t *testing.T) {
	result, err := skill.NewDorkSkill(nil).Execute(context.Background(), nil)
	require.NoError(t, err)

	listing, ok := result.(dork.Listing)
	require.True(t, ok, "the tool must return a dork.Listing")
	assert.Empty(t, listing.Target)
	assert.Equal(t, len(dork.DefaultCorpus()), listing.Total)
	require.Len(t, listing.Groups, len(dork.Groups()))
	assert.NotEmpty(t, listing.HowToRun)
	assert.NotEmpty(t, listing.Caveat)
}

func TestDorkSkillRendersForATargetAndFiltersByGroup(t *testing.T) {
	result, err := skill.NewDorkSkill(nil).Execute(context.Background(), map[string]interface{}{
		"target":  "example.com",
		"groups":  []interface{}{"login"},
		"channel": "web",
	})
	require.NoError(t, err)

	listing := result.(dork.Listing)
	assert.Equal(t, "example.com", listing.Target)
	assert.Equal(t, "web", listing.Channel)
	require.Len(t, listing.Groups, 1)
	assert.Equal(t, dork.GroupLogin, listing.Groups[0].Group)
	assert.Equal(t, len(listing.Groups[0].Templates), listing.Total)
	for _, entry := range listing.Groups[0].Templates {
		assert.Contains(t, entry.Query, "example.com")
		assert.NotContains(t, entry.Query, dork.Placeholder)
		assert.Equal(t, dork.ChannelWeb, entry.Channel)
	}
}

func TestDorkSkillOnlyReturnsTheRequestedChannel(t *testing.T) {
	result, err := skill.NewDorkSkill(nil).Execute(context.Background(), map[string]interface{}{"channel": "github"})
	require.NoError(t, err)
	listing := result.(dork.Listing)
	require.NotEmpty(t, listing.Groups)
	for _, group := range listing.Groups {
		for _, entry := range group.Templates {
			assert.Equal(t, dork.ChannelGitHub, entry.Channel)
		}
	}
}

func TestDorkSkillRejectsBadFiltersAndUnsafeTargets(t *testing.T) {
	cases := []map[string]interface{}{
		{"groups": []interface{}{"nope"}},
		{"channel": "ftp"},
		{"target": "example.com\" OR site:evil.test"},
		{"target": "{target}"},
	}
	for _, params := range cases {
		_, err := skill.NewDorkSkill(nil).Execute(context.Background(), params)
		require.Error(t, err)
		var skillErr *skill.SkillError
		require.ErrorAs(t, err, &skillErr)
		assert.Equal(t, "INVALID_PARAMETER", skillErr.Code)
	}
}

// 内置语料必须能过它自己的校验，否则工具会在第一次调用时才暴露问题。
func TestDorkSkillFallsBackToTheBuiltInCorpus(t *testing.T) {
	require.NoError(t, dork.Validate(dork.DefaultCorpus()))
	result, err := skill.NewDorkSkill([]dork.Template{}).Execute(context.Background(), nil)
	require.NoError(t, err)
	assert.Equal(t, len(dork.DefaultCorpus()), result.(dork.Listing).Total)
}
