package reachability

import (
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// hostnameTagRules 是 9.5 的重点标签在域名词上的规则。词按 `.`、`-`、`_` 切开
// 逐个比对，见 matchHostToken。
var hostnameTagRules = []struct {
	tag      string
	keywords []string
}{
	{"test_env", []string{"uat", "poc", "dev", "test", "stage", "sit", "pre", "beta", "demo", "sandbox", "canary", "联调", "测试"}},
	{"object_storage", []string{"minio", "s3", "oss", "obs", "cos", "ceph", "swift", "storage"}},
	{"sso", []string{"sso", "cas", "oauth", "oidc", "iam", "idp", "auth", "login", "passport", "account"}},
	{"sensitive_business", []string{"hr", "oa", "erp", "crm", "finance", "fin", "invoice", "fp", "salary", "pay", "mail", "mailbox", "webmail", "vpn"}},
}

// titleTagRules 是同一批标签在页面标题上的规则。
var titleTagRules = []struct {
	tag      string
	patterns []*regexp.Regexp
}{
	{"test_env", []*regexp.Regexp{
		regexp.MustCompile(`测试环境`),
		regexp.MustCompile(`联调`),
		regexp.MustCompile(`(?i)\b(uat|poc|dev|test|stage|sit|beta|demo|sandbox|canary)\b`),
	}},
	{"sso", []*regexp.Regexp{
		regexp.MustCompile(`统一认证`),
		regexp.MustCompile(`单点登录`),
		regexp.MustCompile(`(?i)\bsso\b`),
	}},
}

// priorityTags 给出一个域名的重点标签。域名规则先于标题规则：域名是这次探测的
// 主语，标题只是佐证。同一个标签只出一次，理由保留最先命中的那条。
func priorityTags(result Result, host string) []Tag {
	tokens := hostTokens(host)
	var tags []Tag
	seen := make(map[string]struct{}, len(hostnameTagRules)+len(titleTagRules))
	add := func(name, reason string) {
		if _, ok := seen[name]; ok {
			return
		}
		seen[name] = struct{}{}
		tags = append(tags, Tag{Name: name, Reason: reason})
	}

	for _, rule := range hostnameTagRules {
		if keyword, ok := matchHostToken(tokens, rule.keywords); ok {
			add(rule.tag, "域名含 "+strconv.Quote(keyword))
		}
	}
	for _, rule := range titleTagRules {
		if matched := matchAny(result.Title, rule.patterns); matched != "" {
			add(rule.tag, "标题含 "+strconv.Quote(matched))
		}
	}
	return tags
}

// hostTokens 把域名切成待比对的词组：uat01.example.com → [uat01 example com]。
func hostTokens(host string) []string {
	return strings.FieldsFunc(strings.ToLower(host), func(r rune) bool {
		return r == '.' || r == '-' || r == '_'
	})
}

// matchHostToken 只在整段相等、或"关键词 + 纯数字"（uat01、dev2）时命中。
// 不做子串匹配：device 里的 dev、sso 之外的 partner 都不该被认成重点标签。
func matchHostToken(tokens []string, keywords []string) (string, bool) {
	for _, token := range tokens {
		for _, keyword := range keywords {
			if token == keyword {
				return keyword, true
			}
			if rest, ok := strings.CutPrefix(token, keyword); ok && isAllDigits(rest) {
				return keyword, true
			}
		}
	}
	return "", false
}

// isAllDigits 判断一个非空串是否全由 ASCII 数字组成。
func isAllDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// markUnusualSegments 用同一批结果内部做基线：多数域名解析到同一个 /24 时，
// 落在别的公网段的域名标 independent_segment。判定完全在批内做，不查外部的
// IP 归属数据；批内有效样本少于两个就什么都不判。
func markUnusualSegments(results []Result) {
	counts := make(map[string]int, len(results))
	for _, result := range results {
		if segment, ok := firstPublicSegment(result.IPs); ok {
			counts[segment]++
		}
	}

	segments := make([]string, 0, len(counts))
	for segment := range counts {
		segments = append(segments, segment)
	}
	sort.Strings(segments)

	baseline := ""
	baselineCount := 0
	for _, segment := range segments {
		if counts[segment] > baselineCount {
			baseline, baselineCount = segment, counts[segment]
		}
	}
	if baselineCount < 2 {
		return
	}

	for index := range results {
		segment, ok := firstPublicSegment(results[index].IPs)
		if !ok || segment == baseline {
			continue
		}
		reason := fmt.Sprintf("解析段 %s 与本批基线 %s 不同（%d 个域名落在基线段）", segment, baseline, baselineCount)
		results[index].UnusualSegment = true
		results[index].UnusualSegmentReason = reason
		results[index].Tags = append(results[index].Tags, Tag{Name: "independent_segment", Reason: reason})
	}
}

// firstPublicSegment 返回第一个公网 IPv4 的 /24 段。IPv6 和私网地址不参与
// 段比较：前者没有 /24 的概念，后者本来就不该出现在公网清单里。
func firstPublicSegment(ips []string) (string, bool) {
	for _, raw := range ips {
		addr, err := netip.ParseAddr(raw)
		if err != nil {
			continue
		}
		addr = addr.Unmap()
		if !addr.Is4() || isPrivate(addr) {
			continue
		}
		octets := addr.As4()
		return fmt.Sprintf("%d.%d.%d.0/24", octets[0], octets[1], octets[2]), true
	}
	return "", false
}
