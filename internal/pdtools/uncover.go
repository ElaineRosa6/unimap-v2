package pdtools

import (
	"context"
	"fmt"
	"os/exec"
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
	JSON     bool     // JSON 输出
	Silent   bool     // 静默模式
}

// RunUncover 运行 uncover 进行暴露资产搜索
func (m *Manager) RunUncover(ctx context.Context, query string, opts UncoverOptions) (*UncoverResult, error) {
	if !m.IsToolAvailable(ToolUncover) {
		return nil, fmt.Errorf("uncover is not available")
	}

	// 构建参数
	args := []string{"-q", query}

	if len(opts.Engines) > 0 {
		args = append(args, "-e", strings.Join(opts.Engines, ","))
	}
	if opts.Limit > 0 {
		args = append(args, "-l", fmt.Sprintf("%d", opts.Limit))
	}
	if opts.JSON {
		args = append(args, "-json")
	}
	if opts.Silent {
		args = append(args, "-silent")
	}

	// 执行
	cmd := exec.CommandContext(ctx, m.config.Uncover.BinaryPath, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("uncover execution failed: %w", err)
	}

	// 解析输出
	results := parseUncoverOutput(string(output))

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
