package pdtools

import (
	"context"
	"fmt"
	"strings"

	"github.com/projectdiscovery/cdncheck"
	"github.com/projectdiscovery/mapcidr"
	"github.com/projectdiscovery/tlsx/pkg/tlsx"
)

// TlsxResult tlsx 执行结果
type TlsxResult struct {
	Target  string      `json:"target"`
	Results []TlsResult `json:"results"`
	Count   int         `json:"count"`
}

// TlsResult TLS 结果
type TlsResult struct {
	Host       string   `json:"host"`
	SAN        []string `json:"san,omitempty"`
	Issuer     string   `json:"issuer,omitempty"`
	NotBefore  string   `json:"not_before,omitempty"`
	NotAfter   string   `json:"not_after,omitempty"`
	WeakCipher bool     `json:"weak_cipher,omitempty"`
	Version    string   `json:"version,omitempty"`
}

// RunTlsx 运行 tlsx 进行 TLS 分析
func (m *Manager) RunTlsx(ctx context.Context, targets []string, args []string) (*TlsxResult, error) {
	// 创建 tlsx 配置
	tlsxOpts := &tlsx.Options{
		Timeout: 10,
	}

	// 解析参数
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-san":
			tlsxOpts.SAN = true
		case "-issuer":
			tlsxOpts.Issuer = true
		case "-date":
			tlsxOpts.NotBefore = true
			tlsxOpts.NotAfter = true
		case "-version":
			tlsxOpts.Version = true
		case "-weak":
			tlsxOpts.WeakCiphers = true
		}
	}

	// 创建 tlsx 实例
	tlsxClient, err := tlsx.New(tlsxOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to create tlsx: %w", err)
	}
	defer tlsxClient.Close()

	// 执行 TLS 分析
	var results []TlsResult
	for _, target := range targets {
		target = strings.TrimSpace(target)
		if target == "" {
			continue
		}

		result, err := tlsxClient.Connect(target, "")
		if err != nil {
			continue
		}

		tlsResult := TlsResult{
			Host: target,
		}

		if tlsxOpts.SAN && result.SAN != nil {
			tlsResult.SAN = result.SAN
		}
		if tlsxOpts.Issuer {
			tlsResult.Issuer = result.IssuerDN
		}
		if tlsxOpts.Version {
			tlsResult.Version = result.TLSVersion
		}
		if tlsxOpts.WeakCiphers {
			tlsResult.WeakCipher = result.WeakCipher
		}

		results = append(results, tlsResult)
	}

	return &TlsxResult{
		Target:  strings.Join(targets, ","),
		Results: results,
		Count:   len(results),
	}, nil
}

// MapcidrResult mapcidr 执行结果
type MapcidrResult struct {
	CIDR  string   `json:"cidr"`
	IPs   []string `json:"ips"`
	Count int      `json:"count"`
}

// RunMapcidr 运行 mapcidr 展开 CIDR
func (m *Manager) RunMapcidr(ctx context.Context, cidr string, args []string) (*MapcidrResult, error) {
	// 解析 CIDR
	ips, err := mapcidr.IPAddresses(cidr)
	if err != nil {
		return nil, fmt.Errorf("failed to parse CIDR: %w", err)
	}

	return &MapcidrResult{
		CIDR:  cidr,
		IPs:   ips,
		Count: len(ips),
	}, nil
}

// CdncheckResult cdncheck 执行结果
type CdncheckResult struct {
	Target  string   `json:"target"`
	RealIPs []string `json:"real_ips"`
	CdnIPs  []string `json:"cdn_ips"`
	Count   int      `json:"count"`
}

// RunCdncheck 运行 cdncheck 检测 CDN
func (m *Manager) RunCdncheck(ctx context.Context, targets []string, excludeCDN bool) (*CdncheckResult, error) {
	// 创建 cdncheck 实例
	cdnClient := cdncheck.New()

	var realIPs []string
	var cdnIPs []string

	for _, target := range targets {
		target = strings.TrimSpace(target)
		if target == "" {
			continue
		}

		// 检测是否为 CDN
		isCDN, _, err := cdnClient.Check(target)
		if err != nil {
			continue
		}

		if isCDN {
			cdnIPs = append(cdnIPs, target)
		} else {
			realIPs = append(realIPs, target)
		}
	}

	result := &CdncheckResult{
		Target:  strings.Join(targets, ","),
		RealIPs: realIPs,
		CdnIPs:  cdnIPs,
		Count:   len(realIPs),
	}

	if excludeCDN {
		result.Count = len(realIPs)
	} else {
		result.Count = len(realIPs) + len(cdnIPs)
	}

	return result, nil
}
