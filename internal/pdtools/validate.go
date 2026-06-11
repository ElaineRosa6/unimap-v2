package pdtools

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	domainRegex = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9\-]*[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9\-]*[a-zA-Z0-9])?)*\.[a-zA-Z]{2,}$`)
	ipRegex     = regexp.MustCompile(`^(\d{1,3}\.){3}\d{1,3}$`)
	portRegex   = regexp.MustCompile(`^[\d,\-:]+$`)
)

func validateDomain(domain string) error {
	domain = strings.TrimSpace(domain)
	if domain == "" {
		return fmt.Errorf("domain is required")
	}
	if strings.HasPrefix(domain, "-") {
		return fmt.Errorf("domain must not start with '-'")
	}
	if strings.ContainsAny(domain, "\n\r") {
		return fmt.Errorf("domain contains illegal characters")
	}
	if !domainRegex.MatchString(domain) && !ipRegex.MatchString(domain) {
		return fmt.Errorf("invalid domain or IP format: %s", domain)
	}
	return nil
}

func validateTarget(target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return fmt.Errorf("target is required")
	}
	if strings.HasPrefix(target, "-") {
		return fmt.Errorf("target must not start with '-'")
	}
	if strings.ContainsAny(target, "\n\r") {
		return fmt.Errorf("target contains illegal characters")
	}
	return nil
}

func validatePorts(ports string) error {
	if ports == "" {
		return nil
	}
	if strings.HasPrefix(ports, "-") {
		return fmt.Errorf("ports must not start with '-'")
	}
	if !portRegex.MatchString(ports) {
		return fmt.Errorf("invalid port format: %s", ports)
	}
	return nil
}

func validateFilePath(path, paramName string) error {
	if path == "" {
		return nil
	}
	if strings.Contains(path, "..") {
		return fmt.Errorf("%s: path traversal not allowed", paramName)
	}
	if strings.HasPrefix(path, "-") {
		return fmt.Errorf("%s must not start with '-'", paramName)
	}
	return nil
}

func validateSeverity(severity string) error {
	if severity == "" {
		return nil
	}
	if strings.HasPrefix(severity, "-") {
		return fmt.Errorf("severity must not start with '-'")
	}
	allowed := map[string]bool{
		"info": true, "low": true, "medium": true, "high": true, "critical": true,
	}
	for _, s := range strings.Split(severity, ",") {
		s = strings.TrimSpace(strings.ToLower(s))
		if !allowed[s] {
			return fmt.Errorf("invalid severity: %s (allowed: info,low,medium,high,critical)", s)
		}
	}
	return nil
}
