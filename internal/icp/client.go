package icp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var domainRegex = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9\-]*[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9\-]*[a-zA-Z0-9])?)*\.[a-zA-Z]{2,}$`)

// Config ICP 查询配置
type Config struct {
	Enabled bool   `yaml:"enabled"`
	APIURL  string `yaml:"api_url"`
	APIKey  string `yaml:"api_key"`
	Timeout int    `yaml:"timeout"`
}

// QueryRequest ICP 查询请求
type QueryRequest struct {
	Domain string `json:"domain"`
}

// QueryResponse ICP 查询响应
type QueryResponse struct {
	Domain      string `json:"domain"`
	ICPNumber   string `json:"icp_number"`   // 备案号
	CompanyName string `json:"company_name"` // 单位名称
	CompanyType string `json:"company_type"` // 单位性质
	UpdateTime  string `json:"update_time"`  // 审核时间
	Status      string `json:"status"`       // 备案状态
}

// Client ICP 查询客户端
type Client struct {
	config     Config
	httpClient *http.Client
}

// NewClient 创建 ICP 查询客户端
func NewClient(config Config) *Client {
	timeout := time.Duration(config.Timeout) * time.Second
	if timeout == 0 {
		timeout = 30 * time.Second
	}

	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	}

	return &Client{
		config: config,
		httpClient: &http.Client{
			Timeout:   timeout,
			Transport: transport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return fmt.Errorf("too many redirects")
				}
				return nil
			},
		},
	}
}

// IsEnabled 是否启用
func (c *Client) IsEnabled() bool {
	return c.config.Enabled && c.config.APIURL != ""
}

// Query 查询 ICP 备案信息
func (c *Client) Query(ctx context.Context, domain string) (*QueryResponse, error) {
	if !c.IsEnabled() {
		return nil, fmt.Errorf("ICP query is not enabled")
	}

	domain = strings.TrimSpace(domain)
	if !domainRegex.MatchString(domain) {
		return nil, fmt.Errorf("invalid domain format: %s", domain)
	}

	u, err := url.Parse(c.config.APIURL)
	if err != nil {
		return nil, fmt.Errorf("invalid API URL: %w", err)
	}
	q := u.Query()
	q.Set("domain", domain)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("create request failed: %w", err)
	}

	if c.config.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.config.APIKey)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("ICP API returned status %d: %s", resp.StatusCode, string(body))
	}

	var result QueryResponse
	limitedBody := io.LimitReader(resp.Body, 1<<20)
	if err := json.NewDecoder(limitedBody).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode response failed: %w", err)
	}

	return &result, nil
}

// ValidateDomain validates domain format
func ValidateDomain(domain string) error {
	domain = strings.TrimSpace(domain)
	if domain == "" {
		return fmt.Errorf("domain is required")
	}
	if strings.HasPrefix(domain, "-") {
		return fmt.Errorf("domain must not start with '-'")
	}
	if !domainRegex.MatchString(domain) {
		return fmt.Errorf("invalid domain format: %s", domain)
	}
	return nil
}
