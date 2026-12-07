package pdtools

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// dnsx 在启用 -resp 后输出 `host [A] [address]`；旧版本和部分构建则输出
// `host [A: address]`。两种形状都要认，TXT 值里的空格也不能按空白拆字段。
// 记录类型只接受这里声明的几种，避免把无关日志方括号误当成 DNS 记录。
// ANSI 颜色转义单独清掉（见 dnsxANSIPattern）：2026-11-03 的真实运行里，dnsx
// v1.3.1 即使输出进管道也带彩色，`[\x1b[35mA\x1b[0m]` 让下面两个正则全部失配，
// 999 台真实主机被解析成 0 条——假上游测试的干净报文暴露不了这一层。
var (
	dnsxANSIPattern          = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")
	dnsxBracketRecordPattern = regexp.MustCompile(`\[(A|AAAA|CNAME|MX|NS|TXT)\]\s*\[([^\]]+)\]`)
	dnsxTypedRecordPattern   = regexp.MustCompile(`\[(A|AAAA|CNAME|MX|NS|TXT):\s*([^\]]+)\]`)
)

// DnsxResult dnsx 执行结果
type DnsxResult struct {
	Target    string      `json:"target"`
	Results   []DnsResult `json:"results"`
	Count     int         `json:"count"`
	Truncated bool        `json:"truncated,omitempty"`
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
	Retries     int      // dnsx -retry 的尝试次数；1 表示只尝试一次
}

// RunDnsx 运行 dnsx 进行 DNS 查询
// 注意：当前实现使用 CLI 调用方式
func (m *Manager) RunDnsx(ctx context.Context, targets []string, opts DnsxOptions) (*DnsxResult, error) {
	if len(targets) == 0 {
		return nil, newValidationError("targets are required")
	}
	for _, target := range targets {
		if err := validateTarget(target); err != nil {
			return nil, err
		}
	}
	if err := validateDNSServers(opts.Servers); err != nil {
		return nil, err
	}
	args := dnsxArgs(opts)

	// 使用 CLI 调用（dnsx 从 stdin 读取目标）
	result, err := m.runCLIWithStdin(ctx, "dnsx", args, strings.Join(targets, "\n"))
	if err != nil {
		return nil, fmt.Errorf("dnsx execution failed: %w", err)
	}

	// 解析输出
	results := parseDnsxOutput(result.RawOutput)

	return &DnsxResult{
		Target:    strings.Join(targets, ","),
		Results:   results,
		Count:     len(results),
		Truncated: result.Error != "",
	}, nil
}

// dnsxArgs 是 dnsx 调用参数的唯一构造点。默认加 -resp：不加时 dnsx 只回主机名，
// 后续解析拿不到地址，表现为“查询成功但结果全丢”。-resp-only 与 -resp 互斥，
// 调用方显式只要响应时不再追加 -resp。
func dnsxArgs(opts DnsxOptions) []string {
	// -nc 关掉颜色：2026-11-03 真实运行实测 v1.3.1 在管道里也输出 ANSI 转义，
	// 不关的话输出只能靠解析器兜底；两个都做，互为备份。
	args := []string{"-silent", "-nc"}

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
	} else {
		args = append(args, "-resp")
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
	return args
}

// RunDnsxBrute 运行 dnsx 进行 DNS 爆破
func (m *Manager) RunDnsxBrute(ctx context.Context, domain string, wordlist string, servers []string) (*DnsxResult, error) {
	if err := validateDomain(domain); err != nil {
		return nil, err
	}
	if err := validateFilePath(wordlist, "wordlist"); err != nil {
		return nil, err
	}
	if err := validateDNSServers(servers); err != nil {
		return nil, err
	}

	args := dnsxBruteArgs(domain, wordlist, servers)

	// 使用 CLI 调用
	result, err := m.runCLI(ctx, "dnsx", args)
	if err != nil {
		return nil, fmt.Errorf("dnsx brute failed: %w", err)
	}

	// 解析输出
	results := parseDnsxOutput(result.RawOutput)

	return &DnsxResult{
		Target:    domain,
		Results:   results,
		Count:     len(results),
		Truncated: result.Error != "",
	}, nil
}

// dnsxBruteArgs 与普通查询一样必须带 -resp，否则 dnsx 只回主机名，爆破结果
// 会被解析器当成没有地址的空结果。
func dnsxBruteArgs(domain, wordlist string, servers []string) []string {
	args := []string{"-d", domain, "-w", wordlist, "-silent", "-nc", "-a", "-cname", "-resp"}
	if len(servers) > 0 {
		args = append(args, "-r", strings.Join(servers, ","))
	}
	return args
}

// parseDnsxOutput 解析 dnsx 输出。先剥掉 ANSI 颜色转义：dnsx v1.3.1 实测在管道里
// 仍然上色（-nc 能关掉，但旧版本不一定认这个旗子），带着转义序列上面的正则一条
// 都匹配不上，真实结果会被整体读成空。
func parseDnsxOutput(output string) []DnsResult {
	output = dnsxANSIPattern.ReplaceAllString(output, "")
	lines := strings.Split(strings.TrimSpace(output), "\n")
	var results []DnsResult

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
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
	line = strings.TrimSpace(line)
	if line == "" {
		return nil
	}

	matches := dnsxRecordMatches(line)
	if len(matches) == 0 {
		// 没有记录区的行是 dnsx 的日志/提示，不产生一条空结果。
		return nil
	}

	host := line
	if index := strings.Index(line, " ["); index >= 0 {
		host = line[:index]
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return nil
	}

	result := &DnsResult{
		Host: host,
	}

	for _, match := range matches {
		value := strings.TrimSpace(match.value)
		if value == "" {
			continue
		}
		switch match.recordType {
		case "A":
			result.A = append(result.A, value)
		case "AAAA":
			result.AAAA = append(result.AAAA, value)
		case "CNAME":
			result.CNAME = append(result.CNAME, value)
		case "MX":
			result.MX = append(result.MX, value)
		case "NS":
			result.NS = append(result.NS, value)
		case "TXT":
			result.TXT = append(result.TXT, value)
		}
	}

	return result
}

type dnsxRecordMatch struct {
	recordType string
	value      string
	index      int
}

// dnsxRecordMatches 合并两种输出形状，并按在原始行里的位置排序，保持
// CNAME/A/AAAA 等记录相对上游输出的顺序。
func dnsxRecordMatches(line string) []dnsxRecordMatch {
	var matches []dnsxRecordMatch
	for _, pattern := range []*regexp.Regexp{dnsxBracketRecordPattern, dnsxTypedRecordPattern} {
		for _, match := range pattern.FindAllStringSubmatchIndex(line, -1) {
			if len(match) < 6 {
				continue
			}
			matches = append(matches, dnsxRecordMatch{
				recordType: line[match[2]:match[3]],
				value:      line[match[4]:match[5]],
				index:      match[0],
			})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].index < matches[j].index })
	return matches
}
