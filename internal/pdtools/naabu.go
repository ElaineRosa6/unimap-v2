package pdtools

import (
	"context"
	"fmt"
	"strings"
)

// NaabuResult naabu 执行结果
type NaabuResult struct {
	Target string       `json:"target"`
	Ports  []PortResult `json:"ports"`
	Count  int          `json:"count"`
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
	Timeout     int    // 超时（毫秒）
	Retries     int    // 重试次数
	Concurrency int    // 并发数
}

// RunNaabu 运行 naabu 进行端口扫描
func (m *Manager) RunNaabu(ctx context.Context, target string, opts NaabuOptions) (*NaabuResult, error) {
	if !m.IsToolAvailable(ToolNaabu) {
		return nil, fmt.Errorf("naabu is not available")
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

	// 执行
	result, err := m.RunTool(ctx, ToolNaabu, args)
	if err != nil {
		return nil, err
	}

	// 解析输出
	portResults := parseNaabuOutput(target, result.RawOutput)

	return &NaabuResult{
		Target: target,
		Ports:  portResults,
		Count:  len(portResults),
	}, nil
}

// RunNaabuFromFile 从文件读取目标运行 naabu
func (m *Manager) RunNaabuFromFile(ctx context.Context, targetFile string, opts NaabuOptions) (*NaabuResult, error) {
	if !m.IsToolAvailable(ToolNaabu) {
		return nil, fmt.Errorf("naabu is not available")
	}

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

	result, err := m.RunTool(ctx, ToolNaabu, args)
	if err != nil {
		return nil, err
	}

	portResults := parseNaabuOutput("", result.RawOutput)

	return &NaabuResult{
		Target: fmt.Sprintf("file:%s", targetFile),
		Ports:  portResults,
		Count:  len(portResults),
	}, nil
}

// parseNaabuOutput 解析 naabu 输出
func parseNaabuOutput(defaultHost, output string) []PortResult {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	var ports []PortResult

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}

		// naabu 输出格式: host:port 或 port
		parts := strings.Split(line, ":")
		host := defaultHost
		portStr := line

		if len(parts) >= 2 {
			host = parts[0]
			portStr = parts[len(parts)-1]
		}

		port := 0
		fmt.Sscanf(portStr, "%d", &port)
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
