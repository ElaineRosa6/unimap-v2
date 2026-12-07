package runtime

import (
	"path/filepath"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/evidence"
	"github.com/ElaineRosa6/unimap-v2/internal/github"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 线索库的落点由配置决定：持久化目录下的 evidence 子目录。没有配置就返回 nil，
// 而不是悄悄写到进程当前目录。
func TestBuildEvidenceStoreFollowsThePersistenceDirectory(t *testing.T) {
	directory := t.TempDir()
	cfg := &config.Config{}
	cfg.Persistence.Directory = directory
	cfg.Persistence.RetentionDays = 7
	cfg.Persistence.MaxRecords = 50

	store := BuildEvidenceStore(cfg)
	require.NotNil(t, store)
	assert.Equal(t, filepath.Join(directory, "evidence", evidence.FileName), store.Path())

	assert.Nil(t, BuildEvidenceStore(nil))
	assert.Nil(t, BuildEvidenceStore(&config.Config{}), "without a persistence directory there is nowhere to write")
}

// dork 语料不依赖任何凭据，所以永远注册；回填要落盘，只有拿到线索库才注册。
func TestBuildSkillRegistryRegistersSearchTools(t *testing.T) {
	withoutStore := BuildSkillRegistry(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	assert.Contains(t, withoutStore.List(), "list_dorks")
	assert.NotContains(t, withoutStore.List(), "record_search_evidence")

	withStore := BuildSkillRegistry(nil, nil, nil, nil, nil, nil, nil, evidence.NewStore(t.TempDir(), 30, 1000), nil, nil)
	assert.Contains(t, withStore.List(), "list_dorks")
	assert.Contains(t, withStore.List(), "record_search_evidence")
}

// BuildEvidenceStore 在没配持久化目录时返回一个 nil *evidence.Store。装配处直接把它
// 传进来的话，"没有线索库"必须仍然读成没有线索库——曾经这里收的是接口，nil 指针被
// 包成非 nil 接口，于是回填工具照样注册，读它生效上限时还会直接崩。
func TestBuildSkillRegistryTreatsANilStoreAsNoStore(t *testing.T) {
	var missing *evidence.Store
	assert.Nil(t, missing)

	registry := BuildSkillRegistry(nil, nil, nil, nil, nil, nil, nil, missing, nil, nil)
	assert.NotContains(t, registry.List(), "record_search_evidence",
		"没有线索库时不能注册回填工具，工具列表里不该出现必然报错的假选项")
	assert.Contains(t, registry.List(), "list_dorks")
}

// GitHub 两个工具按配置开关注册；"有没有凭据"不是条件——五条通道里四条匿名可用，
// 匿名的结果只覆盖公开资源，但那仍然是真结果。
func TestBuildSkillRegistryRegistersGitHubToolsWhenEnabled(t *testing.T) {
	disabled := BuildSkillRegistry(nil, nil, nil, nil, github.NewClient(github.Config{}, nil), nil, nil, nil, nil, nil)
	assert.NotContains(t, disabled.List(), "search_github")
	assert.NotContains(t, disabled.List(), "github_rate_limit")

	anonymous := BuildSkillRegistry(nil, nil, nil, nil, github.NewClient(github.Config{Enabled: true}, nil), nil, nil, nil, nil, nil)
	assert.Contains(t, anonymous.List(), "search_github", "没有凭据也要注册：匿名搜索是真能力")
	assert.Contains(t, anonymous.List(), "github_rate_limit")

	authenticated := BuildSkillRegistry(nil, nil, nil, nil, github.NewClient(github.Config{Enabled: true}, []github.Token{{ID: "github#probe", Value: "v"}}), nil, nil, nil, nil, nil)
	assert.Contains(t, authenticated.List(), "search_github")
}
