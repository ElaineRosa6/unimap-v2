package pdtools

import (
	"context"
	"fmt"
	"strings"

	"github.com/projectdiscovery/httpx/common/httpx"
	"github.com/projectdiscovery/httpx/runner"
)

// HttpxResult httpx 执行结果
type HttpxResult struct {
	Target  string       `json:"target"`
	Results []HttpResult `json:"results"`
	Count   int          `json:"count"`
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
func (m *Manager) RunHttpx(ctx context.Context, targets []string, opts HttpxOptions) (*HttpxResult, error) {
	// 创建 httpx 配置
	httpxOpts := &runner.Options{
		Methods:         []string{"GET"},
		FollowRedirects: opts.FollowRedirect,
		MaxResponseBodySizeToRead: 1024 * 1024, // 1MB
	}

	if opts.Concurrency > 0 {
		httpxOpts.Threads = opts.Concurrency
	} else {
		httpxOpts.Threads = 50
	}

	if opts.Rate > 0 {
		httpxOpts.RateLimit = opts.Rate
	}

	if opts.Timeout > 0 {
		httpxOpts.Timeout = opts.Timeout
	} else {
		httpxOpts.Timeout = 10
	}

	// 配置输出选项
	if opts.Title {
		httpxOpts.ExtractTitle = true
	}
	if opts.StatusCode {
		httpxOpts.StatusCode = true
	}
	if opts.TechDetect {
		httpxOpts.TechDetect = true
	}
	if opts.WebServer {
		httpxOpts.WebServer = true
	}
	if opts.CDN {
		httpxOpts.CDN = true
	}
	if opts.Favicon {
		httpxOpts.Favicon = true
	}
	if opts.TLSGrab {
		httpxOpts.TLSGrab = true
	}
	if opts.Jarm {
		httpxOpts.Jarm = true
	}

	// 创建 httpx 实例
	httpxRunner, err := runner.New(httpxOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to create httpx: %w", err)
	}
	defer httpxRunner.Close()

	// 执行探测
	var results []HttpResult
	httpxRunner.Execute(targets, func(result httpx.Result) {
		if result.Err != nil {
			return
		}

		httpResult := HttpResult{
			URL:        result.URL,
			StatusCode: result.StatusCode,
		}

		if opts.Title {
			httpResult.Title = result.Title
		}
		if opts.WebServer {
			httpResult.WebServer = result.WebServer
		}
		if opts.TechDetect {
			httpResult.Technology = result.Technologies
		}
		if opts.CDN {
			httpResult.CDN = result.CDN
		}

		results = append(results, httpResult)
	})

	return &HttpxResult{
		Target:  strings.Join(targets, ","),
		Results: results,
		Count:   len(results),
	}, nil
}

// RunHttpxFromFile 从文件读取目标运行 httpx
func (m *Manager) RunHttpxFromFile(ctx context.Context, targetFile string, opts HttpxOptions) (*HttpxResult, error) {
	// 创建 httpx 配置
	httpxOpts := &runner.Options{
		Methods:         []string{"GET"},
		FollowRedirects: opts.FollowRedirect,
		MaxResponseBodySizeToRead: 1024 * 1024, // 1MB
	}

	if opts.Concurrency > 0 {
		httpxOpts.Threads = opts.Concurrency
	} else {
		httpxOpts.Threads = 50
	}

	if opts.Rate > 0 {
		httpxOpts.RateLimit = opts.Rate
	}

	if opts.Timeout > 0 {
		httpxOpts.Timeout = opts.Timeout
	} else {
		httpxOpts.Timeout = 10
	}

	// 配置输出选项
	if opts.Title {
		httpxOpts.ExtractTitle = true
	}
	if opts.StatusCode {
		httpxOpts.StatusCode = true
	}
	if opts.TechDetect {
		httpxOpts.TechDetect = true
	}
	if opts.WebServer {
		httpxOpts.WebServer = true
	}

	// 创建 httpx 实例
	httpxRunner, err := runner.New(httpxOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to create httpx: %w", err)
	}
	defer httpxRunner.Close()

	// 执行探测
	var results []HttpResult
	httpxRunner.Execute([]string{targetFile}, func(result httpx.Result) {
		if result.Err != nil {
			return
		}

		httpResult := HttpResult{
			URL:        result.URL,
			StatusCode: result.StatusCode,
		}

		if opts.Title {
			httpResult.Title = result.Title
		}
		if opts.WebServer {
			httpResult.WebServer = result.WebServer
		}
		if opts.TechDetect {
			httpResult.Technology = result.Technologies
		}

		results = append(results, httpResult)
	})

	return &HttpxResult{
		Target:  fmt.Sprintf("file:%s", targetFile),
		Results: results,
		Count:   len(results),
	}, nil
}
