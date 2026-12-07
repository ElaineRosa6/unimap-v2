package pdtools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidationHardening(t *testing.T) {
	if err := validateDomain("999.999.999.999"); err == nil {
		t.Fatal("expected invalid IP octets to be rejected")
	}
	if err := validateDomain("127.0.0.1"); err == nil {
		t.Fatal("expected loopback IP to be rejected")
	}
	if err := validateDomain("example.com"); err != nil {
		t.Fatalf("expected valid domain to pass, got %v", err)
	}

	if err := validatePorts("80,443,8000-8080"); err != nil {
		t.Fatalf("expected valid ports to pass, got %v", err)
	}
	for _, bad := range []string{"0", "70000", "443-80", "80,,443", "80-"} {
		if err := validatePorts(bad); err == nil {
			t.Fatalf("expected invalid port spec %q to fail", bad)
		}
	}

	for _, badTarget := range []string{
		"http://127.0.0.1/admin",
		"http://169.254.169.254/latest",
		"10.0.0.0/8",
		"localhost:8080",
		"127.0.0.1/admin",
		"127.0.0.1:8080/admin",
		"169.254.169.254/latest/meta-data/",
		"localhost/secret",
		"[::1]:8080/x",
		"8.8.8.8/0",
		"126.0.0.0/7",
		"169.0.0.0/8",
		"192.0.0.0/8",
	} {
		err := validateTarget(badTarget)
		if err == nil || !IsValidationError(err) {
			t.Fatalf("expected validation error for restricted/bypass target %q, got %v", badTarget, err)
		}
	}

	if host, err := ValidateDomainTarget("https://Sub.Example.COM:8443/path"); err != nil || host != "Sub.Example.COM" {
		t.Fatalf("expected clean domain host, got %q err=%v", host, err)
	}
	if _, err := ValidateDomainTarget("203.0.113.10"); err == nil {
		t.Fatal("expected bare IP to be rejected as subfinder domain target")
	}
	if _, err := ValidateDomainTarget("-bad.example.com"); err == nil {
		t.Fatal("expected leading dash host to be rejected")
	}

	if err := validateScanMode("syn"); err != nil {
		t.Fatalf("expected syn scan mode to pass, got %v", err)
	}
	if err := validateScanMode("invalid-flag"); err == nil {
		t.Fatal("expected invalid scan mode to fail")
	}
	if err := validateToolSource("crtsh"); err != nil {
		t.Fatalf("expected valid source to pass, got %v", err)
	}
	if err := validateToolSource("crtsh,-silent"); err == nil {
		t.Fatal("expected source with comma/flag to fail")
	}

	root := t.TempDir()
	subDir := filepath.Join(root, "cves")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := validateTemplatesPath("cves", ""); err == nil {
		t.Fatal("expected custom templates_path without allowed root to fail")
	}
	if _, err := validateTemplatesPath("https://evil.invalid/t.yaml", root); err == nil {
		t.Fatal("expected remote templates URL to fail")
	}
	if _, err := validateTemplatesPath("../escape", root); err == nil {
		t.Fatal("expected traversal templates_path to fail")
	}
	if resolved, err := validateTemplatesPath("cves", root); err != nil || resolved != subDir {
		t.Fatalf("expected %q, got %q err=%v", subDir, resolved, err)
	}
}

func TestParseNucleiOutputAndLimitedBuffer(t *testing.T) {
	raw := "non-json banner line\n" +
		`{"template-id":"cve-2024-0001","matched-at":"https://example.com/login","info":{"name":"Test Vuln","severity":"high"}}` + "\n" +
		`{"template-id":"legacy","url":"https://example.com","matched":"hit","severity":"low","name":"Legacy"}`
	findings := parseNucleiOutput(raw)
	if len(findings) != 2 {
		t.Fatalf("expected 2 valid JSON findings (skipping banner), got %d", len(findings))
	}
	if findings[0].Severity != "high" || findings[0].Matched != "https://example.com/login" {
		t.Fatalf("unexpected first finding: %+v", findings[0])
	}

	ports := parseNaabuOutput("", "[2001:db8::1]:8443\n1.2.3.4:80\n")
	if len(ports) != 2 || ports[0].Host != "2001:db8::1" || ports[0].Port != 8443 {
		t.Fatalf("unexpected naabu IPv6 parsing: %+v", ports)
	}

	lb := &limitedBuffer{limit: 16}
	_, _ = lb.Write([]byte(strings.Repeat("a", 32)))
	if !lb.truncated || len(lb.Bytes()) != 16 {
		t.Fatalf("expected truncated buffer capped at 16 bytes, got len=%d truncated=%v", len(lb.Bytes()), lb.truncated)
	}
}

func TestRunWorkflowRejectsInvalidTarget(t *testing.T) {
	mgr := NewManager(ToolsConfig{})
	if _, err := mgr.RunWorkflow(context.Background(), WorkflowRequest{Target: "127.0.0.1"}); err == nil || !IsValidationError(err) {
		t.Fatalf("expected validation error for loopback target in workflow, got %v", err)
	}
}

func TestRunHttpxRejectsWhenDisabled(t *testing.T) {
	mgr := NewManager(ToolsConfig{
		Httpx: ToolConfig{Enabled: false, BinaryPath: "go"},
	})
	if _, err := mgr.RunHttpx(context.Background(), []string{"https://example.com"}, HttpxOptions{}); err == nil {
		t.Fatal("expected disabled httpx to reject execution")
	}
}

func TestSecondPassSSRFAndRunnerValidation(t *testing.T) {
	// Non-canonical IPs, schemeless userinfo, and restricted single IPs must be rejected.
	for _, bad := range []string{
		"http://2130706433:8080",
		"http://0x7f000001:8080",
		"http://0177.0.0.1:8080",
		"http://127.1:8080",
		"allowed.com@127.0.0.1:8080",
		"http://user@example.com",
		"0.0.0.1",
		"198.18.0.1",
		"240.0.0.1",
	} {
		if err := validateTarget(bad); err == nil {
			t.Fatalf("expected validateTarget(%q) to fail", bad)
		}
	}

	mgr := NewManager(ToolsConfig{
		Httpx: ToolConfig{Enabled: true, BinaryPath: "go"},
	})
	if _, err := mgr.RunNaabuFromFile(context.Background(), "targets.txt", NaabuOptions{Ports: "-silent"}); err == nil {
		t.Fatal("expected invalid ports in RunNaabuFromFile to fail")
	}
	if _, err := mgr.RunDnsx(context.Background(), []string{"example.com"}, DnsxOptions{Servers: []string{"127.0.0.1"}}); err == nil {
		t.Fatal("expected private DNS server in RunDnsx to fail")
	}
	if _, err := mgr.RunDnsxBrute(context.Background(), "example.com", "words.txt", []string{"-flag"}); err == nil {
		t.Fatal("expected flag injection in RunDnsxBrute servers to fail")
	}
	if _, err := mgr.RunHttpx(context.Background(), []string{"https://example.com"}, HttpxOptions{Paths: []string{"-title"}}); err == nil {
		t.Fatal("expected flag injection in RunHttpx paths to fail")
	}
	if _, err := mgr.RunMapcidr(context.Background(), "198.18.0.0/15", nil); err == nil {
		t.Fatal("expected restricted CIDR in RunMapcidr to fail")
	}
	if _, err := mgr.RunTlsx(context.Background(), []string{"198.18.0.1"}, nil); err == nil {
		t.Fatal("expected restricted IP in RunTlsx to fail")
	}
	if _, err := mgr.RunCdncheck(context.Background(), []string{"-o"}, false); err == nil {
		t.Fatal("expected flag target in RunCdncheck to fail")
	}
}
