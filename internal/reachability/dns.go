package reachability

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"

	"github.com/ElaineRosa6/unimap-v2/internal/verifier"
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

// isPrivate 复用 verifier.IsRestrictedIP 作为全仓单一 SSRF/非公网地址真源。
func isPrivate(addr netip.Addr) bool {
	return verifier.IsRestrictedIP(addr)
}

// blockedAddressError 表示解析结果里有不允许访问的地址（私网/回环/链路本地/
// 未指定/ULA）。它携带完整的解析结果，方便调用方把"为什么拒绝"连同证据一起
// 报出去。
type blockedAddressError struct {
	host  string
	addrs []netip.Addr
}

func (e *blockedAddressError) Error() string {
	return fmt.Sprintf("目标 %s 解析到非公网地址 %s（私网/回环/链路本地/未指定/ULA），已拒绝发起请求",
		e.host, strings.Join(addrStrings(e.addrs), ", "))
}

// resolvePublicAddrs 解析 host 并保证结果全部是公网地址。host 是 IP 字面量时
// 直接判定，不查 DNS。任一地址落在禁止范围就整体拒绝：混合答案同样危险，攻击者
// 只要让其中一个地址命中内网就能借 DNS 轮询把请求引过去。
func resolvePublicAddrs(ctx context.Context, resolver Resolver, host string) ([]netip.Addr, error) {
	host = strings.TrimSpace(host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if host == "" {
		return nil, fmt.Errorf("目标缺少主机名")
	}

	if literal, err := netip.ParseAddr(host); err == nil {
		literal = literal.Unmap()
		if isPrivate(literal) {
			return nil, &blockedAddressError{host: host, addrs: []netip.Addr{literal}}
		}
		return []netip.Addr{literal}, nil
	}

	raw, err := resolver.LookupIP(ctx, host)
	addrs := uniqueAddrs(raw)
	if len(addrs) == 0 {
		if err != nil {
			return nil, err
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	for _, addr := range addrs {
		if isPrivate(addr) {
			return nil, &blockedAddressError{host: host, addrs: addrs}
		}
	}
	return addrs, nil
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
