package pdtools

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ElaineRosa6/unimap-v2/internal/verifier"
)

// ValidationError marks caller input validation failures so HTTP handlers can
// map them to 400 Bad Request rather than 500 Internal Server Error.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// IsValidationError reports whether err represents a client input validation failure.
func IsValidationError(err error) bool {
	var ve *ValidationError
	return errors.As(err, &ve)
}

func newValidationError(format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...)}
}

var (
	domainRegex     = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9\-]*[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9\-]*[a-zA-Z0-9])?)*\.[a-zA-Z]{2,}$`)
	portRegex       = regexp.MustCompile(`^[\d,\-:]+$`)
	toolSourceRegex = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
)

func isRestrictedPrefix(prefix netip.Prefix) bool {
	return verifier.IsRestrictedPrefix(prefix)
}

func isRestrictedAddr(addr netip.Addr) bool {
	return verifier.IsRestrictedIP(addr)
}

func validateDomain(domain string) error {
	domain = strings.TrimSpace(domain)
	if domain == "" {
		return newValidationError("domain is required")
	}
	if strings.HasPrefix(domain, "-") {
		return newValidationError("domain must not start with '-'")
	}
	if strings.ContainsAny(domain, "\n\r\x00") {
		return newValidationError("domain contains illegal characters")
	}
	if addr, err := netip.ParseAddr(domain); err == nil {
		if isRestrictedAddr(addr) {
			return newValidationError("restricted IP address is not allowed: %s", domain)
		}
		return nil
	}
	if !domainRegex.MatchString(domain) {
		return newValidationError("invalid domain or IP format: %s", domain)
	}
	return nil
}

// ValidateDomainTarget extracts a host from a raw engine asset host string and
// verifies it is a valid non-IP, public domain suitable for subfinder.
func ValidateDomainTarget(raw string) (string, error) {
	host := strings.TrimSpace(raw)
	if host == "" {
		return "", newValidationError("domain is required")
	}
	if strings.HasPrefix(host, "-") {
		return "", newValidationError("domain must not start with '-'")
	}
	if strings.ContainsAny(host, "\n\r\x00") {
		return "", newValidationError("domain contains illegal characters")
	}
	if strings.Contains(host, "://") {
		parsed, err := url.Parse(host)
		if err != nil || parsed.Host == "" {
			return "", newValidationError("invalid domain target: %s", raw)
		}
		host = parsed.Hostname()
	} else {
		if idx := strings.IndexAny(host, "/?#"); idx >= 0 {
			host = host[:idx]
		}
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
	}
	host = strings.TrimSuffix(strings.Trim(strings.TrimSpace(host), "[]"), ".")
	if addr, err := netip.ParseAddr(host); err == nil && addr.IsValid() {
		return "", newValidationError("bare IP address is not a domain: %s", raw)
	}
	if err := validateDomain(host); err != nil {
		return "", err
	}
	return host, nil
}

func validateTarget(target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return newValidationError("target is required")
	}
	if strings.HasPrefix(target, "-") {
		return newValidationError("target must not start with '-'")
	}
	if strings.ContainsAny(target, "\n\r\x00") {
		return newValidationError("target contains illegal characters")
	}
	return validateTargetHostPublic(target)
}

func validateTargetHostPublic(target string) error {
	host := strings.TrimSpace(target)
	if strings.Contains(host, "://") {
		parsed, err := url.Parse(host)
		if err != nil || parsed.Host == "" {
			return newValidationError("invalid URL target: %s", target)
		}
		if parsed.User != nil {
			return newValidationError("URL target must not contain userinfo: %s", target)
		}
		if parsed.Scheme != "http" && parsed.Scheme != "https" {
			return newValidationError("unsupported URL scheme: %s", parsed.Scheme)
		}
		host = parsed.Hostname()
	} else {
		if strings.Contains(host, "@") {
			return newValidationError("target must not contain userinfo: %s", target)
		}
		if prefix, err := netip.ParsePrefix(host); err == nil {
			if isRestrictedPrefix(prefix) {
				return newValidationError("restricted CIDR is not allowed: %s", target)
			}
			return nil
		}
		if idx := strings.IndexAny(host, "/?#"); idx >= 0 {
			host = host[:idx]
		}
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
	}
	host = strings.TrimSuffix(strings.Trim(strings.TrimSpace(host), "[]"), ".")
	if host == "" {
		return newValidationError("invalid target host: %s", target)
	}
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return newValidationError("localhost target is not allowed: %s", target)
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if isRestrictedAddr(addr) {
			return newValidationError("restricted IP target is not allowed: %s", target)
		}
		return nil
	}
	if !domainRegex.MatchString(host) {
		return newValidationError("invalid target host: %s", target)
	}
	return nil
}

func validatePorts(ports string) error {
	if ports == "" {
		return nil
	}
	if strings.HasPrefix(ports, "-") {
		return newValidationError("ports must not start with '-'")
	}
	if !portRegex.MatchString(ports) {
		return newValidationError("invalid port format: %s", ports)
	}
	for _, token := range strings.Split(ports, ",") {
		if token == "" {
			return newValidationError("invalid port format: empty token in %s", ports)
		}
		if strings.Contains(token, "-") {
			bounds := strings.Split(token, "-")
			if len(bounds) != 2 || bounds[0] == "" || bounds[1] == "" {
				return newValidationError("invalid port range: %s", token)
			}
			startPort, err1 := strconv.Atoi(bounds[0])
			endPort, err2 := strconv.Atoi(bounds[1])
			if err1 != nil || err2 != nil || startPort < 1 || endPort > 65535 || startPort > endPort {
				return newValidationError("invalid port range: %s", token)
			}
			continue
		}
		port, err := strconv.Atoi(token)
		if err != nil || port < 1 || port > 65535 {
			return newValidationError("invalid port number: %s", token)
		}
	}
	return nil
}

func validateToolSource(source string) error {
	source = strings.TrimSpace(source)
	if !toolSourceRegex.MatchString(source) {
		return newValidationError("invalid source name: %s", source)
	}
	return nil
}

func validateScanMode(mode string) error {
	switch mode {
	case "", "syn", "connect":
		return nil
	default:
		return newValidationError("invalid scan mode: %s", mode)
	}
}

func validateFilePath(path, paramName string) error {
	if path == "" {
		return nil
	}
	if strings.ContainsRune(path, '\x00') || strings.Contains(path, "..") {
		return newValidationError("%s: path traversal not allowed", paramName)
	}
	if strings.HasPrefix(path, "-") {
		return newValidationError("%s must not start with '-'", paramName)
	}
	return nil
}

func validateTemplatesPath(templatesPath, allowedRoot string) (string, error) {
	if templatesPath == "" {
		return "", nil
	}
	if strings.Contains(templatesPath, "://") {
		return "", newValidationError("templatesPath: remote URLs are not allowed")
	}
	if err := validateFilePath(templatesPath, "templatesPath"); err != nil {
		return "", err
	}
	if strings.TrimSpace(allowedRoot) == "" {
		return "", newValidationError("custom templates_path requires configured templates directory")
	}
	absRoot, err := filepath.Abs(allowedRoot)
	if err != nil {
		return "", newValidationError("resolve templates root: %v", err)
	}
	candidate := templatesPath
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(absRoot, candidate)
	}
	absTarget, err := filepath.Abs(candidate)
	if err != nil {
		return "", newValidationError("resolve templates path: %v", err)
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", newValidationError("templatesPath escapes configured templates directory")
	}
	if resolvedRoot, err := filepath.EvalSymlinks(absRoot); err == nil {
		if resolvedTarget, err := filepath.EvalSymlinks(absTarget); err == nil {
			sRel, sErr := filepath.Rel(resolvedRoot, resolvedTarget)
			if sErr != nil || sRel == ".." || strings.HasPrefix(sRel, ".."+string(filepath.Separator)) || filepath.IsAbs(sRel) {
				return "", newValidationError("templatesPath symlink escapes configured templates directory")
			}
		}
	}
	return absTarget, nil
}

func validateDNSServers(servers []string) error {
	for _, s := range servers {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return newValidationError("dns server must not be empty")
		}
		if strings.HasPrefix(trimmed, "-") {
			return newValidationError("dns server must not start with '-'")
		}
		if strings.ContainsAny(trimmed, ",\n\r\x00") {
			return newValidationError("dns server contains illegal characters: %s", trimmed)
		}
		var addr netip.Addr
		if ap, err := netip.ParseAddrPort(trimmed); err == nil {
			addr = ap.Addr()
		} else if a, err := netip.ParseAddr(trimmed); err == nil {
			addr = a
		} else {
			return newValidationError("invalid dns server IP: %s", trimmed)
		}
		if isRestrictedAddr(addr) {
			return newValidationError("restricted dns server IP is not allowed: %s", trimmed)
		}
	}
	return nil
}

func validateHTTPPaths(paths []string) error {
	for _, p := range paths {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			return newValidationError("http path must not be empty")
		}
		if strings.HasPrefix(trimmed, "-") {
			return newValidationError("http path must not start with '-'")
		}
		if strings.ContainsAny(trimmed, ",\n\r\x00") {
			return newValidationError("http path contains illegal characters: %s", trimmed)
		}
	}
	return nil
}

func validatePublicCIDR(cidr string) error {
	cidr = strings.TrimSpace(cidr)
	if cidr == "" {
		return newValidationError("cidr is required")
	}
	if strings.HasPrefix(cidr, "-") {
		return newValidationError("cidr must not start with '-'")
	}
	if strings.ContainsAny(cidr, "\n\r\x00") {
		return newValidationError("cidr contains illegal characters")
	}
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil {
		return newValidationError("invalid CIDR format: %s", cidr)
	}
	if isRestrictedPrefix(prefix) {
		return newValidationError("restricted CIDR is not allowed: %s", cidr)
	}
	return nil
}

func validateSafeToolArgs(args []string) error {
	for _, arg := range args {
		if strings.ContainsAny(arg, "\n\r\x00") {
			return newValidationError("tool argument contains illegal control characters")
		}
		lower := strings.ToLower(strings.TrimSpace(arg))
		flagName, _, _ := strings.Cut(lower, "=")
		trimmed := strings.TrimPrefix(flagName, "--")
		if trimmed == flagName {
			trimmed = strings.TrimPrefix(flagName, "-")
		}
		switch trimmed {
		case "l", "list", "il", "config", "pc", "provider-config", "o", "output", "r", "resolvers", "u", "host", "target", "cidr", "resume":
			return newValidationError("restricted tool flag is not allowed: %s", arg)
		}
		// 拒绝单横杠粘连值（如 -o/tmp/out、-l/etc/passwd、-uhttp://...、-r127.0.0.1）
		if strings.HasPrefix(flagName, "-") && !strings.HasPrefix(flagName, "--") && len(flagName) > 2 {
			switch flagName[:2] {
			case "-l", "-o", "-r", "-u":
				return newValidationError("restricted tool flag is not allowed: %s", arg)
			}
		}
	}
	return nil
}
