package icp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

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
	Domain    string `json:"domain"`
	ICPNumber string `json:"icp_number"` // 备案号
	CompanyName string `json:"company_name"` // 单位名称
	CompanyType string `json:"company_type"` // 单位性质
	UpdateTime  string `json:"update_time"` // 审核时间
	Status      string `json:"status"` // 备案状态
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

	return &Client{
		config: config,
		httpClient: &http.Client{
			Timeout: timeout,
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

	// 构建请求
	reqURL := fmt.Sprintf("%s?domain=%s", c.config.APIURL, domain)
	req, err := http.NewRequestWithContext(ctx, "GET", reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create request failed: %w", err)
	}

	// 添加认证
	if c.config.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.config.APIKey)
	}
	req.Header.Set("Content-Type", "application/json")

	// 发送请求
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	// 解析响应
	var result QueryResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode response failed: %w", err)
	}

	return &result, nil
}
