package pdtools

import (
	"context"
	"fmt"
	"strings"

	"github.com/projectdiscovery/subfinder/v2/pkg/runner"
)

// SubfinderResult subfinder 执行结果
type SubfinderResult struct {
	Domain      string   `json:"domain"`
	Subdomains []string `json:"subdomains"`
	Count      int      `json:"count"`
}

// SubfinderOptions subfinder 选项
type SubfinderOptions struct {
	Recursive  bool     // 递归发现
	AllSources bool     // 使用所有数据源
	Sources    []string // 指定数据源
	Exclude    []string // 排除数据源
	Timeout    int      // 超时秒数
	Threads    int      // 并发数
}

// RunSubfinder 运行 subfinder 进行子域名枚举
func (m *Manager) RunSubfinder(ctx context.Context, domain string, opts SubfinderOptions) (*SubfinderResult, error) {
	// 创建 subfinder 配置
	subfinderOpts := &runner.Options{
		Threads:            opts.Threads,
		Timeout:            opts.Timeout,
		MaxEnumerationTime: 10,
	}

	if opts.Threads <= 0 {
		subfinderOpts.Threads = 30
	}
	if opts.Timeout <= 0 {
		subfinderOpts.Timeout = 30
	}

	// 配置数据源
	if len(opts.Sources) > 0 {
		subfinderOpts.Sources = opts.Sources
	}
	if len(opts.Exclude) > 0 {
		subfinderOpts.ExcludeSources = opts.Exclude
	}

	// 创建 subfinder 实例
	subfinder, err := runner.NewRunner(subfinderOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to create subfinder: %w", err)
	}
	defer subfinder.Close()

	// 执行枚举
	var subdomains []string
	err = subfinder.EnumerateSingleDomainWithCtx(ctx, domain, func(result string) {
		result = strings.TrimSpace(result)
		if result != "" {
			subdomains = append(subdomains, result)
		}
	})
	if err != nil {
		return nil, fmt.Errorf("subfinder enumeration failed: %w", err)
	}

	return &SubfinderResult{
		Domain:      domain,
		Subdomains: subdomains,
		Count:      len(subdomains),
	}, nil
}

// RunSubfinderFromFile 从文件读取目标运行 subfinder
func (m *Manager) RunSubfinderFromFile(ctx context.Context, targetFile string, opts SubfinderOptions) (*SubfinderResult, error) {
	// 创建 subfinder 配置
	subfinderOpts := &runner.Options{
		Threads:            opts.Threads,
		Timeout:            opts.Timeout,
		MaxEnumerationTime: 10,
	}

	if opts.Threads <= 0 {
		subfinderOpts.Threads = 30
	}
	if opts.Timeout <= 0 {
		subfinderOpts.Timeout = 30
	}

	// 配置数据源
	if opts.AllSources {
		subfinderOpts.AllSources = true
	}

	// 创建 subfinder 实例
	subfinder, err := runner.NewRunner(subfinderOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to create subfinder: %w", err)
	}
	defer subfinder.Close()

	// 执行枚举
	var subdomains []string
	err = subfinder.EnumerateMultipleDomainsWithCtx(ctx, []string{targetFile}, func(result string) {
		result = strings.TrimSpace(result)
		if result != "" {
			subdomains = append(subdomains, result)
		}
	})
	if err != nil {
		return nil, fmt.Errorf("subfinder enumeration failed: %w", err)
	}

	return &SubfinderResult{
		Domain:      fmt.Sprintf("file:%s", targetFile),
		Subdomains: subdomains,
		Count:      len(subdomains),
	}, nil
}
