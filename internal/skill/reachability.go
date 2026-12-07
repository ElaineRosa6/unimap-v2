package skill

import (
	"context"
	"strconv"

	"github.com/ElaineRosa6/unimap-v2/internal/reachability"
)

// ReachabilityProber 是技能需要的探测器视图，抽出来是为了用假探测器测试技能，
// 不必真的去发网络请求。
//
// Limits 是这个视图的一部分：描述与 schema 里写的"每次上限、单域名超时、并发"
// 必须跟着部署的配置走，否则模型按 200 个一批发过来，实际只收 50 个。
type ReachabilityProber interface {
	CheckAll(ctx context.Context, domains []string) []reachability.Result
	Limits() reachability.Limits
}

// ReachabilitySkill 做域名可达性验证（参考包 Mode 9.3–9.5）：DNS 解析、
// HTTP(S) 可达、页面类型、重点标签。不需要任何凭据，也不查任何引擎。
type ReachabilitySkill struct {
	prober ReachabilityProber
	// limits 在建技能时从探测器读一次，描述与 schema 共用同一份数字。
	limits reachability.Limits
}

// reachabilitySkillDescription 只写一次，技能描述与 schema 描述共用。
//
// 必须写清楚算力边界（每次上限、单域名超时、并发）和口径边界（批内相对判定、
// 拿不到就留空），否则模型会把"没探到"当成"没有"，或者把 independent_segment
// 当成一个跨批次都成立的结论。
func reachabilitySkillDescription(limits reachability.Limits) string {
	return "Probe domains or URLs for DNS resolution and HTTP(S) reachability, and report per-domain evidence: resolved addresses, PTR names and cloud hint, HTTP status, final URL after redirects, page title, Server header, TLS verification result, a page-kind verdict (normal/login/admin/api_doc/not_found/error/forbidden/unknown) and priority tags (test_env, object_storage, sso, sensitive_business, independent_segment). Use it after collecting candidate subdomains: it turns 'this name resolved' into 'this name serves a login page, over TLS, behind a valid certificate' and tells you what to look at first. It needs no credentials and queries no search engine, so it consumes no quota. Behaviour: HTTPS first with an HTTP fallback, at most " +
		strconv.Itoa(limits.MaxDomains) + " domains per call, " + limits.Timeout.String() + " per domain, " +
		strconv.Itoa(limits.Concurrency) + " in parallel, one fixed User-Agent identifying this service, and no login of any kind. When a certificate fails verification the page is still fetched with verification skipped, and both tls_verified=false and the tls_error reason are reported rather than hidden. Requests are only sent to public addresses: if a domain resolves to a private, loopback, link-local, unspecified, multicast or IPv6 ULA address (or redirects to one), no request is made and the result is unreachable with the reason. Every grade, page kind and tag carries the evidence that produced it in a reason field; unknown fields are absent rather than guessed. independent_segment is judged inside the batch only (the /24 shared by the most domains of the batch is the baseline, and it needs at least two domains), so the same domain can be flagged in one batch and not in another."
}

func NewReachabilitySkill(prober ReachabilityProber) *ReachabilitySkill {
	limits := reachability.Limits{
		Timeout:     reachability.DefaultTimeout,
		Concurrency: reachability.DefaultConcurrency,
		MaxDomains:  reachability.MaxDomains,
	}
	if prober != nil {
		limits = prober.Limits()
	}
	return &ReachabilitySkill{prober: prober, limits: limits}
}

func (s *ReachabilitySkill) Name() string {
	return "check_reachability"
}

// RequiredPermission 声明主动可达性探测需要 api:scan 权限，与 /api/v2/reachability/check 对齐。
func (s *ReachabilitySkill) RequiredPermission() string {
	return "api:scan"
}

func (s *ReachabilitySkill) Description() string {
	return reachabilitySkillDescription(s.limits)
}

func (s *ReachabilitySkill) Version() string {
	return "1.0.0"
}

func (s *ReachabilitySkill) Execute(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	domains := paramStringSlice(params, "domains")
	if len(domains) == 0 {
		return nil, ErrMissingParameter("domains")
	}
	if len(domains) > s.limits.MaxDomains {
		return nil, &SkillError{
			Code:    "INVALID_PARAMETER",
			Message: reachability.TooManyDomainsMessage(s.limits.MaxDomains),
		}
	}
	if s.prober == nil {
		return nil, &SkillError{
			Code:    "REACHABILITY_UNAVAILABLE",
			Message: "reachability prober is not configured",
		}
	}
	return reachability.BuildReport(s.prober.CheckAll(ctx, domains)), nil
}

func (s *ReachabilitySkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "check_reachability",
		Description: reachabilitySkillDescription(s.limits),
		Parameters: []ParameterSchema{
			{
				Name:        "domains",
				Type:        "array",
				Description: "Domains, subdomains or URLs to probe, e.g. ['vpn.example.com', 'https://admin.example.com/portal']. A bare host is tried over HTTPS first and HTTP second; keep it short and de-duplicated, since every entry is one real DNS lookup and one real HTTP request. Maximum " + strconv.Itoa(s.limits.MaxDomains) + " per call",
				Required:    true,
				ItemsType:   "string",
				MinLength:   1,
			},
		},
		Returns: ReturnSchema{
			Type:        "object",
			Description: "checked, counts (one entry per grade, zero included), priority (domains carrying a tag or an independent segment, in input order) and results (one entry per input, in input order). Only facts appear: fields that could not be determined are absent. Every non-normal page kind and every tag carries the matched text as its reason",
			Properties: map[string]interface{}{
				"checked":  scalarProp("integer", "Number of inputs probed; equals the length of results"),
				"counts":   mapProp("Count by grade: invalid, unresolved, unreachable, responding_error, public. All five keys are always present; 0 means this batch had none", scalarProp("integer", "Number of domains in this grade")),
				"priority": stringListProp("Domains worth looking at first: those carrying at least one priority tag or an independent IP segment, in input order"),
				"results":  arrayProp("One probe result per input, in the order given", reachabilityResultSchema()),
			},
		},
	}
}

func (s *ReachabilitySkill) IsEnabled() bool {
	return true
}

// reachabilityResultSchema 逐字段写明它的来源，让调用方知道每个值能支撑什么结论。
func reachabilityResultSchema() map[string]interface{} {
	return objectProp(
		"One domain's probe result. Facts (resolution, status, headers, TLS) are kept apart from verdicts (grade, page_kind, tags), and every verdict carries its reason",
		[]string{"domain", "resolved", "reachable", "grade", "page_kind"},
		map[string]interface{}{
			"domain":                 scalarProp("string", "The input, trimmed"),
			"probed_url":             scalarProp("string", "The URL the successful request used; the https candidate unless it fell back to http"),
			"resolved":               scalarProp("boolean", "Whether DNS returned at least one address"),
			"ips":                    stringListProp("Resolved addresses, IPv4-mapped forms normalised and de-duplicated; absent when nothing resolved"),
			"private_resolution":     scalarProp("boolean", "True when any resolved address is private, loopback, link-local, unspecified, multicast or IPv6 ULA. In that case no HTTP request is made and the grade is unreachable with an error explaining the refusal"),
			"ptr":                    stringListProp("PTR names of the first few addresses, trailing dot removed; absent when the reverse lookup returned nothing"),
			"cloud_hint":             scalarProp("string", "Cloud provider recognised from the PTR names (阿里云 / 腾讯云 / 华为云 / AWS / AWS CloudFront / Azure / Akamai / Google Cloud); absent when no known suffix matched"),
			"reachable":              scalarProp("boolean", "Whether an HTTP response was obtained"),
			"status_code":            scalarProp("integer", "HTTP status of the final response"),
			"final_url":              scalarProp("string", "URL after redirects, at most 10"),
			"title":                  scalarProp("string", "Text of the <title> element, entity-unescaped, whitespace collapsed, truncated to 200 characters"),
			"server":                 scalarProp("string", "Server response header, verbatim"),
			"content_type":           scalarProp("string", "Content-Type response header, verbatim"),
			"tls_checked":            scalarProp("boolean", "Whether a TLS handshake happened (false for plain http)"),
			"tls_verified":           scalarProp("boolean", "Whether the certificate chain verified; false together with tls_error means the page was fetched with verification skipped"),
			"tls_error":              scalarProp("string", "Why verification failed, verbatim from the TLS layer; absent when it passed"),
			"page_kind":              enumProp("string", "Page type read from the response", "normal", "login", "admin", "api_doc", "not_found", "error", "forbidden", "unknown"),
			"page_kind_reason":       scalarProp("string", "The matched text or status that produced page_kind; empty only for normal"),
			"grade":                  enumProp("string", "Reachability verdict", "invalid", "unresolved", "unreachable", "responding_error", "public"),
			"unusual_segment":        scalarProp("boolean", "True when the public /24 differs from the batch baseline (only ever set by a batch call)"),
			"unusual_segment_reason": scalarProp("string", "The compared segments and the baseline count; absent when unusual_segment is false"),
			"tags": arrayProp("Priority tags, hostname rules before title rules, each with the matched text", objectProp("One tag", []string{"name", "reason"}, map[string]interface{}{
				"name":   enumProp("string", "Tag name", "test_env", "object_storage", "sso", "sensitive_business", "independent_segment"),
				"reason": scalarProp("string", "The matched text or the compared segments"),
			})),
			"error": scalarProp("string", "Why this probe produced no HTTP result (invalid input, DNS failure, connection failure); absent on success"),
		})
}
