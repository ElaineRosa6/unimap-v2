package pdtools

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var (
	httpxANSIRE    = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	httpxBracketRE = regexp.MustCompile(`\[([^\]]*)\]`)
)

// HttpxResult httpx 执行结果
type HttpxResult struct {
	Target    string       `json:"target"`
	Results   []HttpResult `json:"results"`
	Count     int          `json:"count"`
	Truncated bool         `json:"truncated,omitempty"`
}

// HttpResult HTTP 探测结果
type HttpResult struct {
	URL        string   `json:"url"`
	StatusCode int      `json:"status_code"`
	Title      string   `json:"title"`
	WebServer  string   `json:"web_server"`
	Technology []string `json:"technology,omitempty"`
	ContentLen int      `json:"content_length"`
	CDN        bool     `json:"cdn,omitempty"`
}

// HttpxOptions httpx 选项
type HttpxOptions struct {
	Title          bool     // 提取标题
	StatusCode     bool     // 获取状态码
	TechDetect     bool     // 技术栈识别
	WebServer      bool     // Web 服务器识别
	FollowRedirect bool     // 跟随重定向
	CDN            bool     // CDN 检测
	Favicon        bool     // Favicon Hash
	TLSGrab        bool     // TLS 信息
	Jarm           bool     // Jarm 指纹
	Paths          []string // 自定义路径
	Concurrency    int      // 并发数
	Rate           int      // 速率限制
	Timeout        int      // 超时秒数
}

// RunHttpx 运行 httpx 进行 HTTP 探测
// 注意：当前实现使用 CLI 调用方式
func (m *Manager) RunHttpx(ctx context.Context, targets []string, opts HttpxOptions) (*HttpxResult, error) {
	if !m.config.Httpx.Enabled {
		return nil, fmt.Errorf("tool %s is not enabled", ToolHttpx)
	}
	if len(targets) == 0 {
		return nil, newValidationError("targets are required")
	}
	for _, target := range targets {
		if err := validateTarget(target); err != nil {
			return nil, err
		}
	}
	if err := validateHTTPPaths(opts.Paths); err != nil {
		return nil, err
	}
	// 构建参数
	args := []string{"-silent", "-nc"}

	if opts.Title {
		args = append(args, "-title")
	}
	if opts.StatusCode {
		args = append(args, "-status-code")
	}
	if opts.TechDetect {
		args = append(args, "-tech-detect")
	}
	if opts.WebServer {
		args = append(args, "-web-server")
	}
	if opts.FollowRedirect {
		args = append(args, "-follow-redirects")
	}
	if opts.CDN {
		args = append(args, "-cdn")
	}
	if opts.Favicon {
		args = append(args, "-favicon")
	}
	if opts.TLSGrab {
		args = append(args, "-tls-grab")
	}
	if opts.Jarm {
		args = append(args, "-jarm")
	}
	if len(opts.Paths) > 0 {
		args = append(args, "-path", strings.Join(opts.Paths, ","))
	}
	if opts.Concurrency > 0 {
		// httpx 的并发开关是 -threads；-t 是 targets 文件输入，写错会把数字
		// 当成目标文件路径。
		args = append(args, "-threads", fmt.Sprintf("%d", opts.Concurrency))
	}
	if opts.Rate > 0 {
		args = append(args, "-rate", fmt.Sprintf("%d", opts.Rate))
	}

	// 创建命令 - httpx 从 stdin 读取目标
	output, truncated, _, err := m.executeTool(ctx, ToolHttpx, args, strings.Join(targets, "\n"), opts.Timeout, 30*time.Second)
	if err != nil {
		return nil, fmt.Errorf("httpx execution failed: %w", err)
	}

	// 解析输出
	results := parseHttpxOutput(string(output))

	return &HttpxResult{
		Target:    strings.Join(targets, ","),
		Results:   results,
		Count:     len(results),
		Truncated: truncated,
	}, nil
}

// RunHttpx 从文件读取目标运行 httpx
func (m *Manager) RunHttpxFromFile(ctx context.Context, targetFile string, opts HttpxOptions) (*HttpxResult, error) {
	if err := validateFilePath(targetFile, "targetFile"); err != nil {
		return nil, err
	}
	if err := validateHTTPPaths(opts.Paths); err != nil {
		return nil, err
	}

	// 构建参数
	args := []string{"-l", targetFile, "-silent", "-nc"}

	if opts.Title {
		args = append(args, "-title")
	}
	if opts.StatusCode {
		args = append(args, "-status-code")
	}
	if opts.TechDetect {
		args = append(args, "-tech-detect")
	}
	if opts.WebServer {
		args = append(args, "-web-server")
	}
	if opts.FollowRedirect {
		args = append(args, "-follow-redirects")
	}

	// 使用 CLI 调用
	result, err := m.runCLI(ctx, "httpx", args)
	if err != nil {
		return nil, fmt.Errorf("httpx execution failed: %w", err)
	}

	// 解析输出
	results := parseHttpxOutput(result.RawOutput)

	return &HttpxResult{
		Target:    fmt.Sprintf("file:%s", targetFile),
		Results:   results,
		Count:     len(results),
		Truncated: result.Error != "",
	}, nil
}

// parseHttpxOutput 解析 httpx 输出
func parseHttpxOutput(output string) []HttpResult {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	var results []HttpResult

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}

		result := parseHttpxLine(line)
		if result != nil {
			results = append(results, *result)
		}
	}

	return results
}

// parseHttpxLine 解析单行 httpx 输出
func parseHttpxLine(line string) *HttpResult {
	clean := httpxANSIRE.ReplaceAllString(strings.TrimSpace(line), "")
	parts := strings.Fields(clean)
	if len(parts) == 0 {
		return nil
	}

	result := &HttpResult{
		URL: parts[0],
	}

	rest := strings.TrimSpace(strings.TrimPrefix(clean, parts[0]))
	for _, match := range httpxBracketRE.FindAllStringSubmatch(rest, -1) {
		content := strings.TrimSpace(match[1])
		if content == "" {
			continue
		}
		if statusCode := parseStatusCode(content); statusCode > 0 && result.StatusCode == 0 {
			result.StatusCode = statusCode
		} else if result.Title == "" {
			result.Title = content
		} else if result.WebServer == "" {
			result.WebServer = content
		}
	}

	return result
}

// parseStatusCode 解析状态码
func parseStatusCode(s string) int {
	var code int
	// 解析失败时 code 保持 0，下面的范围判断会把它当成"没有状态码"。
	_, _ = fmt.Sscanf(s, "%d", &code)
	if code >= 100 && code < 600 {
		return code
	}
	return 0
}
