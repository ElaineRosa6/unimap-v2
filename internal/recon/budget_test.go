package recon

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 决议 §6 的起步值就是默认值：这些数字是小规模试运行的边界，不是性能目标。
func TestDefaultLimitsMatchTheApprovedFirstRunConfiguration(t *testing.T) {
	limits := DefaultLimits()
	assert.Equal(t, 1, limits.MaxSubjects)
	assert.Equal(t, 5, limits.ICTPagesPerSubject)
	// 页宽与起步间隔是实测之后调过的两项：页宽取适配器上限（20 → 40），间隔取
	// 3 秒（20 次/分钟），两者一起把同一个主体的请求次数压到一半。
	assert.Equal(t, 40, limits.ICPPageSize, "页宽取适配器上限：请求次数减半")
	assert.Equal(t, 40, limits.ICPPageSizeMax)
	assert.Equal(t, 20, limits.MaxRootDomains)
	assert.Equal(t, 1000, limits.MaxCandidates)
	assert.Equal(t, 2000, limits.MaxAssets)
	assert.Equal(t, 100, limits.MaxHTTPRequests)
	assert.Equal(t, 20, limits.MaxEngineSearches)
	assert.Equal(t, 1000, limits.MaxDNSLookups)
	assert.Equal(t, 0, limits.MaxRecursionRounds, "第一版不做回灌")
	assert.Equal(t, 600*time.Second, limits.Deadline)
	assert.Equal(t, 3000, limits.ICPMinIntervalMS, "ICP 起步间隔至少 2 秒，且与 20 次/分钟对齐")
}

// 上限只允许被调小：请求里更大的数字会被夹回配置值，不是把配置顶上去。
func TestLimitsNarrowOnlyLowersLimits(t *testing.T) {
	limits := DefaultLimits().Narrow(Request{MaxEngineSearches: 500, MaxAssets: 3})
	assert.Equal(t, 20, limits.MaxEngineSearches, "抬高上限的请求要被夹回")
	assert.Equal(t, 3, limits.MaxAssets)
	assert.Equal(t, 1, limits.MaxSubjects, "默认值本身就只有 1 个主体")

	raised := Limits{MaxSubjects: 5}.Narrow(Request{MaxSubjects: 2})
	assert.Equal(t, 2, raised.MaxSubjects, "比配置值小的请求值生效")
}

// 股权穿透的两个旋钮走两条不同的路：层数可以往上调到部署硬上限，公司数只能往下。
func TestLimitsNarrowEquityKnobs(t *testing.T) {
	assert.Equal(t, 1, DefaultLimits().EquityRounds, "默认只走一层")
	assert.Equal(t, 5, DefaultLimits().MaxEquityCompanies)

	raised := DefaultLimits().Narrow(Request{EquityRounds: 2, MaxEquityCompanies: 3})
	assert.Equal(t, 2, raised.EquityRounds, "层数可以往上调")
	assert.Equal(t, 3, raised.MaxEquityCompanies, "公司数可以往下调")

	clamped := DefaultLimits().Narrow(Request{EquityRounds: 9, MaxEquityCompanies: 500})
	assert.Equal(t, DefaultLimits().EquityRoundsMax, clamped.EquityRounds, "层数最多到部署硬上限")
	assert.Equal(t, DefaultLimits().MaxEquityCompanies, clamped.MaxEquityCompanies, "公司数调不上去")
}

// 超预算要能说清"哪一项、在哪一阶段用完"，而且不能悄悄放行。
func TestBudgetRefusesAndExplainsExhaustion(t *testing.T) {
	budget := NewBudget(DefaultLimits().Narrow(Request{MaxEngineSearches: 2}), time.Unix(0, 0))

	require.NoError(t, budget.Take(BudgetEngineSearches, 1, StageEngines))
	require.NoError(t, budget.Take(BudgetEngineSearches, 1, StageEngines))
	err := budget.Take(BudgetEngineSearches, 1, StageEngines)
	require.ErrorIs(t, err, ErrBudgetExhausted)
	assert.Contains(t, err.Error(), BudgetEngineSearches)

	usage := budget.Usage()
	assert.Equal(t, 2, usage.Used[BudgetEngineSearches])
	require.Len(t, usage.Exhausted, 1)
	assert.Contains(t, usage.Exhausted[0], BudgetEngineSearches)
	assert.True(t, usage.Truncated)
}

// 运行期限到期与预算用尽是两种截断，都要被记下来。
func TestBudgetReportsDeadline(t *testing.T) {
	started := time.Unix(0, 0)
	budget := NewBudget(DefaultLimits().Narrow(Request{DeadlineSeconds: 60}), started)
	assert.False(t, budget.Expired(started.Add(59*time.Second)))
	assert.True(t, budget.Expired(started.Add(60*time.Second)))
	budget.DeadlineExceeded(StageEngines)
	usage := budget.Usage()
	assert.True(t, usage.Truncated)
	require.Len(t, usage.Exhausted, 1)
	assert.Contains(t, usage.Exhausted[0], "deadline")
}

// Limits 序列化时把 Duration 写成秒：裸纳秒数在返回体里读不懂。
func TestLimitsMarshalDeadlineAsSeconds(t *testing.T) {
	usage := NewBudget(DefaultLimits(), time.Unix(0, 0)).Usage()
	encoded, err := json.Marshal(usage)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"deadline_seconds":600`)
}

// 引擎页宽与备案号探测的两个上限都在 Limits 里，配置写了就生效、没写就补默认值：
// 这三项以前没有读取方，"配了不生效"比没有这个旋钮更糟。
func TestLimitsWithDefaultsFillsEnginePageSizeAndLicenceProbes(t *testing.T) {
	defaults := DefaultLimits()
	assert.Equal(t, DefaultEnginePageSize, defaults.EnginePageSize)
	assert.Equal(t, 5, defaults.ICPLicenceVariants)
	assert.Equal(t, 20, defaults.ICPLicenceProbes)

	filled := Limits{}.WithDefaults()
	assert.Equal(t, DefaultEnginePageSize, filled.EnginePageSize)
	assert.Equal(t, 5, filled.ICPLicenceVariants)
	assert.Equal(t, 20, filled.ICPLicenceProbes)

	configured := Limits{EnginePageSize: 50, ICPLicenceVariants: 2, ICPLicenceProbes: 6}.WithDefaults()
	assert.Equal(t, 50, configured.EnginePageSize)
	assert.Equal(t, 2, configured.ICPLicenceVariants)
	assert.Equal(t, 6, configured.ICPLicenceProbes)
}
