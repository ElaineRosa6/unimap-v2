package reachability

import (
	"context"
	"net"
	"net/netip"
	"sort"
	"strings"
)

// netResolver 是默认的 DNS 实现，直接用系统解析器。
type netResolver struct{}

// LookupIP 返回 A/AAAA 记录。用 LookupNetIP("ip") 一次拿全，避免两次查询。
func (netResolver) LookupIP(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// LookupAddr 做 PTR 反查。
func (netResolver) LookupAddr(ctx context.Context, addr netip.Addr) ([]string, error) {
	return net.DefaultResolver.LookupAddr(ctx, addr.String())
}

// reverseLookup 对前 maxPTRLookups 个地址做 PTR 反查，返回去重后的名字和识别出
// 的云厂商。反查不到就返回空，不用"未知云"之类的话填坑。反查失败不写进 Error：
// 拿不到 PTR 是常态，不是这次探测的失败。
func (p *Prober) reverseLookup(ctx context.Context, addrs []netip.Addr) ([]string, string) {
	var names []string
	vendor := ""
	for index, addr := range addrs {
		if index >= maxPTRLookups {
			break
		}
		looked, err := p.resolver.LookupAddr(ctx, addr)
		if err != nil {
			continue
		}
		for _, name := range looked {
			name = strings.TrimSuffix(strings.TrimSpace(name), ".")
			if name == "" {
				continue
			}
			names = append(names, name)
			if vendor == "" {
				vendor = cloudVendor(name)
			}
		}
	}
	return dedupeStrings(names), vendor
}

// cloudPTRPatterns 按后缀认云厂商。列表按后缀从长到短排列：短后缀可能是长后缀
// 的尾巴（例如 hwclouds-dns.com 与 hwclouds.com），先匹配长的才不会认错。
// 这里只收公开的、PTR 里稳定出现的后缀，认不出来就留空。
var cloudPTRPatterns = []struct {
	suffix string
	vendor string
}{
	{"hwclouds-dns.com", "华为云"},
	{"cloudapp.azure.com", "Azure"},
	{"akamaitechnologies.com", "Akamai"},
	{"googleusercontent.com", "Google Cloud"},
	{"huaweicloud.com", "华为云"},
	{"amazonaws.com", "AWS"},
	{"cloudfront.net", "AWS CloudFront"},
	{"aliyuncs.com", "阿里云"},
	{"googleapis.com", "Google Cloud"},
	{"myqcloud.com", "腾讯云"},
	{"hwclouds.com", "华为云"},
	{"azure.com", "Azure"},
	{"qcloud.com", "腾讯云"},
}

// cloudVendor 从 PTR 名字里认云厂商，认不出来返回空串。
func cloudVendor(name string) string {
	lower := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	for _, pattern := range cloudPTRPatterns {
		if lower == pattern.suffix || strings.HasSuffix(lower, "."+pattern.suffix) {
			return pattern.vendor
		}
	}
	return ""
}

// isPrivate 覆盖私网、回环、链路本地和未指定地址：这几类解析结果都说明这个
// 域名的答案是内部视角的，值得单独标出来。
func isPrivate(addr netip.Addr) bool {
	return addr.IsPrivate() ||
		addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsUnspecified()
}

// uniqueAddrs 去掉 IPv4-mapped 形式、去重并按字符串排序，让同一份 DNS 答案每次
// 都输出成同一行，便于比对。
func uniqueAddrs(addrs []netip.Addr) []netip.Addr {
	seen := make(map[netip.Addr]struct{}, len(addrs))
	out := make([]netip.Addr, 0, len(addrs))
	for _, addr := range addrs {
		addr = addr.Unmap()
		if !addr.IsValid() {
			continue
		}
		if _, ok := seen[addr]; ok {
			continue
		}
		seen[addr] = struct{}{}
		out = append(out, addr)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// addrStrings 把地址转成字符串，保持输入顺序。
func addrStrings(addrs []netip.Addr) []string {
	out := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		out = append(out, addr.String())
	}
	return out
}

// dedupeStrings 去重并保持首次出现的顺序。
func dedupeStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}
