package recon

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// Asset 是一条资产（服务或主机级结论）。它只保留实体扩展用得到的字段：谁、
// 由哪个来源在什么时候给出。完整资产模型在 internal/model 里，这里不重复一份。
type Asset struct {
	// Key 是去重键：ip:port（有端口）、ip（只有地址）、host:<name>（只有域名）。
	Key      string   `json:"key"`
	IP       string   `json:"ip,omitempty"`
	Port     int      `json:"port,omitempty"`
	Protocol string   `json:"protocol,omitempty"`
	Host     string   `json:"host,omitempty"`
	Aliases  []string `json:"aliases,omitempty"`
	URL      string   `json:"url,omitempty"`
	Title    string   `json:"title,omitempty"`
	// Body 是上游返回的 HTTP 正文片段（最多 4096 字节）；Banner 是服务层的原始
	// 指纹文本。两者用途不同，合并时都只补空值，不尝试互相替代。
	Body   string `json:"body,omitempty"`
	Banner string `json:"banner,omitempty"`
	// Source 是产生这条资产的主要来源（引擎名或 dns），Sources 是所有给出过它的来源。
	Source  string   `json:"source"`
	Sources []string `json:"sources"`
	// Icon 与 Cert 是关联推断用的指纹，取自来源自己的字段；没有就是空。
	Icon string `json:"icon,omitempty"`
	Cert string `json:"cert,omitempty"`
}

// assetKey 按资产形态生成去重键。端口与地址都在时按 ip:port 去重，这是空间引擎
// 的天然主键；只有域名时按 host 去重（DNS 记录就是这种形态）。
func assetKey(asset Asset) string {
	if asset.IP != "" && asset.Port > 0 {
		return fmt.Sprintf("%s:%d", asset.IP, asset.Port)
	}
	if asset.IP != "" {
		return asset.IP
	}
	if asset.Host != "" {
		return "host:" + strings.ToLower(asset.Host)
	}
	return asset.URL
}

// mergeAssetInto merges incoming fields into dst without overwriting existing values.
func mergeAssetInto(dst *Asset, incoming Asset) {
	dst.Sources = appendUnique(dst.Sources, incoming.Sources...)
	if dst.Icon == "" {
		dst.Icon = incoming.Icon
	}
	if dst.Cert == "" {
		dst.Cert = incoming.Cert
	}
	if dst.Host == "" {
		dst.Host = incoming.Host
	} else if incoming.Host != "" && incoming.Host != dst.Host {
		dst.Aliases = appendUnique(dst.Aliases, incoming.Host)
	}
	if dst.Title == "" {
		dst.Title = incoming.Title
	}
	if dst.Body == "" {
		dst.Body = incoming.Body
	}
	if dst.Banner == "" {
		dst.Banner = incoming.Banner
	}
}

// MergeAsset 把一条新资产并入列表：命中已有键时只补充来源与别名，不覆盖已经
// 拿到的字段（先到的字段未必更准，但改写历史会让证据和结论对不上）。
func MergeAsset(assets []Asset, incoming Asset) []Asset {
	if incoming.Key == "" {
		incoming.Key = assetKey(incoming)
	}
	if len(incoming.Sources) == 0 && incoming.Source != "" {
		// 只给了主来源时，它也是这条资产目前的全部来源。
		incoming.Sources = []string{incoming.Source}
	}
	for index := range assets {
		if assets[index].Key != incoming.Key {
			continue
		}
		mergeAssetInto(&assets[index], incoming)
		return assets
	}
	if incoming.Sources == nil {
		incoming.Sources = []string{}
	}
	return append(assets, incoming)
}

func appendUnique(values []string, incoming ...string) []string {
	for _, value := range incoming {
		if value == "" {
			continue
		}
		seen := false
		for _, existing := range values {
			if existing == value {
				seen = true
				break
			}
		}
		if !seen {
			values = append(values, value)
		}
	}
	return values
}

// DedupeRate 是本次运行的去重率：1 - 去重后条数 / 收到的条数。没有收到任何资产时
// 返回 0，而不是 1——"没有数据"不是"全去重了"。
func DedupeRate(received, kept int) float64 {
	if received <= 0 {
		return 0
	}
	return 1 - float64(kept)/float64(received)
}

// EngineSearcher 是实体扩展用到的测绘通道。它只发一次查询、只取一页，翻页与
// 预算由本包控制；返回结构也比完整查询响应窄，避免两套模型互相漂移。
type EngineSearcher interface {
	Search(ctx context.Context, queries map[string]string, opts EngineSearchOptions) (*EngineQueryResult, error)
}

// EngineSearchOptions 是一次引擎查询的分页参数。
type EngineSearchOptions struct {
	Page      int
	PageSize  int
	MaxAssets int
}

// EngineQueryResult 是一次引擎查询的结果。
type EngineQueryResult struct {
	Assets  []Asset
	Sources map[string]EngineSource
	Errors  []string
	// Outcome 是这次运行的结局（succeeded / partial / failed / timed_out / canceled），
	// 原样来自执行链，不在这里重新分类。
	Outcome string
}

// EngineSource 是一台引擎在这次查询里的贡献。
type EngineSource struct {
	Engine      string `json:"engine"`
	TotalAssets int    `json:"total_assets"`
	Error       string `json:"error,omitempty"`
	// ErrorKind 是失败的分类（invalid_credential / forbidden / rate_limited /
	// quota_exhausted / upstream_error / network_error），原样来自引擎适配器的
	// 凭据结论；空表示没有分类可用。
	ErrorKind    string `json:"error_kind,omitempty"`
	Outcome      string `json:"outcome,omitempty"`
	CredentialID string `json:"credential_id,omitempty"`
}

// engineDomainQuery 按根域名生成各引擎的原生查询。语法逐条对照
// internal/engine 里每台引擎的 Capabilities().QuerySyntax；改这里之前先复核那台
// 引擎的能力表，否则会写出上游不认的语句。
var engineDomainQuery = map[string]func(domain string) string{
	"fofa":      func(domain string) string { return fmt.Sprintf(`domain="%s"`, domain) },
	"hunter":    func(domain string) string { return fmt.Sprintf(`domain.suffix="%s"`, domain) },
	"quake":     func(domain string) string { return fmt.Sprintf(`domain:"%s"`, domain) },
	"zoomeye":   func(domain string) string { return fmt.Sprintf(`domain="%s"`, domain) },
	"shodan":    func(domain string) string { return fmt.Sprintf(`ssl.cert.subject.cn:"%s"`, domain) },
	"censys":    func(domain string) string { return fmt.Sprintf(`host.dns.names: "%s"`, domain) },
	"daydaymap": func(domain string) string { return fmt.Sprintf(`domain="%s"`, domain) },
}

// engineQueryOrder 是有模板的引擎的固定顺序：查询与证据的输出次序因此每次都一样。
var engineQueryOrder = []string{"fofa", "hunter", "quake", "zoomeye", "shodan", "censys", "daydaymap"}

// engineOrgQuery 按单位名生成各引擎的原生查询。语法来源与 engineDomainQuery 相同：
// 逐条对照 internal/engine 里每台引擎的 Capabilities().QuerySyntax 与精度分级。
//
// 它存在的理由是股权阶段新发现的子公司常常只有单位名没有域名，而域名模板对它们
// 一条查询都发不出去。DayDayMap 与 Censys 没有 org 类字段，所以这里没有它们的
// 模板——调用方走 DomainQuery/OrgQuery 的 ok=false 出口自然跳过，不猜语法。
var engineOrgQuery = map[string]func(org string) string{
	"fofa":    func(org string) string { return fmt.Sprintf(`org="%s"`, org) },
	"hunter":  func(org string) string { return fmt.Sprintf(`ip.org="%s"`, org) },
	"quake":   func(org string) string { return fmt.Sprintf(`org:"%s"`, org) },
	"zoomeye": func(org string) string { return fmt.Sprintf(`organization="%s"`, org) },
	"shodan":  func(org string) string { return fmt.Sprintf(`org:"%s"`, org) },
}

// DomainQuery 返回某台引擎查某个根域名的原生语句。没有模板的引擎返回 ok=false：
// 猜一句语法等于白发一次必然失败或跑偏的请求。
func DomainQuery(engine, domain string) (string, bool) {
	template, ok := engineDomainQuery[strings.ToLower(strings.TrimSpace(engine))]
	if !ok {
		return "", false
	}
	trimmed := strings.TrimSpace(domain)
	if trimmed == "" {
		return "", false
	}
	return template(escapeQueryValue(trimmed)), true
}

// OrgQuery 返回某台引擎查某个单位名的原生语句，没有模板时 ok=false。
//
// 单位名是自由文本，所以值里的引号要先转义：一个没转义的引号会让整句语法失效，
// 而失效的样子是"这台引擎这次没结果"，看不出是语句写坏了。
func OrgQuery(engine, org string) (string, bool) {
	template, ok := engineOrgQuery[strings.ToLower(strings.TrimSpace(engine))]
	if !ok {
		return "", false
	}
	org = strings.TrimSpace(org)
	if org == "" {
		return "", false
	}
	return template(escapeQueryValue(org)), true
}

// escapeQueryValue 转义双引号字符串值里的引号与反斜杠。各引擎的双引号值都按这个
// 规矩来，没有第二种写法。
func escapeQueryValue(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	return strings.ReplaceAll(value, `"`, `\"`)
}

// QueryEngines 返回在请求引擎列表里有域名模板的那些，顺序固定。请求为空时返回
// 全部有模板的引擎；调用方（runtime）已经把"配置里启用的引擎"过滤过一遍。
func QueryEngines(requested []string) []string {
	if len(requested) == 0 {
		return append([]string(nil), engineQueryOrder...)
	}
	wanted := make(map[string]bool, len(requested))
	for _, name := range requested {
		wanted[strings.ToLower(strings.TrimSpace(name))] = true
	}
	engines := make([]string, 0, len(wanted))
	for _, name := range engineQueryOrder {
		if wanted[name] {
			engines = append(engines, name)
		}
	}
	return engines
}

// SortAssets 让资产按 key 稳定排序：同一份输入每次运行拿到同样的顺序，比对
// 两次运行的差异才有意义。
func SortAssets(assets []Asset) {
	sort.Slice(assets, func(i, j int) bool { return assets[i].Key < assets[j].Key })
}
