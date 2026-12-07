package recon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Resolver 解析域名。它单独成接口，一是为了让契约测试不必真的联网，二是为了让
// DNS 次数能被预算计量（决议 §6 给 DNS 单列了 1000 次上限；这里按每个逻辑
// 主机名计 1 次）。
type Resolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// SystemResolver 用本机解析器，不做任何缓存：缓存会让"这次发了几个包"变成
// 无法解释的数字，而 DNS 次数本身是要计量的。
type SystemResolver struct{}

func (SystemResolver) LookupHost(ctx context.Context, host string) ([]string, error) {
	return net.DefaultResolver.LookupHost(ctx, host)
}

// ExternalSource 是一个"会把种子披露给第三方"的可关闭来源。默认不开、需要显式
// 配置，且在运行里还要调用方再点一次头。
type ExternalSource interface {
	// Name 是来源标识，会出现在证据的 source 字段里。
	Name() string
	// Enabled 报告配置层面是否允许使用它；false 时运行不会调用它。
	Enabled() bool
	// Lookup 返回这个来源在某个根域名下看到的名字。
	Lookup(ctx context.Context, domain string) ([]string, error)
	// Caveat 说明这次查询会把什么披露给谁。
	Caveat() string
}

// DefaultCrtShBaseURL 是证书透明度查询接口的默认地址。
const DefaultCrtShBaseURL = "https://crt.sh"

// DefaultCrtShTimeout 是单次 crt.sh 查询的内置超时，可被
// recon.external_sources.crt_sh.timeout_seconds 覆盖。crt.sh 是公开接口，
// 高峰期一次查询可能拖很久，而它只是实体扩展里的一条可选来源。
const DefaultCrtShTimeout = 30 * time.Second

// crtShMaxNames 是单次查询保留的名字上限：单个大集团的证书条目可能上万条，
// 全量返回会把一次小规模试运行变成一次大搬运。
const crtShMaxNames = 200

// CertificateTransparencySource 是 crt.sh 这条可关闭来源。
//
// 它是"可关闭来源、默认不开启"：构造出来的默认 Enabled 是 false，配置里要显式
// 打开，运行里还要调用方显式选择才执行。请求只带自己的 User-Agent，不带任何会话、
// Cookie 或凭据——crt.sh 是公开的证书透明度查询接口，本来就没有登录态；本项目的
// "不带 Cookie 的请求"禁令针对的是需要登录态的站点，不是这类公开接口。
type CertificateTransparencySource struct {
	BaseURL string
	// EnabledFlag 是配置层的开关，默认 false。
	EnabledFlag bool
	HTTPClient  *http.Client
	// MaxNames 是单次可返回的名字上限，<=0 时用内置值。
	MaxNames int
	// Timeout 是单次查询的超时，<=0 时用 DefaultCrtShTimeout。它只在
	// HTTPClient 为 nil 时生效：调用方自带客户端时，超时归那个客户端管。
	Timeout time.Duration
}

func (s *CertificateTransparencySource) Name() string { return "crt.sh" }

func (s *CertificateTransparencySource) Enabled() bool { return s != nil && s.EnabledFlag }

func (s *CertificateTransparencySource) Caveat() string {
	return "Querying crt.sh discloses the seed domain to a third-party certificate-transparency interface. It is off by default, and this run only used it because both the configuration and the caller enabled it."
}

// Lookup 查一个根域名在证书透明度日志里出现过的名字。
func (s *CertificateTransparencySource) Lookup(ctx context.Context, domain string) ([]string, error) {
	if !s.Enabled() {
		return nil, fmt.Errorf("external source %s is disabled", s.Name())
	}
	base := strings.TrimSpace(s.BaseURL)
	if base == "" {
		base = DefaultCrtShBaseURL
	}
	endpoint, err := url.Parse(strings.TrimSuffix(base, "/") + "/")
	if err != nil {
		return nil, fmt.Errorf("invalid crt.sh base url: %w", err)
	}
	query := url.Values{}
	query.Set("q", "%."+domain)
	query.Set("output", "json")
	endpoint.RawQuery = query.Encode()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build crt.sh request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "unimap-v2 entity-recon (certificate transparency lookup)")

	client := s.HTTPClient
	if client == nil {
		timeout := s.Timeout
		if timeout <= 0 {
			timeout = DefaultCrtShTimeout
		}
		client = &http.Client{Timeout: timeout}
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("query crt.sh: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("read crt.sh response: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("crt.sh returned HTTP %d: %s", response.StatusCode, snippet(body))
	}

	var entries []struct {
		NameValue string `json:"name_value"`
	}
	if err := json.Unmarshal(body, &entries); err != nil {
		return nil, fmt.Errorf("crt.sh response is not the documented JSON array: %w", err)
	}
	limit := s.MaxNames
	if limit <= 0 {
		limit = crtShMaxNames
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		for _, name := range strings.Split(entry.NameValue, "\n") {
			name = normalizeCertificateName(name)
			if name == "" || !strings.HasSuffix(name, "."+domain) && name != domain {
				continue
			}
			names = appendUnique(names, name)
			if len(names) >= limit {
				return names, nil
			}
		}
	}
	return names, nil
}

// normalizeCertificateName 去掉证书名里的通配符与空白。
func normalizeCertificateName(raw string) string {
	name := strings.ToLower(strings.TrimSpace(raw))
	name = strings.TrimPrefix(name, "*.")
	return name
}

func snippet(body []byte) string {
	const limit = 200
	text := strings.TrimSpace(string(body))
	if len(text) > limit {
		return text[:limit] + "…"
	}
	return text
}
