package executor

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
)

// 这个文件是包内测试：富化阶段的上限只有从包内才观测得到——执行器不起外部进程时
// 唯一能证明"上限拦住了几次调用"的办法就是数替身被叫了几次。生产 API 不因此多出
// 一个只服务于测试的导出方法。

// subfinderCounter 数 subfinder 被调用了多少次。上限只有真的拦住外部进程调用才算
// 生效，所以要数调用本身，而不是看结果里多了几条子域。
type subfinderCounter struct {
	mu      sync.Mutex
	invoked []string
}

func (c *subfinderCounter) record(target string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.invoked = append(c.invoked, target)
}

func (c *subfinderCounter) calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.invoked)
}

// stubPDTools 是一个 PDToolsRunner 替身：subfinder 永远"可用"，每次调用记一笔并
// 返回一个假子域。它不起任何外部进程，所以测试快，也不依赖机器上装了什么。
type stubPDTools struct {
	counter *subfinderCounter
}

func (stubPDTools) IsToolAvailable(pdtools.ToolType) bool { return true }

func (s stubPDTools) RunTool(_ context.Context, tool pdtools.ToolType, args []string) (*pdtools.ToolResult, error) {
	// 执行器的调用形状是 -d <target> -silent，按这个形状取回目标名。
	target := ""
	for i, arg := range args {
		if arg == "-d" && i+1 < len(args) {
			target = args[i+1]
		}
	}
	s.counter.record(string(tool) + ":" + target)
	return &pdtools.ToolResult{Tool: tool, RawOutput: "www." + target + "\nmail." + target}, nil
}

// enrichmentAssets 造一批只有 Host 的资产，模拟一次查询的结果。
func enrichmentAssets(count int) []*processor.ProcessedAsset {
	assets := make([]*processor.ProcessedAsset, 0, count)
	for i := 0; i < count; i++ {
		assets = append(assets, &processor.ProcessedAsset{
			UnifiedAsset: &model.UnifiedAsset{Host: fmt.Sprintf("host-%d.example.com", i)},
		})
	}
	return assets
}

// TestPDToolsEnrichMaxTargetsCapsSubfinderCalls 证明富化目标上限真的拦住了外部
// 进程调用：8 个域名、上限 2 时，subfinder 只被调用两次。少了这个上限，一次
// aggressive 查询会把整轮预算耗在枚举上。
func TestPDToolsEnrichMaxTargetsCapsSubfinderCalls(t *testing.T) {
	const (
		targets   = 8
		maxTarget = 2
	)
	counter := &subfinderCounter{}

	e := NewExecutor(nil, nil)
	e.SetPDTools(stubPDTools{counter: counter})
	e.SetPDToolsEnrichMaxTargets(maxTarget)

	assets := enrichmentAssets(targets)
	e.enrichWithPDTools(context.Background(), assets)

	assert.Equal(t, maxTarget, counter.calls(), "subfinder 应当只被调用 %d 次", maxTarget)
	// 富化结果照旧挂到命中的资产上：上限不该让"已经富化过的那几个"丢结果。
	enriched := 0
	for _, a := range assets {
		if a.Extra["subdomain_count"] == 2 {
			enriched++
		}
	}
	assert.Equal(t, maxTarget, enriched, "每个被富化的目标都该拿到它自己的子域")
}

// TestPDToolsEnrichMaxTargetsDefaultIsUsedWhenUnset 是对照：没配上限时用内置默认
// 值，不是无限富化。
func TestPDToolsEnrichMaxTargetsDefaultIsUsedWhenUnset(t *testing.T) {
	const targets = 8
	counter := &subfinderCounter{}

	e := NewExecutor(nil, nil)
	e.SetPDTools(stubPDTools{counter: counter})

	e.enrichWithPDTools(context.Background(), enrichmentAssets(targets))

	assert.Equal(t, DefaultPDToolsEnrichMaxTargets, counter.calls())
}

// TestPDToolsEnrichmentSkipsBareIPs 守住既有边界：IP 不是域名，不该送去 subfinder。
func TestPDToolsEnrichmentSkipsBareIPs(t *testing.T) {
	counter := &subfinderCounter{}

	e := NewExecutor(nil, nil)
	e.SetPDTools(stubPDTools{counter: counter})

	assets := []*processor.ProcessedAsset{
		{UnifiedAsset: &model.UnifiedAsset{Host: "203.0.113.7"}},
		{UnifiedAsset: &model.UnifiedAsset{Host: "example.com"}},
	}
	e.enrichWithPDTools(context.Background(), assets)

	assert.Equal(t, 1, counter.calls(), "只有域名该被富化，IP 不该送去 subfinder")
}

func TestDomainOnlyAssetsDoNotCollideOnVerificationOrAnnotation(t *testing.T) {
	processed := []*processor.ProcessedAsset{
		{UnifiedAsset: &model.UnifiedAsset{Host: "alpha.example.com"}},
		{UnifiedAsset: &model.UnifiedAsset{Host: "beta.example.com"}},
	}
	verified := []*model.Asset{
		{Host: "alpha.example.com", Verification: &model.Verification{Status: "open", CurrentStatus: "open"}},
		{Host: "beta.example.com", Verification: &model.Verification{Status: "closed", CurrentStatus: "closed"}},
	}
	annotated := []*model.Asset{
		{Host: "alpha.example.com", Annotations: &model.Annotation{RiskLevel: "high"}},
		{Host: "beta.example.com", Annotations: &model.Annotation{RiskLevel: "low"}},
	}

	applyVerification(processed, verified)
	applyAnnotations(processed, annotated)

	assert.True(t, processed[0].Verified)
	assert.Equal(t, "high", processed[0].Annotations.RiskLevel)
	assert.False(t, processed[1].Verified)
	assert.Equal(t, "low", processed[1].Annotations.RiskLevel)
}
