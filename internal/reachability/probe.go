package reachability

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// probeOutcome 是一次成功 HTTP 往返拿到的事实。
type probeOutcome struct {
	url         string
	status      int
	finalURL    string
	server      string
	contentType string
	title       string
	body        string
	tlsChecked  bool
	tlsVerified bool
	tlsError    string
}

// probe 请求一个候选 URL。https 上证书校验失败时用跳过校验的传输层重试一次：
// 服务器确实在提供页面，只是证书不被信任，这个事实本身有价值，所以先重试拿回
// 页面，再把 tls_verified=false 和失败原因一起报出去。其他失败不重试。
func (p *Prober) probe(ctx context.Context, target string) (probeOutcome, error) {
	outcome, err := p.fetch(ctx, target, p.transport)
	if err == nil {
		return outcome, nil
	}
	if !isCertificateError(err) {
		return probeOutcome{}, err
	}
	retry, retryErr := p.fetch(ctx, target, p.insecure)
	if retryErr != nil {
		// 两个事实都要留证据：这次不通的原因是证书，重试也没成功。
		return probeOutcome{}, fmt.Errorf("%w（跳过证书校验重试仍失败：%v）", err, retryErr)
	}
	retry.tlsError = err.Error()
	return retry, nil
}

// fetch 发一次 GET 并把响应读成事实。正文只读前 maxBodyBytes，用来找标题和
// 结构特征；读正文失败不算请求失败，服务器已经响应了这个事实仍然成立。
func (p *Prober) fetch(ctx context.Context, target string, transport http.RoundTripper) (probeOutcome, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return probeOutcome{}, err
	}
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Accept", "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8")

	client := &http.Client{
		Transport: transport,
		// 每一跳都必须重新校验目标：只校验用户输入的那个 URL，攻击者用一次
		// 302 就能把请求引到 127.0.0.1 或内网地址上。
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("重定向超过 %d 次", maxRedirects)
			}
			if validateErr := p.validateRequestURL(req); validateErr != nil {
				return validateErr
			}
			return nil
		},
	}

	response, err := client.Do(request)
	if err != nil {
		return probeOutcome{}, err
	}
	defer response.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxBodyBytes))
	if readErr != nil {
		body = nil
	}

	outcome := probeOutcome{
		url:         target,
		status:      response.StatusCode,
		finalURL:    response.Request.URL.String(),
		server:      response.Header.Get("Server"),
		contentType: response.Header.Get("Content-Type"),
		body:        string(body),
	}
	outcome.title = extractTitle(outcome.body)
	if response.TLS != nil {
		outcome.tlsChecked = true
		outcome.tlsVerified = len(response.TLS.VerifiedChains) > 0
	}
	return outcome, nil
}

// validateRequestURL 对即将发出的请求（包括每一跳重定向）做与 Check 相同的
// 主机校验：解析结果里只要有一个非公网地址就拒绝。
func (p *Prober) validateRequestURL(req *http.Request) error {
	if req == nil || req.URL == nil {
		return fmt.Errorf("重定向目标为空")
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return fmt.Errorf("不允许重定向到协议 %q", req.URL.Scheme)
	}
	host := req.URL.Hostname()
	if host == "" {
		return fmt.Errorf("重定向目标没有主机名")
	}
	if p.allowPrivate {
		return nil
	}
	_, err := resolvePublicAddrs(req.Context(), p.resolver, host)
	return err
}

// isCertificateError 判断失败是不是证书校验引起的。只有这一类失败值得跳过
// 校验重试一次，别的失败（超时、拒绝连接、DNS）重试只是白等。
func isCertificateError(err error) bool {
	var verificationErr *tls.CertificateVerificationError
	if errors.As(err, &verificationErr) {
		return true
	}
	var unknownAuthorityErr x509.UnknownAuthorityError
	if errors.As(err, &unknownAuthorityErr) {
		return true
	}
	var hostnameErr x509.HostnameError
	if errors.As(err, &hostnameErr) {
		return true
	}
	var invalidErr x509.CertificateInvalidError
	return errors.As(err, &invalidErr)
}

// target 是一个输入解析出的候选请求。urls 按尝试顺序排列：没写协议时 https
// 在前、http 兜底；写了协议就只试写的那一个。host 用于 DNS 查询和标签匹配，
// 不带端口。
type target struct {
	host string
	urls []string
}

// parseTarget 解析一个域名或 URL。空输入报错；协议只接受 http/https；不带协议
// 的输入必须像域名（有 IP 或含点），单独一个词不当域名用。
func parseTarget(raw string) (target, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return target{}, errors.New("目标为空")
	}

	if strings.Contains(trimmed, "://") {
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return target{}, fmt.Errorf("解析 URL 失败：%w", err)
		}
		if parsed.Scheme != "http" && parsed.Scheme != "https" {
			return target{}, fmt.Errorf("不支持的协议 %q", parsed.Scheme)
		}
		if parsed.Hostname() == "" {
			return target{}, fmt.Errorf("URL %q 没有主机名", trimmed)
		}
		return target{host: parsed.Hostname(), urls: []string{parsed.String()}}, nil
	}

	parsed, err := url.Parse("https://" + trimmed)
	if err != nil || parsed.Hostname() == "" {
		return target{}, fmt.Errorf("目标 %q 不是域名或 URL", trimmed)
	}
	host := parsed.Hostname()
	if net.ParseIP(host) == nil && !strings.Contains(host, ".") {
		return target{}, fmt.Errorf("目标 %q 不是域名或 URL", trimmed)
	}
	return target{
		host: host,
		urls: []string{"https://" + trimmed, "http://" + trimmed},
	}, nil
}
