//go:build integration

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
)

// liveFengniaoClient 用真实配置建一个风鸟客户端。没有配置就跳过——真机用例不
// 能因为"本机没配 Key"而失败，更不能因为跳过就当成通过：调用方要能看到 skip。
// 路径由 UNIMAP_LIVE_CONFIG 指定，默认 configs/config.yaml（该文件不入库）。
func liveFengniaoClient(t *testing.T) *fengniao.Client {
	t.Helper()
	path := os.Getenv("UNIMAP_LIVE_CONFIG")
	if path == "" {
		path = filepath.Join("..", "..", "configs", "config.yaml")
	}
	if _, err := os.Stat(path); err != nil {
		t.Skipf("没有真实配置 %s，跳过真机用例（设 UNIMAP_LIVE_CONFIG 指向含 fengniao 凭据的配置）", path)
	}
	manager := config.NewManager(path)
	if err := manager.Load(); err != nil {
		t.Skipf("读取真实配置失败，跳过真机用例: %v", err)
	}
	client := skillruntime.BuildFengniaoClient(manager.GetConfig())
	if !client.IsEnabled() {
		t.Skip("配置里没有可用的 fengniao 凭据，跳过真机用例")
	}
	return client
}

func liveContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// TestLiveCompanyBasicInfo 用工商全称查基本信息：这是唯一能自动定主体的写法。
func TestLiveCompanyBasicInfo(t *testing.T) {
	client := liveFengniaoClient(t)
	dimension, err := fengniao.ParseDimension("B1")
	if err != nil {
		t.Fatalf("B1 应是合法维度: %v", err)
	}
	result, err := client.Query(liveContext(t), fengniao.QueryRequest{
		Keyword: "腾讯云计算（北京）有限责任公司", Dimension: dimension,
	})
	if err != nil {
		t.Fatalf("真实查询失败: %v", err)
	}
	if result.Outcome != fengniao.OutcomeOK {
		t.Fatalf("全称应唯一命中并返回记录，实际 %s（候选 %d 家）", result.Outcome, len(result.Candidates))
	}
	if result.CompanyName != "腾讯云计算（北京）有限责任公司" {
		t.Errorf("企业全称应为查询主体，实际 %q", result.CompanyName)
	}
	if result.RecordCount != 1 {
		t.Errorf("基本信息是单对象，应归一成 1 条记录，实际 %d", result.RecordCount)
	}
	record := result.Records[0]
	for _, field := range []string{"entName", "uniscid", "personName", "regConcat", "esDate"} {
		if value, ok := record[field].(string); !ok || value == "" {
			t.Errorf("实测 B1 应有字段 %s，实际 %v", field, record[field])
		}
	}
	if result.KeyID == "" {
		t.Error("应报告实际使用的凭据槽位")
	}
}

// TestLiveCompanyShortNameIsNeverGuessed 用简称查：上游会给出多家候选，客户端
// 必须把主体交给调用方定，绝不能自己挑一家。
func TestLiveCompanyShortNameIsNeverGuessed(t *testing.T) {
	client := liveFengniaoClient(t)
	dimension, _ := fengniao.ParseDimension("B1")
	result, err := client.Query(liveContext(t), fengniao.QueryRequest{Keyword: "腾讯", Dimension: dimension})
	if err != nil {
		t.Fatalf("真实查询失败: %v", err)
	}
	switch result.Outcome {
	case fengniao.OutcomeAmbiguous:
		if len(result.Candidates) == 0 {
			t.Fatal("ambiguous 必须带候选列表，否则调用方无法定主体")
		}
		if result.EntID != "" || result.RecordCount != 0 {
			t.Errorf("没定主体就不该有主体与记录: entid=%q records=%d", result.EntID, result.RecordCount)
		}
		for _, candidate := range result.Candidates {
			if candidate.EntID == "" || candidate.Name == "" {
				t.Errorf("候选必须带 entid 与全称，实际 %+v", candidate)
			}
		}
	case fengniao.OutcomeOK:
		t.Logf("上游这次对简称只回了一家：%s", result.CompanyName)
	default:
		t.Fatalf("简称应命中多家或唯一一家，实际 %s", result.Outcome)
	}
}

// TestLiveCompanyRejectsBadKey 验证凭据被上游拒绝时的判定：这是"上游拒绝"而不是
// "查不到"，两者在调用方那里要做完全不同的事。
func TestLiveCompanyRejectsBadKey(t *testing.T) {
	liveFengniaoClient(t) // 只为确认本机真的配了风鸟查询，否则本用例没有意义
	client := fengniao.NewClient(fengniao.Config{
		Enabled: true,
		BaseURL: "https://m.riskbird.com/prod-qbb-api",
		Keys:    []fengniao.Key{{ID: "fengniao#bogus", APIKey: "fn_sk_definitely_not_a_real_key"}},
		Timeout: 20 * time.Second,
	})
	_, err := client.Search(liveContext(t), "腾讯")
	if err == nil {
		t.Fatal("假 Key 必须被上游拒绝")
	}
	if got := fengniao.OutcomeOf(err); got != fengniao.OutcomeAuthError {
		t.Fatalf("判定应为 auth_error，实际 %s（%v）", got, err)
	}
	var invalid *fengniao.InvalidInputError
	if errors.As(err, &invalid) {
		t.Error("凭据问题不该被当成参数问题")
	}
}

// TestLiveCompanyDueDiligencePlan 验证方案查询在真实上游上的两条行为：一次定主体、
// 按顺序问完 11 个维度，且每个维度要么给出结果要么给出失败。
// 这是真机用例里最贵的一条（11 次上游请求），所以只断言结构与判定，不断言具体内容。
func TestLiveCompanyDueDiligencePlan(t *testing.T) {
	client := liveFengniaoClient(t)
	profile, ok := fengniao.ParseProfile("尽调")
	if !ok {
		t.Fatal("尽调应能解析成方案")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	result, err := client.QueryProfile(ctx, fengniao.ProfileRequest{
		Keyword: "腾讯云计算（北京）有限责任公司", Profile: profile,
	})
	if err != nil {
		t.Fatalf("真实方案查询失败: %v", err)
	}
	if result.Outcome != fengniao.OutcomeOK {
		t.Fatalf("方案查询判定应为 ok，实际 %s", result.Outcome)
	}
	if result.EntID == "" || result.CompanyName == "" {
		t.Fatalf("主体必须先定下来: %+v", result)
	}
	answered := map[string]bool{}
	for _, dimension := range result.Dimensions {
		answered[dimension.Dimension] = true
		t.Logf("%s %s outcome=%s records=%d upstream_total=%d truncated=%v",
			dimension.Dimension, dimension.DimensionLabel, dimension.Outcome,
			dimension.RecordCount, dimension.UpstreamTotal, dimension.RecordsTruncated)
	}
	for _, failure := range result.Failures {
		answered[failure.Dimension] = true
		t.Logf("%s %s 失败: %s（%s）", failure.Dimension, failure.DimensionLabel, failure.Outcome, failure.Reason)
	}
	if len(answered) != len(profile.Dimensions) {
		t.Fatalf("方案里的每个维度都要有交代：计划 %d 个，回来了 %d 个（成功 %d、失败 %d）",
			len(profile.Dimensions), len(answered), len(result.Dimensions), len(result.Failures))
	}
	for _, version := range []string{"B1", "B2", "D2"} {
		if !answered[version] {
			t.Errorf("方案应当覆盖 %s", version)
		}
	}
}
