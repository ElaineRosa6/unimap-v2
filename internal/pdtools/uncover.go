package pdtools

import (
	"context"
	"fmt"
	"strings"
)

// UncoverResult uncover 执行结果
type UncoverResult struct {
	Query   string         `json:"query"`
	Results []UncoverEntry `json:"results"`
	Count   int            `json:"count"`
}

// UncoverEntry 搜索结果条目
type UncoverEntry struct {
	IP      string `json:"ip,omitempty"`
	Port    int    `json:"port,omitempty"`
	Host    string `json:"host,omitempty"`
	URL     string `json:"url,omitempty"`
	Org     string `json:"org,omitempty"`
	ISP     string `json:"isp,omitempty"`
	Country string `json:"country,omitempty"`
	Source  string `json:"source"`
}

// UncoverOptions uncover 选项
type UncoverOptions struct {
	Engines  []string // 搜索引擎: shodan, censys, fofa, quake, hunter
	Limit    int      // 结果数量限制
	Timeout  int      // 超时秒数
	Retries  int      // 重试次数
	Proxy    string   // 代理
}

// RunUncover 运行 uncover 进行暴露资产搜索
// 注意：当前实现使用 CLI 调用方式
func (m *Manager) RunUncover(ctx context.Context, query string, opts UncoverOptions) (*UncoverResult, error) {
	// 构建参数
	args := []string{"-q", query, "-silent"}

	if len(opts.Engines) > 0 {
		args = append(args, "-e", strings.Join(opts.Engines, ","))
	}
	if opts.Limit > 0 {
		args = append(args, "-l", fmt.Sprintf("%d", opts.Limit))
	}
	if opts.Timeout > 0 {
		args = append(args, "-timeout", fmt.Sprintf("%d", opts.Timeout))
	}
	if opts.Retries > 0 {
		args = append(args, "-retry", fmt.Sprintf("%d", opts.Retries))
	}
	if opts.Proxy != "" {
		args = append(args, "-proxy", opts.Proxy)
	}

	// 使用 CLI 调用
	result, err := m.runCLI(ctx, "uncover", args)
	if err != nil {
		return nil, fmt.Errorf("uncover execution failed: %w", err)
	}

	// 解析输出
	results := parseUncoverOutput(result.RawOutput)

	return &UncoverResult{
		Query:   query,
		Results: results,
		Count:   len(results),
	}, nil
}

// parseUncoverOutput 解析 uncover 输出
func parseUncoverOutput(output string) []UncoverEntry {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	var results []UncoverEntry

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}

		entry := parseUncoverLine(line)
		if entry != nil {
			results = append(results, *entry)
		}
	}

	return results
}

// parseUncoverLine 解析单行 uncover 输出
func parseUncoverLine(line string) *UncoverEntry {
	// uncover 输出格式: ip:port 或 url
	parts := strings.Split(line, ":")
	entry := &UncoverEntry{}

	if len(parts) >= 2 {
		entry.IP = parts[0]
		fmt.Sscanf(parts[len(parts)-1], "%d", &entry.Port)
	} else {
		entry.URL = line
	}

	return entry
}
