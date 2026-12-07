package recon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// uncertaintyKindOf 找到 run 顶层不确定项里第一条匹配阶段的条目；没有就返回零值。
func uncertaintyKindOf(run *RunResult, stage StageName) (Uncertainty, bool) {
	for _, entry := range run.Uncertain {
		if entry.Stage == stage {
			return entry, true
		}
	}
	return Uncertainty{}, false
}

// hasUncertaintyKind 找到第一条匹配 kind 的不确定项。
func hasUncertaintyKind(entries []Uncertainty, kind UncertaintyKind) (Uncertainty, bool) {
	for _, entry := range entries {
		if entry.Kind == kind {
			return entry, true
		}
	}
	return Uncertainty{}, false
}

// TestEngineCredentialKindsReachUncertainty 引擎适配器的凭据结论必须原样到达
// 不确定项的 kind：调用方（AI）按它决定"换 Key / 升档位 / 等退避"，不应该
// 再去解析错误文案。
func TestEngineCredentialKindsReachUncertainty(t *testing.T) {
	service, _, engines, _, _ := newTestService(t, Options{})
	engines.errs["fofa"] = assert.AnError
	engines.errorKinds["fofa"] = "invalid_credential"
	engines.errs["quake"] = assert.AnError
	engines.errorKinds["quake"] = "forbidden"

	run, err := service.Run(context.Background(), Request{RootDomains: []string{"example.com"}, Engines: []string{"fofa", "quake"}})
	require.NoError(t, err)

	fofa, ok := uncertaintyKindOf(run, StageEngines)
	require.True(t, ok)
	// 两条引擎谁先记进不确定项取决于遍历顺序，按 kind 断言而不是按下标。
	kinds := map[UncertaintyKind]bool{}
	for _, entry := range run.Uncertain {
		if entry.Stage == StageEngines {
			kinds[entry.Kind] = true
		}
	}
	assert.True(t, kinds[UncertainInvalidCredential], "invalid_credential 必须到达 kind，实际 %v", fofa.Kind)
	assert.True(t, kinds[UncertainAuthForbidden], "forbidden 必须到达 kind")
}

// TestUncertaintyKindsForBudgetAndEmptiness 抽查两类高频场景的 kind：候选上限
// 截断是 budget_exhausted（带样本），subfinder 空结果是 unverified_empty。
// 文案可以改，kind 是契约。
func TestUncertaintyKindsForBudgetAndEmptiness(t *testing.T) {
	t.Run("candidates cap is budget_exhausted with sample", func(t *testing.T) {
		limits := DefaultLimits()
		limits.MaxCandidates = 3
		service, _, _, resolver, _ := newTestService(t, Options{Limits: limits})
		resolver.hosts["example.com"] = []string{"203.0.113.10"}
		subfinder := &fakeSubfinder{available: true, names: map[string][]string{
			"example.com": {"a.example.com", "b.example.com", "c.example.com", "d.example.com", "e.example.com"},
		}, errs: map[string]error{}}
		dnsx := &fakeDNSX{available: true, resolved: map[string][]string{}}
		service.subfinder = subfinder
		service.dnsx = dnsx

		run, err := service.Run(context.Background(), Request{RootDomains: []string{"example.com"}})
		require.NoError(t, err)
		entry, ok := uncertaintyKindOf(run, StageDNS)
		require.True(t, ok, "候选上限截断必须进不确定项")
		assert.Equal(t, UncertainBudgetExhausted, entry.Kind)
		assert.Contains(t, entry.Detail, "recon budget exhausted")
		// 已接受的候选仍会交给 dnsx，全空结果是第二条 unverified_empty，
		// 那条才带 Count 与样本。
		empty, ok := hasUncertaintyKind(run.Uncertain, UncertainUnverifiedEmpty)
		require.True(t, ok, "dnsx 全空要单独成条，实际 %v", run.Uncertain)
		// 根域本身占一个候选位，MaxCandidates=3 时 subfinder 只接受了 2 个子域。
		assert.Equal(t, 2, empty.Count)
		assert.NotEmpty(t, empty.Sample)
	})

	t.Run("subfinder empty is unverified_empty", func(t *testing.T) {
		service, _, _, resolver, _ := newTestService(t, Options{})
		resolver.hosts["example.com"] = []string{"203.0.113.10"}
		subfinder := &fakeSubfinder{available: true, names: map[string][]string{
			"example.com": {},
		}, errs: map[string]error{}}
		service.subfinder = subfinder

		run, err := service.Run(context.Background(), Request{RootDomains: []string{"example.com"}})
		require.NoError(t, err)
		entry, ok := uncertaintyKindOf(run, StageDNS)
		require.True(t, ok)
		assert.Equal(t, UncertainUnverifiedEmpty, entry.Kind)
	})
}

// TestNextStepsSuggestFollowUps next_steps 是给调用方（AI）的建议动作：截断指向
// 抬上限、DNS-only 资产指向可达性检查（并写明那是主动探测）、needs_resolution
// 指向企业数据通道。
func TestNextStepsSuggestFollowUps(t *testing.T) {
	t.Run("truncated run suggests raising limits", func(t *testing.T) {
		limits := DefaultLimits()
		limits.MaxEngineSearches = 1
		limits.MaxSubjects = 2
		service, _, engines, _, _ := newTestService(t, Options{Limits: limits})
		engines.assets["fofa"] = []Asset{
			{IP: "203.0.113.10", Port: 443, Protocol: "https", Source: "fofa"},
			{IP: "203.0.113.11", Port: 80, Protocol: "http", Source: "fofa"},
		}

		// 两个根域挤一个引擎查询额度：第二个域名的查询发不出去，truncated=true。
		//（子域会被 NormalizeRootDomain 归一回同一个根域，这里必须是两个根。）
		run, err := service.Run(context.Background(), Request{
			RootDomains: []string{"a.com", "b.com"}, Engines: []string{"fofa"},
		})
		require.NoError(t, err)
		assert.True(t, run.Truncated)
		require.NotEmpty(t, run.NextSteps)
		assert.Contains(t, run.NextSteps[0], "truncated=true")
	})

	t.Run("dns-only assets point at reachability with the active-probe caveat", func(t *testing.T) {
		service, _, _, resolver, _ := newTestService(t, Options{})
		resolver.hosts["example.com"] = []string{"203.0.113.10"}

		run, err := service.Run(context.Background(), Request{RootDomains: []string{"example.com"}})
		require.NoError(t, err)
		require.NotEmpty(t, run.Assets)
		var found bool
		for _, step := range run.NextSteps {
			if strings.Contains(step, "check_reachability") {
				found = true
				assert.Contains(t, step, "real DNS and HTTP probes", "建议里必须说清这是主动探测")
			}
		}
		assert.True(t, found, "DNS-only 资产要指向可达性检查，next_steps=%v", run.NextSteps)
	})

	t.Run("needs_resolution points at the company-data channel", func(t *testing.T) {
		service, _, _, _, _ := newTestService(t, Options{})

		run, err := service.Run(context.Background(), Request{Keyword: "腾讯"})
		require.NoError(t, err)
		require.NotEmpty(t, run.Subjects)
		assert.Equal(t, SubjectNeedsResolution, run.Subjects[0].Status)
		var found bool
		for _, step := range run.NextSteps {
			if strings.Contains(step, "needs_resolution") {
				found = true
				assert.Contains(t, step, "company-data channel")
			}
		}
		assert.True(t, found, "needs_resolution 要指向企业数据通道，next_steps=%v", run.NextSteps)
	})

	t.Run("clean run has no suggestions", func(t *testing.T) {
		service, _, engines, _, _ := newTestService(t, Options{})
		// 不配 resolver：DNS 阶段跳过，资产全部来自引擎（带端口），没有 DNS-only
		// 资产——那种资产给可达性建议是正确行为，见上一个用例。
		engines.assets["fofa"] = []Asset{{IP: "203.0.113.10", Port: 443, Protocol: "https", Source: "fofa"}}

		run, err := service.Run(context.Background(), Request{RootDomains: []string{"example.com"}, Engines: []string{"fofa"}})
		require.NoError(t, err)
		assert.False(t, run.Truncated)
		assert.Empty(t, run.NextSteps, "一切正常时不要给建议，next_steps=%v", run.NextSteps)
	})
}

// TestDescribeBatchCapsSample 批量证据的 Query 只带数量与样本，不带完整清单。
func TestDescribeBatchCapsSample(t *testing.T) {
	small := []string{"a.example.com", "b.example.com"}
	assert.Equal(t, "2 host(s): a.example.com, b.example.com", describeBatch(small))

	big := []string{"h1", "h2", "h3", "h4", "h5", "h6", "h7"}
	got := describeBatch(big)
	assert.Contains(t, got, "7 host(s)")
	assert.Contains(t, got, "h1, h2, h3, h4, h5")
	assert.Contains(t, got, "+2 more")
	assert.NotContains(t, got, "h6", "省略部分不能混进样本")
}

// TestStoreSaveArtifact 完整清单落盘：文件在运行记录旁的 artifacts/<runID>/ 下，
// 内容一行一条；名字带路径分隔符要拒绝。
func TestStoreSaveArtifact(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "results"))
	require.NotNil(t, store)

	path, err := store.SaveArtifact("run-1", "dnsx-unresolved-hosts", []string{"a.example.com", "b.example.com"})
	require.NoError(t, err)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "a.example.com\nb.example.com\n", string(content))
	assert.Contains(t, path, filepath.Join("artifacts", "run-1"))

	_, err = store.SaveArtifact("run-1", "../escape", nil)
	assert.Error(t, err, "带路径分隔符的名字要拒绝")

	_, err = NewStore("").SaveArtifact("run-1", "list", nil)
	assert.Error(t, err, "没有配置持久化目录时不能落盘")
}
