package recon

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeSubfinder struct {
	available bool
	names     map[string][]string
	errs      map[string]error
	calls     []string
}

func (f *fakeSubfinder) Available() bool { return f.available }

func (f *fakeSubfinder) Enumerate(_ context.Context, domain string) ([]string, error) {
	f.calls = append(f.calls, domain)
	if err := f.errs[domain]; err != nil {
		return nil, err
	}
	return append([]string(nil), f.names[domain]...), nil
}

type fakeDNSX struct {
	available bool
	resolved  map[string][]string
	err       error
	calls     [][]string
}

func (f *fakeDNSX) Available() bool { return f.available }

func (f *fakeDNSX) Resolve(_ context.Context, hosts []string) (map[string][]string, error) {
	f.calls = append(f.calls, append([]string(nil), hosts...))
	if f.err != nil {
		return nil, f.err
	}
	return f.resolved, nil
}

func newDNSRun(t *testing.T, opts Options, req Request) *RunResult {
	t.Helper()
	service, _, _, _, _ := newTestService(t, opts)
	run, err := service.Run(context.Background(), req)
	require.NoError(t, err)
	return run
}

func dnsBudget(run *RunResult) int {
	return run.Budget.Used[BudgetDNSLookups]
}

func dnsUncertain(run *RunResult) string {
	return strings.Join(stageUncertain(run, StageDNS), " | ")
}

func stageUncertain(run *RunResult, name StageName) []string {
	for _, stage := range run.Stages {
		if stage.Name == name {
			return uncertainDetails(stage.Uncertain)
		}
	}
	return nil
}

// 根域已经由系统解析器处理，不能再交给 dnsx 重复查一次。
func TestDNSRootDomainIsResolvedBySystemResolverOnly(t *testing.T) {
	resolver := &fakeResolver{hosts: map[string][]string{"example.com": {"203.0.113.10"}}, errs: map[string]error{}}
	subfinder := &fakeSubfinder{available: true, names: map[string][]string{"example.com": {"www.example.com"}}, errs: map[string]error{}}
	dnsx := &fakeDNSX{available: true, resolved: map[string][]string{"www.example.com": {"203.0.113.11"}}}

	run := newDNSRun(t, Options{Resolver: resolver, Subfinder: subfinder, DNSX: dnsx}, Request{RootDomains: []string{"example.com"}})

	assert.Equal(t, []string{"example.com"}, resolver.calls)
	require.Len(t, dnsx.calls, 1)
	assert.Equal(t, []string{"www.example.com"}, dnsx.calls[0], "dnsx 只收 subfinder 新发现的主机")
	assert.Equal(t, 2, dnsBudget(run), "根域与一个子域各计一次")
}

// 域外域名、根域、通配符、IP 和 URL 都不是 subfinder 产出的可用子域。
func TestDNSRejectsSubfinderResultsOutsideTheRootDomain(t *testing.T) {
	resolver := &fakeResolver{hosts: map[string][]string{"example.com": {"203.0.113.10"}}, errs: map[string]error{}}
	subfinder := &fakeSubfinder{
		available: true,
		names: map[string][]string{
			"example.com": {
				"outside.example.net",
				"example.com",
				"*.example.com",
				"203.0.113.20",
				"http://api.example.com/path",
				"api.example.com:8443",
			},
		},
		errs: map[string]error{},
	}
	dnsx := &fakeDNSX{available: true, resolved: map[string][]string{}}

	run := newDNSRun(t, Options{Resolver: resolver, Subfinder: subfinder, DNSX: dnsx}, Request{RootDomains: []string{"example.com"}})

	assert.Empty(t, dnsx.calls, "没有任何可用子域就不该调用 dnsx")
	assert.Zero(t, countAssetsFrom(run.Assets, "dnsx"))
	assert.Equal(t, 1, dnsBudget(run), "根域解析的用量仍然要记账")
	assert.Contains(t, dnsUncertain(run), "none was a usable non-wildcard subdomain")
	assert.Equal(t, StagePartial, stageByName(t, run, StageDNS).Status)
}

func TestDNSSeparatesSubfinderEmptyFailureAndUnavailable(t *testing.T) {
	tests := []struct {
		name      string
		subfinder *fakeSubfinder
		want      string
	}{
		{
			name:      "empty output",
			subfinder: &fakeSubfinder{available: true, errs: map[string]error{}},
			want:      "empty successful response is not proof",
		},
		{
			name: "failed",
			subfinder: &fakeSubfinder{
				available: true,
				errs:      map[string]error{"example.com": errors.New("upstream failed")},
			},
			want: "subfinder enumeration for \"example.com\" failed",
		},
		{
			name:      "unavailable",
			subfinder: &fakeSubfinder{available: false, errs: map[string]error{}},
			want:      "subfinder is configured but unavailable",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resolver := &fakeResolver{hosts: map[string][]string{"example.com": {"203.0.113.10"}}, errs: map[string]error{}}
			run := newDNSRun(t, Options{Resolver: resolver, Subfinder: tc.subfinder}, Request{RootDomains: []string{"example.com"}})

			assert.Contains(t, dnsUncertain(run), tc.want)
			assert.Equal(t, StagePartial, stageByName(t, run, StageDNS).Status)
			assert.Equal(t, 1, dnsBudget(run))
		})
	}
}

func TestDNSReportsDNSXFailureWithoutChargingTheBatch(t *testing.T) {
	resolver := &fakeResolver{hosts: map[string][]string{"example.com": {"203.0.113.10"}}, errs: map[string]error{}}
	subfinder := &fakeSubfinder{available: true, names: map[string][]string{"example.com": {"a.example.com", "b.example.com"}}, errs: map[string]error{}}
	dnsx := &fakeDNSX{available: true, err: errors.New("binary failed")}

	run := newDNSRun(t, Options{Resolver: resolver, Subfinder: subfinder, DNSX: dnsx}, Request{RootDomains: []string{"example.com"}})

	assert.Contains(t, dnsUncertain(run), "dnsx batch resolution failed: binary failed")
	assert.Equal(t, 1, dnsBudget(run), "dnsx 启动失败没有发出批量查询，不能虚增用量")
	assert.Equal(t, StagePartial, stageByName(t, run, StageDNS).Status)
}

func TestDNSReportsDNSXMissingAddressesAsIncomplete(t *testing.T) {
	resolver := &fakeResolver{hosts: map[string][]string{"example.com": {"203.0.113.10"}}, errs: map[string]error{}}
	subfinder := &fakeSubfinder{available: true, names: map[string][]string{"example.com": {"a.example.com", "b.example.com"}}, errs: map[string]error{}}
	dnsx := &fakeDNSX{available: true, resolved: map[string][]string{"a.example.com": {"203.0.113.11"}}}

	run := newDNSRun(t, Options{Resolver: resolver, Subfinder: subfinder, DNSX: dnsx}, Request{RootDomains: []string{"example.com"}})

	// 结构化语义：量级在 Count、样本在 Sample，文案不再内联完整清单。
	entries := stageByName(t, run, StageDNS).Uncertain
	require.Len(t, entries, 1)
	assert.Equal(t, UncertainUnverifiedEmpty, entries[0].Kind)
	assert.Equal(t, 1, entries[0].Count, "1 of 2 台主机没有地址")
	assert.Equal(t, []string{"b.example.com"}, entries[0].Sample)
	assert.Contains(t, entries[0].Detail, "returned no address")
	assert.Contains(t, entries[0].Detail, "no persistence directory is configured",
		"没有持久化目录时如实说明完整清单没有记录")
	assert.NotContains(t, entries[0].Detail, "b.example.com", "主机名只进样本，不进文案")
	assert.Equal(t, 3, dnsBudget(run), "根域 + 两个 dnsx 主机 = 3")
	assert.Equal(t, StagePartial, stageByName(t, run, StageDNS).Status)
}

func TestDNSReportsAnEmptyDNSXSuccessAsUnknown(t *testing.T) {
	resolver := &fakeResolver{hosts: map[string][]string{"example.com": {"203.0.113.10"}}, errs: map[string]error{}}
	subfinder := &fakeSubfinder{available: true, names: map[string][]string{"example.com": {"a.example.com", "b.example.com"}}, errs: map[string]error{}}
	dnsx := &fakeDNSX{available: true, resolved: map[string][]string{}}

	run := newDNSRun(t, Options{Resolver: resolver, Subfinder: subfinder, DNSX: dnsx}, Request{RootDomains: []string{"example.com"}})

	entries := stageByName(t, run, StageDNS).Uncertain
	require.Len(t, entries, 1)
	assert.Equal(t, UncertainUnverifiedEmpty, entries[0].Kind)
	assert.Equal(t, 2, entries[0].Count)
	assert.Len(t, entries[0].Sample, 2)
	assert.Contains(t, entries[0].Detail, "completed but returned no address records")
	assert.NotContains(t, entries[0].Detail, "a.example.com", "完整清单不进文案，样本在 Sample 字段里")
	assert.Equal(t, 3, dnsBudget(run), "dnsx 进程成功执行，两个逻辑主机仍要计入查询预算")
	assert.Equal(t, StagePartial, stageByName(t, run, StageDNS).Status)
}

func TestDNSBudgetTruncatesHostsBeforeDNSX(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxDNSLookups = 2
	resolver := &fakeResolver{hosts: map[string][]string{"example.com": {"203.0.113.10"}}, errs: map[string]error{}}
	subfinder := &fakeSubfinder{
		available: true,
		names:     map[string][]string{"example.com": {"a.example.com", "b.example.com"}},
		errs:      map[string]error{},
	}
	dnsx := &fakeDNSX{available: true, resolved: map[string][]string{"a.example.com": {"203.0.113.11"}}}

	run := newDNSRun(t, Options{
		Resolver: resolver, Subfinder: subfinder, DNSX: dnsx, Limits: limits,
	}, Request{RootDomains: []string{"example.com"}})

	require.Len(t, dnsx.calls, 1)
	assert.Equal(t, []string{"a.example.com"}, dnsx.calls[0])
	assert.Equal(t, 2, dnsBudget(run), "用量只记真正被解析的根域与主机")
	assert.Contains(t, dnsUncertain(run), "given only 1 of 2 host(s)")
	assert.Equal(t, StagePartial, stageByName(t, run, StageDNS).Status)
}

func TestDNSCandidateCapStopsWithoutClaimingSubfinderWasEmpty(t *testing.T) {
	// 根域自己已经占掉唯一一个候选名额，所以 subfinder 的第一个子域就撞上
	// candidates 上限。这条用例要证明的是此时只有预算截断，没有空结果误报。
	limits := DefaultLimits()
	limits.MaxCandidates = 1
	resolver := &fakeResolver{hosts: map[string][]string{"example.com": {"203.0.113.10"}}, errs: map[string]error{}}
	subfinder := &fakeSubfinder{
		available: true,
		names:     map[string][]string{"example.com": {"a.example.com", "b.example.com"}},
		errs:      map[string]error{},
	}

	run := newDNSRun(t, Options{Resolver: resolver, Subfinder: subfinder, Limits: limits}, Request{RootDomains: []string{"example.com"}})

	joined := dnsUncertain(run)
	assert.Contains(t, joined, BudgetCandidates)
	assert.NotContains(t, joined, "returned no subdomains")
}

func TestDNSXUnavailableWithNoPendingHostsStillMarksStagePartial(t *testing.T) {
	resolver := &fakeResolver{hosts: map[string][]string{"example.com": {"203.0.113.10"}}, errs: map[string]error{}}
	dnsx := &fakeDNSX{available: false}

	run := newDNSRun(t, Options{Resolver: resolver, DNSX: dnsx}, Request{RootDomains: []string{"example.com"}})

	assert.Equal(t, StagePartial, stageByName(t, run, StageDNS).Status)
	assert.Contains(t, dnsUncertain(run), "no host needed batch resolution, but the DNS tool channel is incomplete")
}

func TestMergeAssetOnlyFillsEmptyBodyAndBanner(t *testing.T) {
	assets := MergeAsset(nil, Asset{Key: "203.0.113.10:443", Body: "first body", Banner: "first banner", Source: "fofa"})
	assets = MergeAsset(assets, Asset{Key: "203.0.113.10:443", Body: "second body", Banner: "second banner", Source: "hunter"})
	require.Len(t, assets, 1)
	assert.Equal(t, "first body", assets[0].Body)
	assert.Equal(t, "first banner", assets[0].Banner)
	assert.Equal(t, []string{"fofa", "hunter"}, assets[0].Sources)

	filled := MergeAsset(
		[]Asset{{Key: "203.0.113.11:80", Source: "fofa"}},
		Asset{Key: "203.0.113.11:80", Body: "later body", Banner: "later banner", Source: "hunter"},
	)
	assert.Equal(t, "later body", filled[0].Body)
	assert.Equal(t, "later banner", filled[0].Banner)
}
