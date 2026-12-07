package engine

import "strings"

// 查询精度分级的档位。
const (
	PrecisionHigh   = "high"
	PrecisionMedium = "medium"
	PrecisionLow    = "low"
)

// 三档的说明文字按档位共用，字段清单按引擎各写各的：同一个概念在各台引擎里
// 字段名不同，但"这个字段为什么可信/为什么不可信"是同一件事。
const (
	precisionHighNote = "字段命中的是结构化索引（IP、端口、域名、证书），结果与查询对象直接相关，" +
		"参考包实测 domain: 这类查询误报接近 0。字段精度不等于归属结论：命中一个域名只说明它在这次索引里，" +
		"能不能算到某个单位头上仍要另找证据。"
	precisionMediumNote = "标题、组件名、响应头和备案号会被共享模板、默认页、同款产品污染：命中的是" +
		"“用了这套系统”，不一定是“属于这家单位”。参考包实测这类查询常常聚合有数、明细要逐条核；" +
		"用公司全名查询还会遇到索引只给总数、明细返回空的情况，看到 total 不等于拿到了那批资产。"
	precisionLowNote = "正文、Banner 与裸词搜索命中的是页面文本，参考包实测误报率 70%–99%，" +
		"同一批结果里出现过 424 个全误报 IP。这类结果必须先过关键词置信度评估" +
		"（processor.AssessKeywordConfidence）再决定要不要当资产用，不能直接计入产出。"
)

// precisionTiers 返回一台引擎的查询精度分级。
//
// 它存在的原因是精度和语法是两件事：语法回答“怎么写”，分级回答“写对之后结果
// 值不值得信”。把分级放进能力表而不是只写在文档里，是因为写查询的调用方（包括
// LLM）看的是能力表。字段清单来自各引擎自己的字段名，分档依据来自自动化信息
// 收集参考包的实测记录，不是按直觉排的。
func precisionTiers(engineName string) []PrecisionTier {
	switch strings.ToLower(strings.TrimSpace(engineName)) {
	case "fofa":
		return tiers(
			"ip", "host", "domain", "port", "protocol", "cert", "icon_hash", "asn", "org", "isp",
		).with(
			"title", "header", "server", "status_code", "product", "app", "os", "banner",
		).done()
	case "hunter":
		return tiers(
			"ip", "ip.port", "ip.asn", "ip.org", "domain", "domain.suffix", "cert",
		).with(
			"web.title", "web.header", "header.server", "app.name", "protocol.banner", "icp",
		).done()
	case "quake":
		return tiers(
			"ip", "port", "transport", "hostname", "domain", "cert", "asn", "org", "is_ipv6",
		).with(
			"title", "service", "app", "server", "headers", "status_code", "icp_nature",
		).done()
	case "zoomeye":
		return tiers(
			"ip", "cidr", "port", "hostname", "domain", "org", "organization", "asn",
			"ssl.cert.subject.cn", "ssl.cert.issuer.cn", "ssl.cert.fingerprint", "iconhash",
		).with(
			"title", "http.header", "http.header.server", "http.header.status_code",
			"app", "service", "product", "device", "os", "icp.number", "icp.name",
		).done()
	case "shodan":
		// Shodan 没有 domain 过滤器：它按 IP/网段和 Banner 索引，域名只能靠
		// hostname 过滤，所以高端档位从 ip/net/port 起步。
		return tiers(
			"ip", "net", "port", "asn", "org", "ssl.cert.subject.cn", "ssl.cert.issuer.cn",
		).with(
			"hostname", "domain", "http.title", "http.server", "http.status", "product",
			"version", "cpe", "os", "tag",
		).done()
	case "censys":
		// Censys 的高置信度来自"值本身是唯一标识"的字段：IP、端口、协议、
		// 证书指纹与 ASN。标题、product 这类会随页面改版漂移，只能算中档。
		return tiers(
			"host.ip", "host.services.port", "host.services.protocol",
			"host.services.transport_protocol", "host.autonomous_system.asn",
			"host.services.tls.certificates.leaf.fingerprint_sha256",
		).with(
			"host.services.service_name", "host.services.software.product",
			"host.services.endpoints.http.html_title",
			"host.services.endpoints.http.headers.server",
			"host.location.country_code", "host.dns.names",
		).done()
	case "daydaymap":
		// DayDayMap 的高置信度同样来自唯一标识类字段：IP、端口、域名、协议、
		// 证书与 ASN。标题、组件、服务端与被备案名会被共享模板污染，算中档。
		return tiers(
			"ip", "ip.port", "domain", "protocol.transport", "cert", "asn.number", "is_ipv6",
		).with(
			"web.title", "web.server", "web.header", "web.status_code", "web.lang",
			"protocol.service", "protocol.banner", "ip.os", "ip.os_family", "ip.isp",
			"ip.tag", "icp.name", "app.name", "device",
		).done()
	default:
		return nil
	}
}

// tierBuilder 让每台引擎只写字段清单，三档的说明文字不会各写一遍又互相矛盾。
type tierBuilder struct {
	tiers []PrecisionTier
}

func tiers(highFields ...string) *tierBuilder {
	return &tierBuilder{tiers: []PrecisionTier{{
		Tier:   PrecisionHigh,
		Fields: highFields,
		Note:   precisionHighNote,
	}}}
}

func (b *tierBuilder) with(mediumFields ...string) *tierBuilder {
	b.tiers = append(b.tiers, PrecisionTier{
		Tier:   PrecisionMedium,
		Fields: mediumFields,
		Note:   precisionMediumNote,
	})
	return b
}

// done 补上每台引擎都有的低精度档：正文/Banner/裸词是所有引擎共同的风险区，
// 没有哪家能靠语法把它变成可信结果。
func (b *tierBuilder) done() []PrecisionTier {
	b.tiers = append(b.tiers, PrecisionTier{
		Tier:   PrecisionLow,
		Fields: []string{"body", "banner", "response", "http.html", "web.body", "无字段裸词"},
		Note:   precisionLowNote,
	})
	return b.tiers
}
