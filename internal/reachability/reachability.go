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
	"fmt"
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
	// MaxDomains 是单次批量探测的域名数上限的默认值，可被
	// reachability.max_domains 覆盖；API 层按 Prober.DomainLimit() 校验。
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

// WithMaxDomains 设置单次批量探测的域名数上限。<=0 表示用内置默认值 MaxDomains。
func WithMaxDomains(n int) Option {
	return func(p *Prober) {
		if n > 0 {
			p.maxDomains = n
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
	// maxDomains 是单次批量探测的域名数上限。0 表示用包级默认值 MaxDomains，
	// 装配方（配置 reachability.max_domains）在 NewProber 时按 WithMaxDomains 设置。
	maxDomains int
	resolver   Resolver
	transport  http.RoundTripper
	// insecure 只在证书校验失败后使用，见 probe。
	insecure http.RoundTripper
	// allowPrivate 只给包内测试用：httptest 服务器只能监听回环地址。生产路径
	// 永远为 false，SSRF 防护因此不依赖调用方记得打开。
	allowPrivate bool
}

// Limits 是探测器当前的算力边界。技能描述与 API 的参数说明都按它生成，所以
// 部署改一个值，两处说法同时跟着改，不会出现"文档说 200、实际只收 50"。
type Limits struct {
	// Timeout 是单个域名从解析到读完响应的总预算。
	Timeout time.Duration
	// Concurrency 是批量探测的并发上限。
	Concurrency int
	// MaxDomains 是单次批量探测的域名数上限。
	MaxDomains int
}

// Limits 返回这台探测器实际生效的算力边界。没被装配方覆盖的项是包级默认值。
func (p *Prober) Limits() Limits {
	limits := Limits{Timeout: DefaultTimeout, Concurrency: DefaultConcurrency, MaxDomains: MaxDomains}
	if p.timeout > 0 {
		limits.Timeout = p.timeout
	}
	if p.concurrency > 0 {
		limits.Concurrency = p.concurrency
	}
	if p.maxDomains > 0 {
		limits.MaxDomains = p.maxDomains
	}
	return limits
}

// DomainLimit 返回单次批量探测的域名数上限，是 Limits().MaxDomains 的简写。
func (p *Prober) DomainLimit() int { return p.Limits().MaxDomains }

// NewProber 建一个探测器。
func NewProber(opts ...Option) *Prober {
	p := &Prober{
		timeout:     DefaultTimeout,
		concurrency: DefaultConcurrency,
		resolver:    netResolver{},
	}
	for _, opt := range opts {
		opt(p)
	}
	// 传输层在选项都应用完之后建：它内部的几个超时按最终生效的单域预算派生，
	// 所以 WithTimeout 调大预算时，拨号与等响应头会一起放宽。建早了就会出现
	// "预算调到 60 秒、等响应头还是 8 秒"这种旋钮管不住自己承诺的事。
	//
	// 只在调用方没有注入传输层时才建：WithTransport 是测试替换探测行为的入口，
	// 这里无条件覆盖会把注入的桩服务悄悄换回真的网络客户端。
	budget := p.timeout
	if budget <= 0 {
		budget = DefaultTimeout
	}
	if p.transport == nil {
		p.transport = probeTransport(false, budget, p.resolver, p.allowPrivate)
	}
	p.insecure = probeTransport(true, budget, p.resolver, p.allowPrivate)
	return p
}

// withAllowPrivateTargets 打开私网目标放行，只用于包内测试。
func withAllowPrivateTargets() Option {
	return func(p *Prober) { p.allowPrivate = true }
}

// transportBudget 把单域总预算拆成传输层的三个超时。比例取的是"预算 10 秒时
// 恰好等于此前写死的 5 秒 / 5 秒 / 8 秒"，所以默认行为不变，变的是预算被调大或
// 调小时它们跟着走——它们是预算的组成部分，不是另一套独立常数。
//
// 返回拨号、TLS 握手、等响应头三个超时。等响应头留出 1/5 是给"连上了但对端迟迟
// 不吐第一个字节"那种情况：那仍然算这次探测失败，只是别在预算还没用完时就先被
// 传输层砍掉，否则对外报的失败原因会指向一个调用方没配过的值。
//
// 两个约束都有实测依据（2026-10-12，github / baidu / cloudflare / stackoverflow
// 四个站各三次，见 transport_budget_test.go 的回归数字）：
//  1. 每个子超时都要明显大于真实耗时。实测最慢的一批：建连 1153ms、TLS 握手
//     1260ms、首字节 1678ms。默认预算下半数是 5 秒、等响应头是 8 秒，各留了 4 到
//     5 倍余量——网络慢四五倍也不会被传输层提前砍掉。
//  2. 每个子超时都必须小于总预算。4/5 < 1，所以任何预算下三个子超时都轮得到
//     "由它来失败"；否则总预算先到期，超出的那个子超时成了永远不生效的死代码。
//     整个探测另有一道 context.WithTimeout 兜底（见 probeOnce），所以三者相加
//     超过预算也不会让单域超过承诺的秒数。
func transportBudget(budget time.Duration) (dial, tlsHandshake, responseHeader time.Duration) {
	return budget / 2, budget / 2, budget * 4 / 5
}

// probeTransport 建一次探测用的传输层：不复用连接（每个域名只问一两次），
// insecure 打开时跳过证书校验——它只服务于证书校验失败后的重试。
//
// 两个关键安全约束：
//  1. Proxy 为 nil。用环境变量代理时，DialContext 收到的是代理地址而不是目标
//     地址，下面的拨号校验会被整个绕过；探测只需要直连，所以显式关掉代理。
//  2. DialContext 走 guardedDialer，对真正要拨的 IP 再校验一次。DNS 解析和
//     拨号之间有时间差，只靠 Check 里的解析结果挡不住 DNS rebinding。
func probeTransport(insecure bool, budget time.Duration, resolver Resolver, allowPrivate bool) http.RoundTripper {
	dial, tlsHandshake, responseHeader := transportBudget(budget)
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           guardedDialer{inner: &net.Dialer{Timeout: dial}, resolver: resolver, allowPrivate: allowPrivate}.DialContext,
		TLSHandshakeTimeout:   tlsHandshake,
		ResponseHeaderTimeout: responseHeader,
		MaxIdleConns:          32,
		// 连接不复用（DisableKeepAlives），这个值不参与单域预算。
		IdleConnTimeout:   30 * time.Second,
		DisableKeepAlives: true,
	}
	if insecure {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return transport
}

// guardedDialer 在真正拨号前把主机名重新解析并校验，只拨校验通过的 IP 字面量。
// TLS SNI 仍取请求里的原始主机名，所以证书校验口径不变。
type guardedDialer struct {
	inner        *net.Dialer
	resolver     Resolver
	allowPrivate bool
}

func (d guardedDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if d.inner == nil {
		d.inner = &net.Dialer{}
	}
	if d.allowPrivate {
		return d.inner.DialContext(ctx, network, address)
	}
	if d.resolver == nil {
		return nil, fmt.Errorf("拨号校验缺少 DNS 解析器")
	}
	addrs, err := resolvePublicAddrs(ctx, d.resolver, host)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, addr := range addrs {
		conn, dialErr := d.inner.DialContext(ctx, network, net.JoinHostPort(addr.String(), port))
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
	}
	return nil, lastErr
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
	}
	if !result.Resolved {
		result.Grade = GradeUnresolved
		if lookupErr != nil {
			result.Error = lookupErr.Error()
		}
		return result
	}
	// 解析到非公网地址就到此为止：不发 HTTP、不做 PTR 反查（反查本身也是一次
	// 对内部地址的探测）。拨号层还会用同一套规则再校验一次，见 guardedDialer。
	if result.PrivateResolution && !p.allowPrivate {
		result.Grade = GradeUnreachable
		result.Error = (&blockedAddressError{host: target.host, addrs: addrs}).Error()
		return result
	}
	result.PTR, result.CloudHint = p.reverseLookup(probeCtx, addrs)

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
