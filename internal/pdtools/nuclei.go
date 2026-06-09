package pdtools

import (
	"context"
	"fmt"
	"strings"

	"github.com/projectdiscovery/nuclei/v3/pkg/catalog"
	"github.com/projectdiscovery/nuclei/v3/pkg/catalog/loader"
	"github.com/projectdiscovery/nuclei/v3/pkg/core"
	"github.com/projectdiscovery/nuclei/v3/pkg/protocols"
	"github.com/projectdiscovery/nuclei/v3/pkg/types"
)

// NucleiResult nuclei 执行结果
type NucleiResult struct {
	Target   string          `json:"target"`
	Findings []NucleiFinding `json:"findings"`
	Count    int             `json:"count"`
}

// NucleiFinding nuclei 发现
type NucleiFinding struct {
	TemplateID string `json:"template_id"`
	Severity   string `json:"severity"`
	URL        string `json:"url"`
	Matched    string `json:"matched"`
	Name       string `json:"name"`
}

// RunNuclei 运行 nuclei 进行漏洞扫描
func (m *Manager) RunNuclei(ctx context.Context, targets []string, templatesPath string, extraArgs []string) (*NucleiResult, error) {
	// 创建 nuclei 配置
	nucleiOpts := &types.Options{
		Templates:          []string{templatesPath},
		Targets:            targets,
		DisableUpdateCheck: true,
		Silent:             true,
	}

	// 解析额外参数
	for i := 0; i < len(extraArgs); i++ {
		switch extraArgs[i] {
		case "-severity":
			if i+1 < len(extraArgs) {
				nucleiOpts.Severities = strings.Split(extraArgs[i+1], ",")
				i++
			}
		case "-tags":
			if i+1 < len(extraArgs) {
				nucleiOpts.Tags = strings.Split(extraArgs[i+1], ",")
				i++
			}
		case "-exclude-tags":
			if i+1 < len(extraArgs) {
				nucleiOpts.ExcludeTags = strings.Split(extraArgs[i+1], ",")
				i++
			}
		case "-c", "-concurrency":
			if i+1 < len(extraArgs) {
				fmt.Sscanf(extraArgs[i+1], "%d", &nucleiOpts.TemplateThreads)
				i++
			}
		case "-rate-limit":
			if i+1 < len(extraArgs) {
				fmt.Sscanf(extraArgs[i+1], "%d", &nucleiOpts.RateLimit)
				i++
			}
		}
	}

	if nucleiOpts.TemplateThreads <= 0 {
		nucleiOpts.TemplateThreads = 25
	}
	if nucleiOpts.RateLimit <= 0 {
		nucleiOpts.RateLimit = 150
	}

	// 创建模板目录
	templateCatalog := catalog.New(nucleiOpts.Templates)

	// 创建加载器
	store, err := loader.New(loader.Config{
		Templates:        nucleiOpts.Templates,
		TemplateCatalogs: nucleiOpts.Templates,
		ExecutorOpts:     protocols.ExecutorOptions{},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create template loader: %w", err)
	}

	// 创建执行引擎
	engine := core.New(core.Options{
		TemplatePaths: nucleiOpts.Templates,
		ExecutorOptions: protocols.ExecutorOptions{
			Options: nucleiOpts,
		},
	})

	// 执行扫描
	var findings []NucleiFinding
	err = engine.ExecuteScanWithCallback(ctx, store.Templates(), func(result *core.Result) {
		if result == nil {
			return
		}

		finding := NucleiFinding{
			TemplateID: result.TemplateID,
			Severity:   string(result.Info.SeverityHolder.Severity),
			URL:        result.Host,
			Matched:    result.Matched,
			Name:       result.Info.Name,
		}

		findings = append(findings, finding)
	})
	if err != nil {
		return nil, fmt.Errorf("nuclei scan failed: %w", err)
	}

	return &NucleiResult{
		Target:   strings.Join(targets, ","),
		Findings: findings,
		Count:    len(findings),
	}, nil
}
