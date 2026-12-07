package recon

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 回灌的域名必须是真的域名。引擎在只有 IP、没有主机名时会把 URL 拼成
// scheme://<ip>:<port>，而 NormalizeRootDomain 对 203.0.113.10 取末两段会得到
// 113.10——一个查不出任何东西、却会被当成新种子回灌出去的假根域。
func TestFeedbackRootDomainsSkipsIPShapedCandidates(t *testing.T) {
	queried := newOrderedSet()
	queried.add("qq.com")

	assets := []Asset{
		// Shodan 没有主机名时的 URL 形态。
		{IP: "203.0.113.10", Port: 443, URL: "https://203.0.113.10:443", Source: "shodan"},
		// 裸 IP 当 Host。
		{IP: "203.0.113.11", Port: 443, Host: "203.0.113.11", Source: "shodan"},
		// 真的域名要照旧收下，不能被上面的规则连带挡掉。
		{IP: "203.0.113.12", Port: 443, Host: "cdn.other-example.com", Source: "shodan"},
	}

	fresh := feedbackRootDomains(assets, queried, 20)

	assert.Equal(t, []string{"other-example.com"}, fresh, "IP 形态的候选不能变成回灌种子")
}

// 末段是字母的根域一条都不能被误判成 IP——那会把真正的新域名挡在回灌之外。
func TestIPShapedRootAcceptsRealDomains(t *testing.T) {
	for _, domain := range []string{"other-example.com", "qq.com", "example.com.cn", "xn--fiqs8s.com"} {
		assert.False(t, ipShapedRoot(domain), "%s 是真实根域，不是 IP 的尾巴", domain)
	}
	for _, root := range []string{"113.10", "1.10", "0.113", "10"} {
		assert.True(t, ipShapedRoot(root), "%s 是 IP 末两段拼出来的假根域", root)
	}
}

// 同一轮里两条资产落在同一个新根域上时，只回灌一个种子。外部来源那一块不过
// engineTargets 的去重，重复的种子会变成重复的第三方查询。
func TestFeedbackRootDomainsDeduplicatesWithinOneRound(t *testing.T) {
	queried := newOrderedSet()
	queried.add("qq.com")

	assets := []Asset{
		{IP: "203.0.113.10", Port: 443, Host: "cdn.other-example.com", Source: "fofa"},
		{IP: "203.0.113.11", Port: 443, Host: "api.other-example.com", Source: "fofa"},
		// 同一个根域写在 URL 里而不是 Host 里，也算重复。
		{IP: "203.0.113.12", Port: 443, URL: "https://other-example.com/login", Source: "fofa"},
		{IP: "203.0.113.13", Port: 443, Host: "cdn.second-example.com", Source: "fofa"},
	}

	fresh := feedbackRootDomains(assets, queried, 20)

	assert.Equal(t, []string{"other-example.com", "second-example.com"}, fresh)
}

// 轮内去重不能把 MaxRootDomains 的口径搞坏。上限数的是"已经查过的 + 这一轮新的"
// 总和，所以 qq.com 已占掉一格；同轮重复的那条不该再占一格——不去重的话它会把
// 第三个新根域挤出去。
func TestFeedbackRootDomainsCapCountsUniqueRootsOnly(t *testing.T) {
	queried := newOrderedSet()
	queried.add("qq.com")

	assets := []Asset{
		{IP: "203.0.113.10", Port: 443, Host: "cdn.other-example.com", Source: "fofa"},
		{IP: "203.0.113.11", Port: 443, Host: "api.other-example.com", Source: "fofa"},
		{IP: "203.0.113.12", Port: 443, Host: "cdn.second-example.com", Source: "fofa"},
		{IP: "203.0.113.13", Port: 443, Host: "cdn.third-example.com", Source: "fofa"},
	}

	require.Equal(t, []string{"other-example.com", "second-example.com"},
		feedbackRootDomains(assets, queried, 3), "qq.com 已占一格，剩下两格给两个新根域")
	require.Len(t, feedbackRootDomains(assets, queried, 4), 3, "同轮重复不占配额，第三个新根域才进得来")
}
