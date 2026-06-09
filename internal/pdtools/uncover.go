package pdtools

import (
	"context"
	"fmt"
	"strings"

	"github.com/projectdiscovery/uncover"
	"github.com/projectdiscovery/uncover/sources"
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
func (m *Manager) RunUncover(ctx context.Context, query string, opts UncoverOptions) (*UncoverResult, error) {
	// 创建 uncover 配置
	uncoverOpts := &uncover.Options{
		Queries:  []string{query},
		Agents:   opts.Engines,
		Limit:    opts.Limit,
		MaxRetry: opts.Retries,
		Timeout:  opts.Timeout,
		Proxy:    opts.Proxy,
	}

	if uncoverOpts.Limit <= 0 {
		uncoverOpts.Limit = 100
	}
	if uncoverOpts.Timeout <= 0 {
		uncoverOpts.Timeout = 30
	}
	if uncoverOpts.MaxRetry <= 0 {
		uncoverOpts.MaxRetry = 2
	}
	if len(uncoverOpts.Agents) == 0 {
		uncoverOpts.Agents = []string{"shodan"}
	}

	// 创建 uncover 服务
	service, err := uncover.New(uncoverOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to create uncover: %w", err)
	}

	// 执行搜索
	var results []UncoverEntry
	err = service.ExecuteWithCallback(ctx, func(result sources.Result) {
		if result.Error != nil {
			return
		}

		entry := UncoverEntry{
			IP:      result.IP,
			Port:    result.Port,
			Host:    result.Host,
			URL:     result.Url,
			Source:  result.Source,
			Country: result.Country,
		}

		results = append(results, entry)
	})
	if err != nil {
		return nil, fmt.Errorf("uncover search failed: %w", err)
	}

	return &UncoverResult{
		Query:   query,
		Results: results,
		Count:   len(results),
	}, nil
}
