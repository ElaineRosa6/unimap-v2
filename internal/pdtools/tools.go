package pdtools

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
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
	if !m.IsToolAvailable(ToolTlsx) {
		return nil, fmt.Errorf("tlsx is not available")
	}

	allArgs := append([]string{"-silent"}, args...)

	cmd := exec.CommandContext(ctx, m.config.Tlsx.BinaryPath, allArgs...)
	cmd.Stdin = strings.NewReader(strings.Join(targets, "\n"))

	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("tlsx execution failed: %w", err)
	}

	return &TlsxResult{
		Target:  strings.Join(targets, ","),
		Results: parseTlsxOutput(string(output)),
		Count:   len(parseTlsxOutput(string(output))),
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
	if !m.IsToolAvailable(ToolMapcidr) {
		return nil, fmt.Errorf("mapcidr is not available")
	}

	allArgs := append([]string{"-cidr", cidr, "-silent"}, args...)

	cmd := exec.CommandContext(ctx, m.config.Mapcidr.BinaryPath, allArgs...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("mapcidr execution failed: %w", err)
	}

	ips := parseOutputLines(string(output))

	return &MapcidrResult{
		CIDR:  cidr,
		IPs:   ips,
		Count: len(ips),
	}, nil
}

// CdncheckResult cdncheck 执行结果
type CdncheckResult struct {
	Target   string   `json:"target"`
	RealIPs  []string `json:"real_ips"`
	CdnIPs   []string `json:"cdn_ips"`
	Count    int      `json:"count"`
}

// RunCdncheck 运行 cdncheck 检测 CDN
func (m *Manager) RunCdncheck(ctx context.Context, targets []string, excludeCDN bool) (*CdncheckResult, error) {
	if !m.IsToolAvailable(ToolCdncheck) {
		return nil, fmt.Errorf("cdncheck is not available")
	}

	args := []string{"-silent"}
	if excludeCDN {
		args = append(args, "-e")
	}

	cmd := exec.CommandContext(ctx, m.config.Cdncheck.BinaryPath, args...)
	cmd.Stdin = strings.NewReader(strings.Join(targets, "\n"))

	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("cdncheck execution failed: %w", err)
	}

	ips := parseOutputLines(string(output))

	return &CdncheckResult{
		Target:  strings.Join(targets, ","),
		RealIPs: ips,
		Count:   len(ips),
	}, nil
}

// parseTlsxOutput 解析 tlsx 输出
func parseTlsxOutput(output string) []TlsResult {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	var results []TlsResult

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}

		result := TlsResult{
			Host: line,
		}
		results = append(results, result)
	}

	return results
}
