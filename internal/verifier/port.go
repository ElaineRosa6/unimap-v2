package verifier

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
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

// VerificationStrategy defines the verification depth
type VerificationStrategy string

const (
	StrategyQuick VerificationStrategy = "quick"
	StrategyFull  VerificationStrategy = "full"
	StrategyDeep  VerificationStrategy = "deep"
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
	Mode           VerificationStrategy
	ConnectTimeout time.Duration
	ReadTimeout    time.Duration
	Concurrency    int
	RateLimit      time.Duration
	Probes         []ProtocolProbe
}

// NewPortVerifier creates a new port verifier
func NewPortVerifier(opts ...func(*PortVerifier)) *PortVerifier {
	v := &PortVerifier{
		Mode:           StrategyFull,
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

// DefaultProbes returns standard protocol probes
func DefaultProbes() []ProtocolProbe {
	return []ProtocolProbe{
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
			Name:     "FTP",
			Payload:  nil,
			Service:  "ftp",
			Match:    regexp.MustCompile(`^220 `),
			Priority: 7,
		},
		{
			Name:     "SMTP",
			Payload:  nil,
			Service:  "smtp",
			Match:    regexp.MustCompile(`^220 `),
			Priority: 6,
		},
	}
}

// VerifyBatch verifies multiple assets concurrently
func (v *PortVerifier) VerifyBatch(ctx context.Context, assets []*model.Asset) []*model.Asset {
	sem := make(chan struct{}, v.Concurrency)
	var wg sync.WaitGroup
	var mu sync.Mutex

	results := make([]*model.Asset, len(assets))

	for i, asset := range assets {
		wg.Add(1)

		go func(idx int, a *model.Asset) {
			defer wg.Done()

			sem <- struct{}{}
			defer func() { <-sem }()

			select {
			case <-ctx.Done():
				return
			case <-time.After(v.RateLimit):
			}

			result := v.Verify(ctx, a)
			mu.Lock()
			results[idx] = result
			mu.Unlock()
		}(i, asset)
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
	conn.SetReadDeadline(time.Now().Add(v.ReadTimeout))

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

	for _, probe := range v.Probes {
		if probe.Payload != nil {
			if _, err := conn.Write(probe.Payload); err != nil {
				continue
			}
		}

		n, err := conn.Read(buf)
		if err != nil && n == 0 {
			continue
		}

		banner = string(buf[:n])

		if probe.Match != nil && probe.Match.MatchString(banner) {
			protocol = probe.Service
			service = probe.Service
			version = extractVersion(banner)
			return
		}

		if isHTTP(banner) {
			protocol = "http"
			service = "http"
			version = extractHTTPVersion(banner)
			return
		}

		if strings.HasPrefix(banner, "SSH-") {
			protocol = "ssh"
			service = "ssh"
			version = extractSSHVersion(banner)
			return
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
