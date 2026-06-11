package pdtools

import (
	"context"
	"fmt"
	"strings"
)

// DnsxResult dnsx 执行结果
type DnsxResult struct {
	Target  string      `json:"target"`
	Results []DnsResult `json:"results"`
	Count   int         `json:"count"`
}

// DnsResult DNS 结果
type DnsResult struct {
	Host  string   `json:"host"`
	A     []string `json:"a,omitempty"`
	AAAA  []string `json:"aaaa,omitempty"`
	CNAME []string `json:"cname,omitempty"`
	MX    []string `json:"mx,omitempty"`
	NS    []string `json:"ns,omitempty"`
	TXT   []string `json:"txt,omitempty"`
}

// DnsxOptions dnsx 选项
type DnsxOptions struct {
	ARecord     bool     // 查询 A 记录
	AAAARecord  bool     // 查询 AAAA 记录
	CNAMERecord bool     // 查询 CNAME 记录
	MXRecord    bool     // 查询 MX 记录
	NSRecord    bool     // 查询 NS 记录
	TXTRecord   bool     // 查询 TXT 记录
	RespOnly    bool     // 仅输出响应内容
	Servers     []string // DNS 服务器
	Wordlist    string   // 爆破字典
	Concurrency int      // 并发数
	Retries     int      // 重试次数
}

// RunDnsx 运行 dnsx 进行 DNS 查询
// 注意：当前实现使用 CLI 调用方式
func (m *Manager) RunDnsx(ctx context.Context, targets []string, opts DnsxOptions) (*DnsxResult, error) {
	// 构建参数
	args := []string{"-silent"}

	if opts.ARecord {
		args = append(args, "-a")
	}
	if opts.AAAARecord {
		args = append(args, "-aaaa")
	}
	if opts.CNAMERecord {
		args = append(args, "-cname")
	}
	if opts.MXRecord {
		args = append(args, "-mx")
	}
	if opts.NSRecord {
		args = append(args, "-ns")
	}
	if opts.TXTRecord {
		args = append(args, "-txt")
	}
	if opts.RespOnly {
		args = append(args, "-resp-only")
	}
	if len(opts.Servers) > 0 {
		args = append(args, "-r", strings.Join(opts.Servers, ","))
	}
	if opts.Concurrency > 0 {
		args = append(args, "-t", fmt.Sprintf("%d", opts.Concurrency))
	}
	if opts.Retries > 0 {
		args = append(args, "-retry", fmt.Sprintf("%d", opts.Retries))
	}

	// 使用 CLI 调用（dnsx 从 stdin 读取目标）
	result, err := m.runCLIWithStdin(ctx, "dnsx", args, strings.Join(targets, "\n"))
	if err != nil {
		return nil, fmt.Errorf("dnsx execution failed: %w", err)
	}

	// 解析输出
	results := parseDnsxOutput(result.RawOutput)

	return &DnsxResult{
		Target:  strings.Join(targets, ","),
		Results: results,
		Count:   len(results),
	}, nil
}

// RunDnsxBrute 运行 dnsx 进行 DNS 爆破
func (m *Manager) RunDnsxBrute(ctx context.Context, domain string, wordlist string, servers []string) (*DnsxResult, error) {
	if err := validateDomain(domain); err != nil {
		return nil, err
	}
	if err := validateFilePath(wordlist, "wordlist"); err != nil {
		return nil, err
	}

	// 构建参数
	args := []string{"-d", domain, "-w", wordlist, "-silent", "-a", "-cname"}

	if len(servers) > 0 {
		args = append(args, "-r", strings.Join(servers, ","))
	}

	// 使用 CLI 调用
	result, err := m.runCLI(ctx, "dnsx", args)
	if err != nil {
		return nil, fmt.Errorf("dnsx brute failed: %w", err)
	}

	// 解析输出
	results := parseDnsxOutput(result.RawOutput)

	return &DnsxResult{
		Target:  domain,
		Results: results,
		Count:   len(results),
	}, nil
}

// parseDnsxOutput 解析 dnsx 输出
func parseDnsxOutput(output string) []DnsResult {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	var results []DnsResult

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}

		// dnsx 输出格式: host [A: ip] [CNAME: value]
		result := parseDnsxLine(line)
		if result != nil {
			results = append(results, *result)
		}
	}

	return results
}

// parseDnsxLine 解析单行 dnsx 输出
func parseDnsxLine(line string) *DnsResult {
	parts := strings.Fields(line)
	if len(parts) == 0 {
		return nil
	}

	result := &DnsResult{
		Host: parts[0],
	}

	// 解析其他字段
	for i := 1; i < len(parts); i++ {
		part := parts[i]
		if strings.HasPrefix(part, "[") && strings.HasSuffix(part, "]") {
			content := strings.Trim(part, "[]")
			// 解析 A:ip 格式
			if strings.HasPrefix(content, "A:") {
				ip := strings.TrimSpace(strings.TrimPrefix(content, "A:"))
				result.A = append(result.A, ip)
			} else if strings.HasPrefix(content, "CNAME:") {
				cname := strings.TrimSpace(strings.TrimPrefix(content, "CNAME:"))
				result.CNAME = append(result.CNAME, cname)
			}
		}
	}

	return result
}
