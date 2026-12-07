package recon

import (
	"context"
	"errors"
	"net"
	"sort"
	"strings"

	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
)

// SubdomainEnumerator 是 subfinder 收窄后的契约。Available 必须同时看配置开关与
// 二进制是否真的存在：只判断接口非 nil 会把"配置打开了但没装"误报成可用。
type SubdomainEnumerator interface {
	Available() bool
	Enumerate(ctx context.Context, domain string) ([]string, error)
}

// BatchResolver 是 dnsx 收窄后的契约。返回值按输入主机名索引，地址只来自
// A/AAAA 记录。
type BatchResolver interface {
	Available() bool
	Resolve(ctx context.Context, hosts []string) (map[string][]string, error)
}

// PDToolsSubfinder 把共享工具管理器接到 recon，不另建一份二进制配置。
type PDToolsSubfinder struct {
	Manager *pdtools.Manager
}

func (s PDToolsSubfinder) Available() bool {
	return s.Manager != nil && s.Manager.IsToolAvailable(pdtools.ToolSubfinder)
}

func (s PDToolsSubfinder) Enumerate(ctx context.Context, domain string) ([]string, error) {
	if !s.Available() {
		return nil, errors.New("subfinder is not enabled or its binary is unavailable")
	}
	result, err := s.Manager.RunSubfinder(ctx, domain, pdtools.SubfinderOptions{})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, errors.New("subfinder returned no result")
	}
	return append([]string(nil), result.Subdomains...), nil
}

// PDToolsDNSX 把 dnsx 的 A/AAAA 结果整理成 host -> addresses。CNAME 等记录
// 不在这里转成地址，避免把别名误当成解析结果。
type PDToolsDNSX struct {
	Manager *pdtools.Manager
}

func (d PDToolsDNSX) Available() bool {
	return d.Manager != nil && d.Manager.IsToolAvailable(pdtools.ToolDnsx)
}

func (d PDToolsDNSX) Resolve(ctx context.Context, hosts []string) (map[string][]string, error) {
	if !d.Available() {
		return nil, errors.New("dnsx is not enabled or its binary is unavailable")
	}
	result, err := d.Manager.RunDnsx(ctx, hosts, pdtools.DnsxOptions{
		ARecord:    true,
		AAAARecord: true,
		// recon 的预算按逻辑主机计费；dnsx 内部重试会让一次记账对应多次报文，
		// 无法再用预算账本解释实际负载。dnsx -retry 的语义是尝试次数，
		// 最小值 1，所以这里显式写 1，不能用 0 让它回落到默认的 2 次。
		Retries: 1,
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, errors.New("dnsx returned no result")
	}
	addresses := make(map[string][]string, len(result.Results))
	for _, record := range result.Results {
		host := normalizeDNSHost(record.Host)
		if host == "" {
			continue
		}
		values := make([]string, 0, len(record.A)+len(record.AAAA))
		values = append(values, record.A...)
		values = append(values, record.AAAA...)
		for _, value := range values {
			address := strings.TrimSpace(value)
			if net.ParseIP(address) == nil {
				continue
			}
			addresses[host] = appendUnique(addresses[host], address)
		}
	}
	for host := range addresses {
		sort.Strings(addresses[host])
	}
	return addresses, nil
}

// normalizeDNSHost 只做主机名本身能确定的归一化，不调用 NormalizeRootDomain：
// 后者会把子域压回根域。
func normalizeDNSHost(raw string) string {
	host := strings.ToLower(strings.TrimSpace(raw))
	host = strings.TrimSuffix(host, ".")
	return host
}

// normalizeSubdomain 校验 subfinder 的名字归属指定根域。拒绝 IP、通配符、URL、
// 端口与不相关域名；根域本身不是新子域，返回空。
func normalizeSubdomain(raw, root string) string {
	host := normalizeDNSHost(raw)
	if host == "" || strings.ContainsAny(host, "* /:@?#[]") {
		return ""
	}
	if net.ParseIP(host) != nil {
		return ""
	}
	root = normalizeDNSHost(root)
	if root == "" || host == root || !strings.HasSuffix(host, "."+root) {
		return ""
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if label == "" || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return ""
		}
	}
	if len(labels) < 3 || len(labels[len(labels)-1]) < 2 {
		return ""
	}
	return host
}

func remainingBudget(budget *Budget, kind string) int {
	if budget == nil {
		return 0
	}
	limit := budget.Limits().limitFor(kind)
	if limit <= 0 {
		return int(^uint(0) >> 1)
	}
	remaining := limit - budget.Used(kind)
	if remaining < 0 {
		return 0
	}
	return remaining
}
