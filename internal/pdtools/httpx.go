package pdtools

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// HttpxResult httpx 执行结果
type HttpxResult struct {
	Target  string       `json:"target"`
	Results []HttpResult `json:"results"`
	Count   int          `json:"count"`
}

// HttpResult HTTP 探测结果
type HttpResult struct {
	URL         string   `json:"url"`
	StatusCode  int      `json:"status_code"`
	Title       string   `json:"title"`
	WebServer   string   `json:"web_server"`
	Technology  []string `json:"technology,omitempty"`
	ContentLen  int      `json:"content_length"`
	CDN         bool     `json:"cdn,omitempty"`
	FaviconHash string   `json:"favicon_hash,omitempty"`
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
	MatchCodes     []string // 匹配状态码
	FilterCodes    []string // 过滤状态码
	Concurrency    int      // 并发数
	Rate           int      // 速率限制
}

// RunHttpx 运行 httpx 进行 HTTP 探测
func (m *Manager) RunHttpx(ctx context.Context, targets []string, opts HttpxOptions) (*HttpxResult, error) {
	if !m.IsToolAvailable(ToolHttpx) {
		return nil, fmt.Errorf("httpx is not available")
	}

	// 构建参数
	args := []string{"-silent"}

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
	if len(opts.MatchCodes) > 0 {
		args = append(args, "-mc", strings.Join(opts.MatchCodes, ","))
	}
	if len(opts.FilterCodes) > 0 {
		args = append(args, "-fc", strings.Join(opts.FilterCodes, ","))
	}
	if opts.Concurrency > 0 {
		args = append(args, "-t", fmt.Sprintf("%d", opts.Concurrency))
	}
	if opts.Rate > 0 {
		args = append(args, "-rate", fmt.Sprintf("%d", opts.Rate))
	}

	// 创建命令 - httpx 从 stdin 读取目标
	cmd := exec.CommandContext(ctx, m.config.Httpx.BinaryPath, args...)
	cmd.Stdin = strings.NewReader(strings.Join(targets, "\n"))

	// 执行
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("httpx execution failed: %w", err)
	}

	// 解析输出
	results := parseHttpxOutput(string(output))

	return &HttpxResult{
		Target:  strings.Join(targets, ","),
		Results: results,
		Count:   len(results),
	}, nil
}

// RunHttpxFromFile 从文件读取目标运行 httpx
func (m *Manager) RunHttpxFromFile(ctx context.Context, targetFile string, opts HttpxOptions) (*HttpxResult, error) {
	if !m.IsToolAvailable(ToolHttpx) {
		return nil, fmt.Errorf("httpx is not available")
	}

	args := []string{"-l", targetFile, "-silent"}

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

	cmd := exec.CommandContext(ctx, m.config.Httpx.BinaryPath, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("httpx execution failed: %w", err)
	}

	results := parseHttpxOutput(string(output))

	return &HttpxResult{
		Target:  fmt.Sprintf("file:%s", targetFile),
		Results: results,
		Count:   len(results),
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
	// httpx 输出格式: url [status] [title] [server] [tech]
	parts := strings.Fields(line)
	if len(parts) == 0 {
		return nil
	}

	result := &HttpResult{
		URL: parts[0],
	}

	for i := 1; i < len(parts); i++ {
		part := parts[i]
		if strings.HasPrefix(part, "[") && strings.HasSuffix(part, "]") {
			content := strings.Trim(part, "[]")
			if statusCode := parseStatusCode(content); statusCode > 0 {
				result.StatusCode = statusCode
			} else if result.Title == "" {
				result.Title = content
			} else if result.WebServer == "" {
				result.WebServer = content
			}
		}
	}

	return result
}

// parseStatusCode 解析状态码
func parseStatusCode(s string) int {
	var code int
	fmt.Sscanf(s, "%d", &code)
	if code >= 100 && code < 600 {
		return code
	}
	return 0
}
