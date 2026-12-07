package pdtools

import (
	"context"
	"fmt"
	"net"
	"strings"
)

// NaabuResult naabu 执行结果
type NaabuResult struct {
	Target    string       `json:"target"`
	Ports     []PortResult `json:"ports"`
	Count     int          `json:"count"`
	Truncated bool         `json:"truncated,omitempty"`
}

// PortResult 端口结果
type PortResult struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
	State    string `json:"state"`
	Service  string `json:"service,omitempty"`
}

// NaabuOptions naabu 选项
type NaabuOptions struct {
	Ports       string // 端口范围，如 "80,443,8080" 或 "1-65535"
	TopPorts    int    // Top N 端口
	ScanMode    string // syn 或 connect
	ExcludeCDN  bool   // 排除 CDN
	Service     bool   // 服务识别
	Rate        int    // 扫描速率
	Timeout     int    // 超时（秒）
	Retries     int    // 重试次数
	Concurrency int    // 并发数
}

// RunNaabu 运行 naabu 进行端口扫描
// 注意：当前实现使用 CLI 调用方式
func (m *Manager) RunNaabu(ctx context.Context, target string, opts NaabuOptions) (*NaabuResult, error) {
	if err := validateTarget(target); err != nil {
		return nil, err
	}
	if err := validatePorts(opts.Ports); err != nil {
		return nil, err
	}
	if err := validateScanMode(opts.ScanMode); err != nil {
		return nil, err
	}

	// 构建参数
	args := []string{"-host", target, "-silent"}

	if opts.Ports != "" {
		args = append(args, "-p", opts.Ports)
	}
	if opts.TopPorts > 0 {
		args = append(args, "-top-ports", fmt.Sprintf("%d", opts.TopPorts))
	}
	if opts.ScanMode != "" {
		args = append(args, "-s", opts.ScanMode)
	}
	if opts.ExcludeCDN {
		args = append(args, "-exclude-cdn")
	}
	if opts.Service {
		args = append(args, "-service")
	}
	if opts.Rate > 0 {
		args = append(args, "-rate", fmt.Sprintf("%d", opts.Rate))
	}
	if opts.Timeout > 0 {
		args = append(args, "-timeout", fmt.Sprintf("%d", opts.Timeout))
	}
	if opts.Retries > 0 {
		args = append(args, "-retries", fmt.Sprintf("%d", opts.Retries))
	}
	if opts.Concurrency > 0 {
		args = append(args, "-c", fmt.Sprintf("%d", opts.Concurrency))
	}

	// 使用 CLI 调用
	result, err := m.runCLI(ctx, "naabu", args)
	if err != nil {
		return nil, fmt.Errorf("naabu execution failed: %w", err)
	}

	// 解析输出
	ports := parseNaabuOutput(target, result.RawOutput)

	return &NaabuResult{
		Target:    target,
		Ports:     ports,
		Count:     len(ports),
		Truncated: result.Error != "",
	}, nil
}

// RunNaabuFromFile 从文件读取目标运行 naabu
func (m *Manager) RunNaabuFromFile(ctx context.Context, targetFile string, opts NaabuOptions) (*NaabuResult, error) {
	if err := validateFilePath(targetFile, "targetFile"); err != nil {
		return nil, err
	}
	if err := validatePorts(opts.Ports); err != nil {
		return nil, err
	}

	// 构建参数
	args := []string{"-iL", targetFile, "-silent"}

	if opts.Ports != "" {
		args = append(args, "-p", opts.Ports)
	}
	if opts.TopPorts > 0 {
		args = append(args, "-top-ports", fmt.Sprintf("%d", opts.TopPorts))
	}
	if opts.Rate > 0 {
		args = append(args, "-rate", fmt.Sprintf("%d", opts.Rate))
	}

	// 使用 CLI 调用
	result, err := m.runCLI(ctx, "naabu", args)
	if err != nil {
		return nil, fmt.Errorf("naabu execution failed: %w", err)
	}

	// 解析输出
	ports := parseNaabuOutput("", result.RawOutput)

	return &NaabuResult{
		Target:    fmt.Sprintf("file:%s", targetFile),
		Ports:     ports,
		Count:     len(ports),
		Truncated: result.Error != "",
	}, nil
}

// parseNaabuOutput 解析 naabu 输出
func parseNaabuOutput(defaultHost, output string) []PortResult {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	var ports []PortResult

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// naabu 输出格式: host:port（含 [ipv6]:port）或 port；[INF] 等日志行在解析失败后过滤。
		host := defaultHost
		portStr := line
		if parsedHost, parsedPort, err := net.SplitHostPort(line); err == nil {
			host = parsedHost
			portStr = parsedPort
		} else if strings.HasPrefix(line, "[") {
			continue
		} else if idx := strings.LastIndex(line, ":"); idx != -1 && strings.Count(line, ":") == 1 {
			host = line[:idx]
			portStr = line[idx+1:]
		}

		port := 0
		// 解析失败时 port 保持 0，下面的 port > 0 判断会丢弃这一行。
		_, _ = fmt.Sscanf(portStr, "%d", &port)
		if port > 0 {
			ports = append(ports, PortResult{
				Host:     host,
				Port:     port,
				Protocol: "tcp",
				State:    "open",
			})
		}
	}

	return ports
}
