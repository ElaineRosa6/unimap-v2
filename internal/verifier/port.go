package verifier

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
)

// PortStatus represents the status of a port
type PortStatus string

const (
	StatusOpen     PortStatus = "open"
	StatusClosed   PortStatus = "closed"
	StatusFiltered PortStatus = "filtered"
	StatusUnknown  PortStatus = "unknown"
)

// ProtocolProbe defines a protocol detection probe
type ProtocolProbe struct {
	Name     string
	Payload  []byte
	Match    *regexp.Regexp
	Service  string
	Priority int
}

// PortVerifier verifies port liveness and identifies protocols
type PortVerifier struct {
	ConnectTimeout time.Duration
	ReadTimeout    time.Duration
	Concurrency    int
	RateLimit      time.Duration
	Probes         []ProtocolProbe
	AllowPrivateIP bool
}

// WithAllowPrivateIP permits dialing private/loopback IPs (for local tests only).
func WithAllowPrivateIP(allow bool) func(*PortVerifier) {
	return func(v *PortVerifier) { v.AllowPrivateIP = allow }
}

// AllowsPrivateIP reports whether this verifier allows probing restricted IPs.
func (v *PortVerifier) AllowsPrivateIP() bool {
	return v != nil && v.AllowPrivateIP
}

var (
	cgnatPrefix        = netip.MustParsePrefix("100.64.0.0/10")
	restrictedPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("10.0.0.0/8"),
		cgnatPrefix,
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("224.0.0.0/4"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("::/128"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("::ffff:0:0/96"),
		netip.MustParsePrefix("fc00::/7"),
		netip.MustParsePrefix("fe80::/10"),
		netip.MustParsePrefix("ff00::/8"),
	}
)

// IsRestrictedPrefix reports whether prefix overlaps any private, loopback,
// link-local, CGNAT, ULA, multicast, or unspecified network.
func IsRestrictedPrefix(prefix netip.Prefix) bool {
	if !prefix.IsValid() {
		return true
	}
	p := prefix.Masked()
	if IsRestrictedIP(p.Addr()) {
		return true
	}
	for _, restricted := range restrictedPrefixes {
		if p.Overlaps(restricted) {
			return true
		}
	}
	return false
}

// IsRestrictedIP reports whether addr is invalid, loopback, private, link-local,
// unspecified, multicast, IPv6 ULA, or CGNAT.
func IsRestrictedIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return true
	}
	if addr.Is6() && addr.As16()[0]&0xfe == 0xfc {
		return true
	}
	if cgnatPrefix.Contains(addr) {
		return true
	}
	for _, prefix := range restrictedPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return addr.IsPrivate() ||
		addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsUnspecified() ||
		addr.IsMulticast()
}

// Options 是端口验证的探测参数，对应配置里的 verifier 段。
//
// 零值字段表示"用 NewPortVerifier 里的内置默认值"，所以装配方可以把配置原样转
// 一份进来，不必自己判断哪一项没配。
type Options struct {
	ConnectTimeout time.Duration
	ReadTimeout    time.Duration
	Concurrency    int
	RateLimit      time.Duration
}

// WithOptions 返回一个把 Options 应用到验证器上的构造选项。
func WithOptions(opts Options) func(*PortVerifier) {
	return func(v *PortVerifier) { v.Configure(opts) }
}

// Configure 用 opts 覆盖探测参数，只覆盖大于 0 的字段：没配的那一项保留
// NewPortVerifier 里的内置默认值。它在装配期调用，之后不再改。
func (v *PortVerifier) Configure(opts Options) {
	if opts.ConnectTimeout > 0 {
		v.ConnectTimeout = opts.ConnectTimeout
	}
	if opts.ReadTimeout > 0 {
		v.ReadTimeout = opts.ReadTimeout
	}
	if opts.Concurrency > 0 {
		v.Concurrency = opts.Concurrency
	}
	if opts.RateLimit > 0 {
		v.RateLimit = opts.RateLimit
	}
}

// NewPortVerifier creates a new port verifier
func NewPortVerifier(opts ...func(*PortVerifier)) *PortVerifier {
	v := &PortVerifier{
		ConnectTimeout: 5 * time.Second,
		ReadTimeout:    3 * time.Second,
		Concurrency:    100,
		RateLimit:      10 * time.Millisecond,
		Probes:         DefaultProbes(),
	}

	for _, opt := range opts {
		opt(v)
	}

	return v
}

var defaultProtocolProbes = []ProtocolProbe{
	{
		Name:     "HTTP",
		Payload:  []byte("GET / HTTP/1.0\r\n\r\n"),
		Service:  "http",
		Match:    regexp.MustCompile(`HTTP/\d\.\d`),
		Priority: 10,
	},
	{
		Name:     "SSH",
		Payload:  nil,
		Service:  "ssh",
		Match:    regexp.MustCompile(`^SSH-\d`),
		Priority: 8,
	},
	{
		Name:     "SMTP",
		Payload:  nil,
		Service:  "smtp",
		Match:    regexp.MustCompile(`(?i)^220[- ].*(?:E?SMTP)`),
		Priority: 7,
	},
	{
		Name:     "FTP",
		Payload:  nil,
		Service:  "ftp",
		Match:    regexp.MustCompile(`^220[- ]`),
		Priority: 6,
	},
}

// DefaultProbes returns standard protocol probes
func DefaultProbes() []ProtocolProbe {
	out := make([]ProtocolProbe, len(defaultProtocolProbes))
	copy(out, defaultProtocolProbes)
	return out
}

// VerifyBatch verifies multiple assets concurrently using a bounded worker pool.
func (v *PortVerifier) VerifyBatch(ctx context.Context, assets []*model.Asset) []*model.Asset {
	if len(assets) == 0 {
		return []*model.Asset{}
	}
	concurrency := v.Concurrency
	if concurrency <= 0 {
		concurrency = 1
	}
	if concurrency > len(assets) {
		concurrency = len(assets)
	}

	results := make([]*model.Asset, len(assets))
	jobs := make(chan int, len(assets))
	for i := range assets {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if ctx.Err() != nil {
					return
				}
				if v.RateLimit > 0 {
					select {
					case <-ctx.Done():
						return
					case <-time.After(v.RateLimit):
					}
				}
				results[idx] = v.Verify(ctx, assets[idx])
			}
		}()
	}

	wg.Wait()

	validResults := make([]*model.Asset, 0, len(results))
	for _, r := range results {
		if r != nil {
			validResults = append(validResults, r)
		}
	}

	return validResults
}

// Verify verifies a single asset
func (v *PortVerifier) Verify(ctx context.Context, asset *model.Asset) *model.Asset {
	if asset == nil {
		return nil
	}
	if ctx.Err() != nil {
		asset.Verification = failureEvidence(ctx, ctx.Err())
		return asset
	}
	addr, parseErr := netip.ParseAddr(strings.TrimSpace(asset.IP))
	if parseErr != nil {
		asset.Verification = &model.Verification{
			Status:         string(StatusUnknown),
			Confidence:     0,
			CurrentStatus:  "invalid_ip",
			OriginalStatus: "unknown",
			StatusChanged:  false,
			VerifiedAt:     time.Now(),
		}
		return asset
	}
	if !v.AllowPrivateIP && IsRestrictedIP(addr) {
		asset.Verification = &model.Verification{
			Status:         string(StatusUnknown),
			Confidence:     0,
			CurrentStatus:  "blocked_private_ip",
			OriginalStatus: "unknown",
			StatusChanged:  false,
			VerifiedAt:     time.Now(),
		}
		return asset
	}

	startTime := time.Now()

	conn, dialTime, err := v.dialTCP(ctx, asset.IP, asset.Port)
	if err != nil {
		asset.Verification = failureEvidence(ctx, err)
		return asset
	}
	defer conn.Close()

	responseTime := time.Since(startTime)

	protocol, service, version, banner := v.identifyProtocol(conn, asset.Port)

	asset.Verification = &model.Verification{
		Status:         string(StatusOpen),
		Confidence:     0.95,
		CurrentStatus:  "open",
		OriginalStatus: "open",
		StatusChanged:  false,
		ResponseTimeMs: responseTime.Milliseconds(),
		Service:        service,
		Version:        version,
		Fingerprint:    fmt.Sprintf("%s-%s-%s", service, version, protocol),
		VerifiedAt:     time.Now(),
		ExpiresAt:      time.Now().Add(24 * time.Hour),
	}

	_ = dialTime
	_ = banner

	return asset
}

// failureEvidence turns a failed dial into the evidence it actually provides.
// A refusal (RST) is the only failure that proves the port is closed: the
// remote host answered "nothing is listening here". A canceled context, an
// expired deadline, a dropped packet and an unreachable network say nothing
// about the port, so none of them may be recorded as closed. The previous code
// reported every dial error as a confident "closed" — including its own
// cancellation, which is a statement the verifier was in no position to make.
func failureEvidence(ctx context.Context, err error) *model.Verification {
	now := time.Now()
	unknown := func(current string, confidence float64) *model.Verification {
		return &model.Verification{
			Status:         string(StatusUnknown),
			Confidence:     confidence,
			CurrentStatus:  current,
			OriginalStatus: "unknown",
			StatusChanged:  false,
			VerifiedAt:     now,
		}
	}
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		// The caller stopped the run: no probe ever produced a verdict.
		return unknown("canceled", 0)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return &model.Verification{
			Status:         string(StatusFiltered),
			Confidence:     0.2,
			CurrentStatus:  "timeout",
			OriginalStatus: "unknown",
			StatusChanged:  false,
			VerifiedAt:     now,
		}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		// A silent timeout is consistent with filtering and with a slow or
		// unreachable host: it is not evidence that the port is closed.
		return &model.Verification{
			Status:         string(StatusFiltered),
			Confidence:     0.2,
			CurrentStatus:  "timeout",
			OriginalStatus: "unknown",
			StatusChanged:  false,
			VerifiedAt:     now,
		}
	}
	if errors.Is(err, errConnectionRefused) {
		return &model.Verification{
			Status:         string(StatusClosed),
			Confidence:     0.9,
			CurrentStatus:  "closed",
			OriginalStatus: "open",
			StatusChanged:  true,
			VerifiedAt:     now,
		}
	}
	// No route, DNS failure, network unreachable and anything else we have not
	// classified: inconclusive, not closed.
	return unknown("unreachable", 0)
}

// dialTCP performs TCP connection test
func (v *PortVerifier) dialTCP(ctx context.Context, ip string, port int) (net.Conn, time.Duration, error) {
	start := time.Now()

	dialer := &net.Dialer{
		Timeout: v.ConnectTimeout,
	}

	addr := net.JoinHostPort(ip, fmt.Sprintf("%d", port))
	conn, err := dialer.DialContext(ctx, "tcp", addr)

	return conn, time.Since(start), err
}

// identifyProtocol detects the protocol running on the connection
func (v *PortVerifier) identifyProtocol(conn net.Conn, port int) (protocol, service, version, banner string) {
	// 超时设置失败只意味着这次读取不被时间限制，探测结论不变，所以显式忽略。
	_ = conn.SetReadDeadline(time.Now().Add(v.ReadTimeout))

	buf := make([]byte, 4096)

	if port == 443 || port == 8443 {
		tlsConn := tls.Client(conn, &tls.Config{
			InsecureSkipVerify: true,
		})

		if err := tlsConn.Handshake(); err == nil {
			state := tlsConn.ConnectionState()
			protocol = "tls"
			service = "https"
			version = tlsVersionString(state.Version)

			if err := tlsConn.Close(); err != nil {
				_ = err
			}
			return
		}
	}

	// 先用短超时读取 server-speaks-first 协议的首包横幅并匹配被动探测规则，
	// 避免主动发送 HTTP 请求把 FTP/SMTP 的 220 欢迎横幅消费并丢弃。
	passiveTimeout := v.ReadTimeout
	if passiveTimeout > 300*time.Millisecond {
		passiveTimeout = 300 * time.Millisecond
	}
	_ = conn.SetReadDeadline(time.Now().Add(passiveTimeout))
	if n, err := conn.Read(buf); n > 0 && (err == nil || errors.Is(err, net.ErrClosed)) {
		banner = string(buf[:n])
		if matchedProto, matchedSvc, matchedVer, ok := matchBannerProbes(v.Probes, banner, true); ok {
			return matchedProto, matchedSvc, matchedVer, banner
		}
	}

	_ = conn.SetReadDeadline(time.Now().Add(v.ReadTimeout))
	for _, probe := range v.Probes {
		if probe.Payload == nil {
			continue
		}
		if _, err := conn.Write(probe.Payload); err != nil {
			continue
		}

		n, err := conn.Read(buf)
		if err != nil && n == 0 {
			continue
		}

		banner = string(buf[:n])
		if matchedProto, matchedSvc, matchedVer, ok := matchBannerProbes([]ProtocolProbe{probe}, banner, false); ok {
			return matchedProto, matchedSvc, matchedVer, banner
		}
	}

	if port == 80 || port == 8080 || port == 8000 {
		protocol = "http"
		service = "http"
	} else if port == 22 {
		protocol = "ssh"
		service = "ssh"
	} else if port == 21 {
		protocol = "ftp"
		service = "ftp"
	} else if port == 25 || port == 587 {
		protocol = "smtp"
		service = "smtp"
	} else if port == 3306 {
		protocol = "mysql"
		service = "mysql"
	} else if port == 5432 {
		protocol = "postgresql"
		service = "postgresql"
	} else if port == 6379 {
		protocol = "redis"
		service = "redis"
	} else {
		protocol = "unknown"
		service = "unknown"
	}

	return
}

func matchBannerProbes(probes []ProtocolProbe, banner string, passiveOnly bool) (protocol, service, version string, ok bool) {
	for _, probe := range probes {
		if passiveOnly && probe.Payload != nil {
			continue
		}
		if probe.Match != nil && probe.Match.MatchString(banner) {
			return probe.Service, probe.Service, extractVersion(banner), true
		}
	}
	if isHTTP(banner) {
		return "http", "http", extractHTTPVersion(banner), true
	}
	if strings.HasPrefix(banner, "SSH-") {
		return "ssh", "ssh", extractSSHVersion(banner), true
	}
	return "", "", "", false
}

func tlsVersionString(version uint16) string {
	switch version {
	case tls.VersionTLS10:
		return "1.0"
	case tls.VersionTLS11:
		return "1.1"
	case tls.VersionTLS12:
		return "1.2"
	case tls.VersionTLS13:
		return "1.3"
	default:
		return "unknown"
	}
}

func extractVersion(banner string) string {
	re := regexp.MustCompile(`(\d+\.\d+[\.\d]*)`)
	if matches := re.FindStringSubmatch(banner); len(matches) > 1 {
		return matches[1]
	}
	return ""
}

func extractHTTPVersion(banner string) string {
	re := regexp.MustCompile(`Server:\s*(\S+)`)
	if matches := re.FindStringSubmatch(banner); len(matches) > 1 {
		return matches[1]
	}
	return ""
}

func extractSSHVersion(banner string) string {
	re := regexp.MustCompile(`SSH-(\d+\.\d+[^\s]*)`)
	if matches := re.FindStringSubmatch(banner); len(matches) > 1 {
		return matches[1]
	}
	return ""
}

func isHTTP(banner string) bool {
	return strings.HasPrefix(banner, "HTTP/") ||
		strings.Contains(banner, "<html") ||
		strings.Contains(banner, "<!DOCTYPE")
}
