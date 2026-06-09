package pdtools

import (
	"context"
	"fmt"
	"strings"

	"github.com/projectdiscovery/dnsx/libs/dnsx"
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
func (m *Manager) RunDnsx(ctx context.Context, targets []string, opts DnsxOptions) (*DnsxResult, error) {
	// 创建 dnsx 配置
	dnsxOpts := &dnsx.Options{
		BaseResolvers: []string{"1.1.1.1", "8.8.8.8", "9.9.9.9"},
		MaxRetries:    opts.Retries,
	}

	if len(opts.Servers) > 0 {
		dnsxOpts.BaseResolvers = opts.Servers
	}
	if opts.Retries <= 0 {
		dnsxOpts.MaxRetries = 3
	}

	// 创建 dnsx 实例
	dnsClient, err := dnsx.New(dnsxOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to create dnsx: %w", err)
	}

	// 执行 DNS 查询
	var results []DnsResult
	for _, target := range targets {
		target = strings.TrimSpace(target)
		if target == "" {
			continue
		}

		dnsResult := DnsResult{
			Host: target,
		}

		// 查询 A 记录
		if opts.ARecord || (!opts.ARecord && !opts.AAAARecord && !opts.CNAMERecord && !opts.MXRecord && !opts.NSRecord && !opts.TXTRecord) {
			aRecords, err := dnsClient.Lookup(target)
			if err == nil {
				dnsResult.A = aRecords
			}
		}

		// 查询 AAAA 记录
		if opts.AAAARecord {
			aaaaRecords, err := dnsClient.LookupAAAA(target)
			if err == nil {
				dnsResult.AAAA = aaaaRecords
			}
		}

		// 查询 CNAME 记录
		if opts.CNAMERecord {
			cnameRecords, err := dnsClient.LookupCNAME(target)
			if err == nil {
				dnsResult.CNAME = cnameRecords
			}
		}

		// 查询 MX 记录
		if opts.MXRecord {
			mxRecords, err := dnsClient.LookupMX(target)
			if err == nil {
				dnsResult.MX = mxRecords
			}
		}

		// 查询 NS 记录
		if opts.NSRecord {
			nsRecords, err := dnsClient.LookupNS(target)
			if err == nil {
				dnsResult.NS = nsRecords
			}
		}

		// 查询 TXT 记录
		if opts.TXTRecord {
			txtRecords, err := dnsClient.LookupTXT(target)
			if err == nil {
				dnsResult.TXT = txtRecords
			}
		}

		results = append(results, dnsResult)
	}

	return &DnsxResult{
		Target:  strings.Join(targets, ","),
		Results: results,
		Count:   len(results),
	}, nil
}

// RunDnsxBrute 运行 dnsx 进行 DNS 爆破
func (m *Manager) RunDnsxBrute(ctx context.Context, domain string, wordlist string, servers []string) (*DnsxResult, error) {
	// 创建 dnsx 配置
	dnsxOpts := &dnsx.Options{
		BaseResolvers: []string{"1.1.1.1", "8.8.8.8", "9.9.9.9"},
		MaxRetries:    3,
	}

	if len(servers) > 0 {
		dnsxOpts.BaseResolvers = servers
	}

	// 创建 dnsx 实例
	dnsClient, err := dnsx.New(dnsxOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to create dnsx: %w", err)
	}

	// 执行 DNS 爆破
	var results []DnsResult
	subdomains, err := dnsClient.QuerySubdomains(domain)
	if err != nil {
		return nil, fmt.Errorf("dnsx brute failed: %w", err)
	}

	for _, subdomain := range subdomains {
		dnsResult := DnsResult{
			Host: subdomain,
		}

		// 查询 A 记录
		aRecords, err := dnsClient.Lookup(subdomain)
		if err == nil {
			dnsResult.A = aRecords
		}

		results = append(results, dnsResult)
	}

	return &DnsxResult{
		Target:  domain,
		Results: results,
		Count:   len(results),
	}, nil
}
