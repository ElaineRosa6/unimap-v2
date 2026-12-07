package pdtools

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseDnsxOutputKeepsIPv4IPv6AndTXTWithSpaces(t *testing.T) {
	output := strings.Join([]string{
		"www.example.com [A] [192.0.2.10] [AAAA] [2001:db8::10]",
		"api.example.com [A] [192.0.2.11] [CNAME] [edge.example.net]",
		"example.com [TXT] [v=spf1 include:_spf.example.net ~all]",
		"[INF] dnsx log line",
	}, "\n")

	results := parseDnsxOutput(output)
	require.Len(t, results, 3)

	assert.Equal(t, "www.example.com", results[0].Host)
	assert.Equal(t, []string{"192.0.2.10"}, results[0].A)
	assert.Equal(t, []string{"2001:db8::10"}, results[0].AAAA)
	assert.Equal(t, []string{"edge.example.net"}, results[1].CNAME)
	assert.Equal(t, []string{"v=spf1 include:_spf.example.net ~all"}, results[2].TXT)
}

func TestParseDnsxOutputAcceptsLegacyTypedRecordShape(t *testing.T) {
	output := strings.Join([]string{
		"www.example.com [A: 192.0.2.10] [AAAA: 2001:db8::10]",
		"api.example.com [CNAME: edge.example.net]",
		"example.com [TXT: v=spf1 include:_spf.example.net ~all]",
	}, "\n")

	results := parseDnsxOutput(output)
	require.Len(t, results, 3)
	assert.Equal(t, []string{"192.0.2.10"}, results[0].A)
	assert.Equal(t, []string{"2001:db8::10"}, results[0].AAAA)
	assert.Equal(t, []string{"edge.example.net"}, results[1].CNAME)
	assert.Equal(t, []string{"v=spf1 include:_spf.example.net ~all"}, results[2].TXT)
}

func TestParseDnsxOutputDoesNotEmitAnEmptyResultForLogs(t *testing.T) {
	assert.Empty(t, parseDnsxOutput("[INF] no result\n[WRN] upstream timeout"))
}

// TestParseDnsxOutputStripsANSIColors 用 2026-11-03 本机 dnsx v1.3.1 实跑的原文
// （`cat -v` 逐字节核对过）：输出进管道也带 ANSI 颜色，记录类型与值各包一层
// 转义序列，行尾是 CRLF。没有这层清理时两个记录正则全部失配，999 台真实主机被
// 解析成 0 条（outcome 记成 empty，不是 failed——正是"执行成功但结果全丢"）。
func TestParseDnsxOutputStripsANSIColors(t *testing.T) {
	output := strings.Join([]string{
		"www.qq.com [\x1b[35mA\x1b[0m] [\x1b[32m120.233.254.239\x1b[0m] \r",
		"google.com [\x1b[35mA\x1b[0m] [\x1b[32m142.251.32.174\x1b[0m] \r",
	}, "\n")

	results := parseDnsxOutput(output)
	require.Len(t, results, 2)

	assert.Equal(t, "www.qq.com", results[0].Host)
	assert.Equal(t, []string{"120.233.254.239"}, results[0].A)
	assert.Equal(t, "google.com", results[1].Host)
	assert.Equal(t, []string{"142.251.32.174"}, results[1].A)
}

func TestDnsxArgsRequestsResponsesAndOneExplicitAttempt(t *testing.T) {
	args := dnsxArgs(DnsxOptions{
		ARecord:    true,
		AAAARecord: true,
		Retries:    1,
	})

	// -nc：真实运行里 dnsx v1.3.1 在管道里也上色，调用侧关掉，解析器再兜底一层。
	assert.Equal(t, []string{"-silent", "-nc", "-a", "-aaaa", "-resp", "-retry", "1"}, args)
	assert.NotContains(t, args, "-resp-only")
}

func TestDnsxArgsDoesNotCombineResponseModes(t *testing.T) {
	args := dnsxArgs(DnsxOptions{RespOnly: true})

	assert.Contains(t, args, "-resp-only")
	assert.NotContains(t, args, "-resp")
}

func TestDnsxBruteArgsRequestsResponses(t *testing.T) {
	args := dnsxBruteArgs("example.com", "subdomains.txt", []string{"192.0.2.53"})

	assert.Equal(t, []string{
		"-d", "example.com",
		"-w", "subdomains.txt",
		"-silent", "-nc", "-a", "-cname", "-resp",
		"-r", "192.0.2.53",
	}, args)
	assert.NotContains(t, args, "-resp-only")
}
