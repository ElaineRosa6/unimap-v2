package pdtools

import (
	"context"
	"fmt"
	"strings"

	"github.com/projectdiscovery/naabu/v2/pkg/runner"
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
	Timeout     int    // 超时（秒）
	Retries     int    // 重试次数
	Concurrency int    // 并发数
}

// RunNaabu 运行 naabu 进行端口扫描
func (m *Manager) RunNaabu(ctx context.Context, target string, opts NaabuOptions) (*NaabuResult, error) {
	// 创建 naabu 配置
	naabuOpts := &runner.Options{
		Host:          target,
		Ports:         opts.Ports,
		TopPorts:      opts.TopPorts,
		ExcludeCDN:    opts.ExcludeCDN,
		ServiceDiscover: opts.Service,
		Rate:          opts.Rate,
		Timeout:       opts.Timeout,
		Retries:       opts.Retries,
		Threads:       opts.Concurrency,
	}

	if opts.Rate <= 0 {
		naabuOpts.Rate = 1000
	}
	if opts.Timeout <= 0 {
		naabuOpts.Timeout = 10
	}
	if opts.Retries <= 0 {
		naabuOpts.Retries = 2
	}
	if opts.Concurrency <= 0 {
		naabuOpts.Threads = 25
	}

	// 创建 naabu 实例
	naabuRunner, err := runner.NewRunner(naabuOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to create naabu: %w", err)
	}
	defer naabuRunner.Close()

	// 执行扫描
	var ports []PortResult
	err = naabuRunner.RunEnumeration(ctx, func(result string) {
		result = strings.TrimSpace(result)
		if result == "" {
			return
		}

		// 解析 host:port 格式
		parts := strings.Split(result, ":")
		if len(parts) >= 2 {
			port := 0
			fmt.Sscanf(parts[len(parts)-1], "%d", &port)
			if port > 0 {
				ports = append(ports, PortResult{
					Host:     parts[0],
					Port:     port,
					Protocol: "tcp",
					State:    "open",
				})
			}
		}
	})
	if err != nil {
		return nil, fmt.Errorf("naabu scan failed: %w", err)
	}

	return &NaabuResult{
		Target: target,
		Ports:  ports,
		Count:  len(ports),
	}, nil
}

// RunNaabuFromFile 从文件读取目标运行 naabu
func (m *Manager) RunNaabuFromFile(ctx context.Context, targetFile string, opts NaabuOptions) (*NaabuResult, error) {
	// 创建 naabu 配置
	naabuOpts := &runner.Options{
		Host:          targetFile,
		Ports:         opts.Ports,
		TopPorts:      opts.TopPorts,
		ExcludeCDN:    opts.ExcludeCDN,
		ServiceDiscover: opts.Service,
		Rate:          opts.Rate,
		Timeout:       opts.Timeout,
		Retries:       opts.Retries,
		Threads:       opts.Concurrency,
	}

	if opts.Rate <= 0 {
		naabuOpts.Rate = 1000
	}
	if opts.Timeout <= 0 {
		naabuOpts.Timeout = 10
	}
	if opts.Retries <= 0 {
		naabuOpts.Retries = 2
	}
	if opts.Concurrency <= 0 {
		naabuOpts.Threads = 25
	}

	// 创建 naabu 实例
	naabuRunner, err := runner.NewRunner(naabuOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to create naabu: %w", err)
	}
	defer naabuRunner.Close()

	// 执行扫描
	var ports []PortResult
	err = naabuRunner.RunEnumeration(ctx, func(result string) {
		result = strings.TrimSpace(result)
		if result == "" {
			return
		}

		// 解析 host:port 格式
		parts := strings.Split(result, ":")
		if len(parts) >= 2 {
			port := 0
			fmt.Sscanf(parts[len(parts)-1], "%d", &port)
			if port > 0 {
				ports = append(ports, PortResult{
					Host:     parts[0],
					Port:     port,
					Protocol: "tcp",
					State:    "open",
				})
			}
		}
	})
	if err != nil {
		return nil, fmt.Errorf("naabu scan failed: %w", err)
	}

	return &NaabuResult{
		Target: fmt.Sprintf("file:%s", targetFile),
		Ports:  ports,
		Count:  len(ports),
	}, nil
}
