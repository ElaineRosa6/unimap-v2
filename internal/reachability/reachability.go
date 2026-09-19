// Package reachability 把一份域名清单变成"解析到了什么、HTTP 通不通、页面是
// 什么、值不值得优先看"的可核对证据。
//
// 对应参考包 infogather 的 Mode 9（DNS 子域名验证与可达性确认），含 9.3 的
// 域名验证、9.4 的分级与 9.5 的重点标签。参考包用已登录的 Chrome 逐个导航，
// 因为那套环境里没有可用的 HTTP 客户端；这里直接走 DNS + HTTP(S)，不需要浏览器、
// 不需要登录态，也因此能拿到 Chrome 层面看不到的证据：状态码、Server、TLS 校验
// 结果和 PTR 反查。
//
// 本包只报事实，以及"由事实按公开规则推出的标注"：PTR 反查不到就不写云厂商，
// 批内没有同段基线就不判"独立 IP 段"。判定规则写在各函数上，调用方要改口径改
// 规则本身，而不是在调用处二次猜测。
package reachability

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultTimeout 是单个域名从解析到读完响应的总预算。
	DefaultTimeout = 10 * time.Second
	// DefaultConcurrency 是批量探测的并发上限。
	DefaultConcurrency = 8
	// MaxDomains 是单次批量探测的域名数上限，由 API 层按它校验。
	MaxDomains = 200
	// maxBodyBytes 限制读入用于判页面类型的正文长度。正文只用来找标题和几个
	// 结构特征，不作为资产内容返回给调用方。
	maxBodyBytes = 64 << 10
	// maxRedirects 与 net/http 的默认值一致，显式写出来是为了让最后那个
	// final_url 的语义有据可查。
	maxRedirects = 10
	// maxPTRLookups 限制反查次数：一个域名解析出十几个地址时，全查一遍既慢
	// 又没有必要，前几个已经足够回答"这个域名落在谁的网里"。
	maxPTRLookups = 4
	// titleLimit 是回显标题的长度上限。
	titleLimit = 200
	// userAgent 表明请求来自本服务，不伪装成浏览器。
	userAgent = "unimap-v2-reachability/1.0 (+https://github.com/ElaineRosa6/unimap-v2)"
)

// Grade 是对一个域名的可达性结论，取值与判定规则见 docs/API.md 的可达性小节。
type Grade string

const (
	// GradeInvalid：输入既不是域名也不是 URL，这次没有探测任何东西。
	GradeInvalid Grade = "invalid"
	// GradeUnresolved：域名没有解析出任何地址。
	GradeUnresolved Grade = "unresolved"
	// GradeUnreachable：有 DNS 记录，但两个协议都没拿到 HTTP 响应。
	GradeUnreachable Grade = "unreachable"
	// GradeRespondingError：拿到了 HTTP 响应，但状态码是 5xx。
	GradeRespondingError Grade = "responding_error"
	// GradePublic：拿到了 HTTP 响应且状态码小于 500。
	GradePublic Grade = "public"
)

// PageKind 是从响应本身读出来的页面类型，对应参考包 9.3 的"判断页面类型"。
type PageKind string

const (
	PageNormal    PageKind = "normal"
	PageLogin     PageKind = "login"
	PageAdmin     PageKind = "admin"
	PageAPIDoc    PageKind = "api_doc"
	PageNotFound  PageKind = "not_found"
	PageError     PageKind = "error"
	PageForbidden PageKind = "forbidden"
	PageUnknown   PageKind = "unknown"
)

// Tag 是 9.5 的重点标签。Reason 一定写出匹配到的原文，标签本身不解释。
type Tag struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Result 是一个域名的探测结果。字段全部是事实或由事实按文档规则推出的标注，
// 没有一个字段是"猜"出来的：拿不到就留空，不填默认值。
type Result struct {
	Domain string `json:"domain"`
	// ProbedURL 是最终实际发出请求的那个 URL；同一域名只报最后生效的那一个
	// （https 优先，失败才退到 http）。
	ProbedURL string   `json:"probed_url,omitempty"`
	Resolved  bool     `json:"resolved"`
	IPs       []string `json:"ips,omitempty"`
	// PrivateResolution 表示解析结果里有私网、回环或链路本地地址。
	PrivateResolution bool     `json:"private_resolution"`
	PTR               []string `json:"ptr,omitempty"`
	CloudHint         string   `json:"cloud_hint,omitempty"`
	Reachable         bool     `json:"reachable"`
	StatusCode        int      `json:"status_code,omitempty"`
	FinalURL          string   `json:"final_url,omitempty"`
	Title             string   `json:"title,omitempty"`
	Server            string   `json:"server,omitempty"`
	ContentType       string   `json:"content_type,omitempty"`
	// TLSChecked 为 false 时（例如目标是 http）TLSVerified 没有意义。
	TLSChecked  bool `json:"tls_checked"`
	TLSVerified bool `json:"tls_verified"`
	// TLSError 保留证书校验失败的原因；这种情况下仍然把页面拿了回来，两个
	// 事实一起报，不把校验失败藏起来。
	TLSError       string   `json:"tls_error,omitempty"`
	PageKind       PageKind `json:"page_kind"`
	PageKindReason string   `json:"page_kind_reason,omitempty"`
	Grade          Grade    `json:"grade"`
	// UnusualSegment 由批内基线判定，单域名探测永远是 false。
	UnusualSegment       bool   `json:"unusual_segment"`
	UnusualSegmentReason string `json:"unusual_segment_reason,omitempty"`
	Tags                 []Tag  `json:"tags,omitempty"`
	Error                string `json:"error,omitempty"`
}

// Resolver 是探测用到的 DNS 能力。抽成接口是为了让测试不依赖真实 DNS。
type Resolver interface {
	LookupIP(ctx context.Context, host string) ([]netip.Addr, error)
	LookupAddr(ctx context.Context, addr netip.Addr) ([]string, error)
}

// Option 覆盖 Prober 的默认行为。
type Option func(*Prober)

// WithTimeout 设置单个域名的总预算。
func WithTimeout(timeout time.Duration) Option {
	return func(p *Prober) {
		if timeout > 0 {
			p.timeout = timeout
		}
	}
}

// WithConcurrency 设置批量探测的并发上限。
func WithConcurrency(n int) Option {
	return func(p *Prober) {
		if n > 0 {
			p.concurrency = n
		}
	}
}

// WithResolver 替换 DNS 实现。
func WithResolver(resolver Resolver) Option {
	return func(p *Prober) {
		if resolver != nil {
			p.resolver = resolver
		}
	}
}

// WithTransport 替换 HTTP 传输层，测试用它注入桩服务。
func WithTransport(transport http.RoundTripper) Option {
	return func(p *Prober) {
		if transport != nil {
			p.transport = transport
		}
	}
}

// Prober 执行域名可达性探测。它是并发安全的：每个域名各自拿一份上下文，
// 不共享可变状态。
type Prober struct {
	timeout     time.Duration
	concurrency int
	resolver    Resolver
	transport   http.RoundTripper
	// insecure 只在证书校验失败后使用，见 probe。
	insecure http.RoundTripper
}

// NewProber 建一个探测器。
func NewProber(opts ...Option) *Prober {
	p := &Prober{
		timeout:     DefaultTimeout,
		concurrency: DefaultConcurrency,
		resolver:    netResolver{},
		transport:   probeTransport(false),
		insecure:    probeTransport(true),
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// probeTransport 建一次探测用的传输层：不复用连接（每个域名只问一两次），
// insecure 打开时跳过证书校验——它只服务于证书校验失败后的重试。
func probeTransport(insecure bool) http.RoundTripper {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
		MaxIdleConns:          32,
		IdleConnTimeout:       30 * time.Second,
		DisableKeepAlives:     true,
	}
	if insecure {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return transport
}

// Check 探测一个域名或 URL。
func (p *Prober) Check(ctx context.Context, raw string) Result {
	result := Result{Domain: strings.TrimSpace(raw), PageKind: PageUnknown, Grade: GradeInvalid}

	target, err := parseTarget(raw)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.ProbedURL = target.urls[0]

	probeCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	addrs, lookupErr := p.resolver.LookupIP(probeCtx, target.host)
	addrs = uniqueAddrs(addrs)
	if len(addrs) > 0 {
		result.Resolved = true
		result.IPs = addrStrings(addrs)
		for _, addr := range addrs {
			if isPrivate(addr) {
				result.PrivateResolution = true
				break
			}
		}
		result.PTR, result.CloudHint = p.reverseLookup(probeCtx, addrs)
	}
	if !result.Resolved {
		result.Grade = GradeUnresolved
		if lookupErr != nil {
			result.Error = lookupErr.Error()
		}
		return result
	}

	var best *probeOutcome
	var lastErr error
	for _, candidate := range target.urls {
		outcome, probeErr := p.probe(probeCtx, candidate)
		if probeErr != nil {
			lastErr = probeErr
			continue
		}
		best = &outcome
		break
	}
	if best == nil {
		result.Grade = GradeUnreachable
		if lastErr != nil {
			result.Error = lastErr.Error()
		}
		return result
	}

	result.ProbedURL = best.url
	result.Reachable = true
	result.StatusCode = best.status
	result.FinalURL = best.finalURL
	result.Title = best.title
	result.Server = best.server
	result.ContentType = best.contentType
	result.TLSChecked = best.tlsChecked
	result.TLSVerified = best.tlsVerified
	result.TLSError = best.tlsError
	result.PageKind, result.PageKindReason = classifyPage(best.status, best.title, best.body)
	if best.status >= 500 {
		result.Grade = GradeRespondingError
	} else {
		result.Grade = GradePublic
	}
	result.Tags = priorityTags(result, target.host)
	return result
}

// CheckAll 并发探测一批域名，最后按批内基线补"独立 IP 段"判定。
// 输入保持原顺序返回，调用方能直接和输入清单对齐。
func (p *Prober) CheckAll(ctx context.Context, domains []string) []Result {
	results := make([]Result, len(domains))
	limit := p.concurrency
	if limit <= 0 {
		limit = DefaultConcurrency
	}
	semaphore := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for index, domain := range domains {
		wg.Add(1)
		semaphore <- struct{}{}
		go func(index int, domain string) {
			defer wg.Done()
			defer func() { <-semaphore }()
			results[index] = p.Check(ctx, domain)
		}(index, domain)
	}
	wg.Wait()
	markUnusualSegments(results)
	return results
}
