package pdtools

import (
	"context"
	"fmt"
	"strings"
)

// SubfinderResult subfinder 执行结果
type SubfinderResult struct {
	Domain     string   `json:"domain"`
	Subdomains []string `json:"subdomains"`
	Count      int      `json:"count"`
	Truncated  bool     `json:"truncated,omitempty"`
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
// 注意：当前实现使用简化版本，后续可集成完整 Go 库
func (m *Manager) RunSubfinder(ctx context.Context, domain string, opts SubfinderOptions) (*SubfinderResult, error) {
	if err := validateDomain(domain); err != nil {
		return nil, err
	}
	for _, src := range opts.Sources {
		if err := validateToolSource(src); err != nil {
			return nil, err
		}
	}
	for _, exc := range opts.Exclude {
		if err := validateToolSource(exc); err != nil {
			return nil, err
		}
	}

	// 构建参数
	args := []string{"-d", domain, "-silent"}

	if opts.AllSources {
		args = append(args, "-all")
	}
	if len(opts.Sources) > 0 {
		args = append(args, "-sources", strings.Join(opts.Sources, ","))
	}
	if len(opts.Exclude) > 0 {
		args = append(args, "-exclude-sources", strings.Join(opts.Exclude, ","))
	}

	// 使用 CLI 调用
	result, err := m.runCLI(ctx, "subfinder", args)
	if err != nil {
		return nil, fmt.Errorf("subfinder execution failed: %w", err)
	}

	// 解析输出
	subdomains := parseOutputLines(result.RawOutput)

	return &SubfinderResult{
		Domain:     domain,
		Subdomains: subdomains,
		Count:      len(subdomains),
		Truncated:  result.Error != "",
	}, nil
}

// RunSubfinderFromFile 从文件读取目标运行 subfinder
func (m *Manager) RunSubfinderFromFile(ctx context.Context, targetFile string, opts SubfinderOptions) (*SubfinderResult, error) {
	if err := validateFilePath(targetFile, "targetFile"); err != nil {
		return nil, err
	}

	// 构建参数
	args := []string{"-dL", targetFile, "-silent"}

	if opts.AllSources {
		args = append(args, "-all")
	}

	// 使用 CLI 调用
	result, err := m.runCLI(ctx, "subfinder", args)
	if err != nil {
		return nil, fmt.Errorf("subfinder execution failed: %w", err)
	}

	// 解析输出
	subdomains := parseOutputLines(result.RawOutput)

	return &SubfinderResult{
		Domain:     fmt.Sprintf("file:%s", targetFile),
		Subdomains: subdomains,
		Count:      len(subdomains),
		Truncated:  result.Error != "",
	}, nil
}
