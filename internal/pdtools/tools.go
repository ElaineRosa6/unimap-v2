package pdtools

import (
	"context"
	"fmt"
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
// 注意：当前实现使用 CLI 调用方式
func (m *Manager) RunTlsx(ctx context.Context, targets []string, args []string) (*TlsxResult, error) {
	if len(targets) == 0 {
		return nil, newValidationError("targets are required")
	}
	for _, target := range targets {
		if err := validateTarget(target); err != nil {
			return nil, err
		}
	}
	if err := validateSafeToolArgs(args); err != nil {
		return nil, err
	}
	// 构建参数
	cliArgs := []string{"-silent"}
	cliArgs = append(cliArgs, args...)

	// 使用 CLI 调用（tlsx 从 stdin 读取目标）
	result, err := m.runCLIWithStdin(ctx, "tlsx", cliArgs, strings.Join(targets, "\n"))
	if err != nil {
		return nil, fmt.Errorf("tlsx execution failed: %w", err)
	}

	// 解析输出
	results := parseTlsxOutput(result.RawOutput)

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
// 注意：当前实现使用 CLI 调用方式
func (m *Manager) RunMapcidr(ctx context.Context, cidr string, args []string) (*MapcidrResult, error) {
	if err := validatePublicCIDR(cidr); err != nil {
		return nil, err
	}
	if err := validateSafeToolArgs(args); err != nil {
		return nil, err
	}
	// 构建参数
	cliArgs := []string{"-cidr", cidr, "-silent"}
	cliArgs = append(cliArgs, args...)

	// 使用 CLI 调用
	result, err := m.runCLI(ctx, "mapcidr", cliArgs)
	if err != nil {
		return nil, fmt.Errorf("mapcidr execution failed: %w", err)
	}

	// 解析输出
	ips := parseOutputLines(result.RawOutput)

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
// 注意：当前实现使用 CLI 调用方式
func (m *Manager) RunCdncheck(ctx context.Context, targets []string, excludeCDN bool) (*CdncheckResult, error) {
	if len(targets) == 0 {
		return nil, newValidationError("targets are required")
	}
	for _, target := range targets {
		if err := validateTarget(target); err != nil {
			return nil, err
		}
	}
	// 构建参数
	args := []string{"-silent"}
	if excludeCDN {
		args = append(args, "-e")
	}

	// 使用 CLI 调用（cdncheck 从 stdin 读取目标）
	result, err := m.runCLIWithStdin(ctx, "cdncheck", args, strings.Join(targets, "\n"))
	if err != nil {
		return nil, fmt.Errorf("cdncheck execution failed: %w", err)
	}

	// 解析输出
	ips := parseOutputLines(result.RawOutput)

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
