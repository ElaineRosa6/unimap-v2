package skill

import (
	"context"

	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/recon"
)

// ReconRunner 是技能需要的实体扩展视图。抽成接口后，技能本身可以用假执行器
// 测试，上线时才接到真的服务上。
type ReconRunner interface {
	Run(ctx context.Context, req recon.Request) (*recon.RunResult, error)
}

// ReconSkill 从种子主体扩展出关联资产：完整单位名走 ICP 备案枚举域名，根域名
// 直接进 DNS 与测绘引擎，调用方自己带来的 JSON/CSV 主体名单是最优先的输入形态。
type ReconSkill struct {
	runner ReconRunner
}

func NewReconSkill(runner ReconRunner) *ReconSkill {
	return &ReconSkill{runner: runner}
}

func (s *ReconSkill) Name() string {
	return "expand_entity"
}

// reconSkillDescription 必须把四件事讲清：什么算可查的种子、结果怎么追溯、
// 什么会被标成不确定、以及单次运行的上限。
const reconSkillDescription = "Expand one confirmed entity into related domains and assets, stage by stage: seeds -> company-data resolution and equity walk (only when the deployment enables it) -> ICP filings (website filings are enumerated page by page, with throttling and back-off) -> DNS (the system resolver for root domains, plus optional local subfinder and dnsx tools for subdomain discovery and batch resolution) -> mapping engines -> local relation inference. The engine stage queries by root domain and by unit name: a subsidiary the equity stage discovered usually has only a registered name and no domain, so a domain-only query would send it nothing. Input priority: pass a subject list (subjects[] or subject_list as JSON/CSV) when you already have one from an external, licensed source - that is the preferred path, and this service does not buy or crawl paid entity data. Otherwise pass unit_names (complete registered names, e.g. 深圳市腾讯计算机系统有限公司), root_domains (e.g. qq.com) or both. A brand or short name goes in keyword: the ICP upstream matches character-exactly, so 腾讯 on its own is unqueryable - the company data channel resolves it into a complete registered name when that channel is on, and with the channel off it comes back as status=needs_resolution with no upstream request, which is not an empty result. Every stage reports its own evidence (source, query, timestamp, outcome) and every relation carries a confidence plus an explicit caveat: a shared certificate, icon or title is an inference, not proof that the assets belong to one entity, and it never widens authorised testing scope. Read uncertain[] and truncated before concluding anything: an ICP page that came back as an unverified empty list, or a rate-limited page, means the filing set is unknown, not absent; a subfinder empty response or a dnsx miss is incomplete coverage, not proof that no subdomain or address exists; a truncated run returns partial results plus the reason. External sources such as crt.sh are off by default and stay off unless the deployment enables them AND this call sets include_external_sources. Limits per run (conservative first-run configuration; every limit may be lowered or raised by this call, but is always clamped to the value the deployment configured: when the deployment has not set a key, the built-in default is the ceiling, so asking for more requires the deployment to raise it first. Three limits have a separate, higher deployment ceiling and may be raised up to it from this call: max_icp_pages, icp_rounds and equity_rounds - their defaults are deliberately shallow samples, and one ICP prefix is a sample of the filing list rather than the whole list, and one level of equity is a sample of the group structure rather than the whole group): 1 confirmed subject before the equity stage (the companies that stage adds on top are bounded by max_equity_companies instead), at most 5 ICP pages of 40 per round, 20 root domains, 20 engine searches, 100 HTTP requests, 1000 DNS lookups, 2000 assets, 1 equity level and at most 5 companies in the equity tree, no recursion (round 0), 600 seconds. The equity stage is off unless the deployment sets both recon.equity_enabled and fengniao.enabled, and it spends that paid channel's quota: it resolves a brand keyword into a confirmed full name (never guessing - an ambiguous search leaves the subject unresolved and lists the candidates it saw) and then walks the company's 对外投资 (B4) and 股东 (B2) rows, adding every confirmed company as a new seed with its relation and shareholding ratio copied verbatim, each edge naming its source. Only an exact name match is accepted for a name the caller already gave; rows naming natural persons are recorded as relationships but not queried as companies, and a row whose company-name field this build does not recognise is reported with that row's actual field names rather than counted as 'no such company'. The ICP stage also walks the service numbers under each base filing licence number (e.g. 青ICP备05001236号-2, -3, ...): the upstream matches character-exactly, so a unit name or a base number never returns the other sites filed under the same base, and probing the service numbers is what surfaces them. It tries 5 variants per base and 20 probes per run by default, both clamped to the deployment-configured value, every probe reads one page of one licence number, and a run that stopped at the probe cap or on one of those unverified empty pages comes back as partial with the reason. ICP paging is deliberately paced at a wide page and a slow rate: one page carries up to 40 rows (the adapter ceiling, halving the number of requests a large filing list needs) and the upstream client never sends more than 20 requests in any 60-second window, because a throttled ICP response is indistinguishable from a real no-match. Raising the depth never raises the rate."

func (s *ReconSkill) Description() string {
	return reconSkillDescription
}

func (s *ReconSkill) Version() string {
	return "1.0.0"
}

func (s *ReconSkill) RequiredPermission() string {
	if checker, ok := s.runner.(interface{ HasActiveScanTools() bool }); ok && checker.HasActiveScanTools() {
		return string(auth.PermissionAPIScan)
	}
	return ""
}

func (s *ReconSkill) Authorize(ctx context.Context, _ map[string]interface{}) error {
	if perm := s.RequiredPermission(); perm != "" {
		if auth.HasAuthContext(ctx) && !auth.HasPermissionInContext(ctx, perm) {
			return ErrForbidden(perm)
		}
	}
	return nil
}

func (s *ReconSkill) Execute(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.Authorize(ctx, params); err != nil {
		return nil, err
	}
	if s.runner == nil {
		return nil, &SkillError{Code: "RECON_UNAVAILABLE", Message: "entity expansion is not configured"}
	}
	request := recon.Request{
		Subjects:               subjectInputs(params),
		SubjectList:            paramString(params, "subject_list"),
		SubjectListFormat:      paramString(params, "subject_list_format"),
		UnitNames:              paramStringSlice(params, "unit_names"),
		RootDomains:            paramStringSlice(params, "root_domains"),
		Keyword:                paramString(params, "keyword"),
		Engines:                paramStringSlice(params, "engines"),
		IncludeExternalSources: paramBool(params, "include_external_sources", false),
		MaxSubjects:            paramInt(params, "max_subjects", 0),
		MaxRootDomains:         paramInt(params, "max_root_domains", 0),
		MaxEngineSearches:      paramInt(params, "max_engine_searches", 0),
		MaxAssets:              paramInt(params, "max_assets", 0),
		MaxHTTPRequests:        paramInt(params, "max_http_requests", 0),
		MaxICPPages:            paramInt(params, "max_icp_pages", 0),
		ICPRounds:              paramInt(params, "icp_rounds", 0),
		MaxICPLicenceVariants:  paramInt(params, "max_icp_licence_variants", 0),
		MaxICPLicenceProbes:    paramInt(params, "max_icp_licence_probes", 0),
		EquityRounds:           paramInt(params, "equity_rounds", 0),
		MaxEquityCompanies:     paramInt(params, "max_equity_companies", 0),
		RecursionRounds:        paramInt(params, "recursion_rounds", 0),
		DeadlineSeconds:        paramInt(params, "deadline_seconds", 0),
	}
	if !requestHasSeeds(request) {
		return nil, ErrMissingParameter("unit_names, root_domains, subjects, subject_list or keyword")
	}
	result, err := s.runner.Run(ctx, request)
	if err != nil {
		// 名单解析失败是调用方输入问题，按参数错误上报；上游问题不在这里出现。
		return nil, &SkillError{Code: "INVALID_PARAMETER", Message: err.Error()}
	}
	return result, nil
}

func requestHasSeeds(request recon.Request) bool {
	return len(request.Subjects) > 0 ||
		paramStringHasText(request.SubjectList) ||
		len(request.UnitNames) > 0 ||
		len(request.RootDomains) > 0 ||
		paramStringHasText(request.Keyword)
}

func paramStringHasText(value string) bool { return value != "" }

// subjectInputs 把 subjects[] 里的每一项读成种子。列名与名单文件一致（中英文
// 别名由 recon 包解析），这里只做字段搬运，不在技能层再定一套。
func subjectInputs(params map[string]interface{}) []recon.SubjectInput {
	objects := paramObjectSlice(params, "subjects")
	if len(objects) == 0 {
		return nil
	}
	inputs := make([]recon.SubjectInput, 0, len(objects))
	for _, object := range objects {
		inputs = append(inputs, recon.SubjectInput{
			UnitName:   mapStringValue(object, "unit_name"),
			RootDomain: firstNonEmpty(mapStringValue(object, "root_domain"), mapStringValue(object, "domain")),
			Licence:    firstNonEmpty(mapStringValue(object, "licence"), mapStringValue(object, "icp_number")),
			Relation:   mapStringValue(object, "relation"),
			Stake:      mapStringValue(object, "stake"),
			Source:     mapStringValue(object, "source"),
			SourceRef:  mapStringValue(object, "source_ref"),
		})
	}
	return inputs
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func (s *ReconSkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "expand_entity",
		Description: reconSkillDescription,
		Parameters: []ParameterSchema{
			{
				Name:        "unit_names",
				Type:        "array",
				Description: "Complete registered company names to enumerate filings for, e.g. 深圳市腾讯计算机系统有限公司. The upstream matches character-exactly, so a brand or short name belongs in keyword instead",
				Required:    false,
				ItemsType:   "string",
			},
			{
				Name:        "root_domains",
				Type:        "array",
				Description: "Root domains already confirmed to belong to the entity, e.g. qq.com. They enter the DNS and engine stages directly, without waiting for the ICP stage",
				Required:    false,
				ItemsType:   "string",
			},
			{
				Name:        "subjects",
				Type:        "array",
				Description: "Entity list you already hold from an external, licensed source (preferred over any paid lookup this service does not do). Each item needs a complete unit name or a root domain",
				Required:    false,
				ItemsType:   "object",
				ItemsProperties: map[string]interface{}{
					"unit_name":   scalarProp("string", "Complete registered company name"),
					"root_domain": scalarProp("string", "Root domain of this subject"),
					"licence":     scalarProp("string", "Filing licence number, when the list has one"),
					"relation":    scalarProp("string", "Relation label exactly as the list states it (direct/indirect/…): kept verbatim"),
					"stake":       scalarProp("string", "Shareholding ratio exactly as the list states it, e.g. 51% or >51%: kept verbatim, never normalised, and it does not widen authorised scope"),
					"source":      scalarProp("string", "Where this row came from (file name, system, person)"),
					"source_ref":  scalarProp("string", "Reference for that source (path or URL)"),
				},
			},
			{
				Name:        "subject_list",
				Type:        "string",
				Description: "The same entity list as JSON or CSV text. Column names are matched case-insensitively and accept underscores, hyphens, spaces and common Chinese aliases (单位名 / 域名 / 备案号 / 持股比例 / 来源). A JSON item may carry root_domains as an array",
				Required:    false,
			},
			{
				Name:        "subject_list_format",
				Type:        "string",
				Description: "json or csv; omit to auto-detect (content starting with [ or { is JSON)",
				Required:    false,
			},
			{
				Name:        "keyword",
				Type:        "string",
				Description: "A brand or short name, used only when nothing more precise is known. With the company data channel enabled it is resolved into a complete registered name and joins the run like any other seed; without that channel it comes back as needs_resolution with no upstream request, which is not an empty result",
				Required:    false,
			},
			{
				Name:        "engines",
				Type:        "array",
				Description: "Which mapping engines to query with the discovered root domains, e.g. [\"fofa\",\"hunter\"]. Omit for every enabled engine that has a domain query template. Engines without a template are ignored rather than guessed",
				Required:    false,
				ItemsType:   "string",
			},
			{
				Name:        "include_external_sources",
				Type:        "boolean",
				Description: "Set true only when you accept that the seed domain is disclosed to third-party sources such as crt.sh. Both this switch and the deployment's own configuration must allow it, otherwise the stage is skipped",
				Required:    false,
				Default:     false,
			},
			{
				Name:        "max_subjects",
				Type:        "integer",
				Description: "Per-run confirmed-subject limit (default 1). Raise it to widen this run, but never above the value the deployment configured - when the deployment has not set recon.max_subjects, the built-in default of 1 is the ceiling",
				Required:    false,
			},
			{
				Name:        "max_root_domains",
				Type:        "integer",
				Description: "Number of root domains that may enter the DNS/engine stages (default 20). Lower or raise it, clamped to the deployment-configured value (recon.max_root_domains); the built-in default is the ceiling until the deployment raises it",
				Required:    false,
			},
			{
				Name:        "max_engine_searches",
				Type:        "integer",
				Description: "Total engine-search budget for this run (default 20). Lower or raise it, clamped to the deployment-configured value (recon.max_engine_searches)",
				Required:    false,
			},
			{
				Name:        "max_assets",
				Type:        "integer",
				Description: "Kept-asset ceiling (default 2000). Lower or raise it, clamped to the deployment-configured value (recon.max_assets)",
				Required:    false,
			},
			{
				Name:        "max_http_requests",
				Type:        "integer",
				Description: "Total outbound HTTP budget (default 100, covering ICP pages, engine searches and external lookups). Lower or raise it, clamped to the deployment-configured value (recon.max_http_requests)",
				Required:    false,
			},
			{
				Name:        "deadline_seconds",
				Type:        "integer",
				Description: "Per-run deadline (default 600 seconds). Lower or raise it, clamped to the deployment-configured value (recon.deadline_seconds)",
				Required:    false,
			},
			{
				Name:        "max_icp_pages",
				Type:        "integer",
				Description: "Raise the per-round ICP paging depth when one prefix of the upstream filing list is not enough (default 5). Unlike the other limits this one may be raised, but never above the deployment's hard ceiling; deeper paging still obeys the same minimum interval, back-off, HTTP budget and deadline, and a run that only walked a prefix is reported as partial",
				Required:    false,
			},
			{
				Name:        "max_icp_licence_variants",
				Type:        "integer",
				Description: "How many service numbers are tried under each base filing licence number in the ICP stage (default 5: the base itself plus -1 to -5). The upstream matches licence numbers character-exactly, so the base number and the unit name return only part of the filings; the service numbers are what surface the rest. Numbers the upstream already returned are never probed again. Clamped to the deployment-configured value (recon.icp_licence_variants)",
				Required:    false,
			},
			{
				Name:        "max_icp_licence_probes",
				Type:        "integer",
				Description: "Total number of licence-number probes in one run (default 20). One probe is one page of one licence number and it draws on the same HTTP budget as ICP paging, so this cap stops a subject with many licence numbers from starving the later stages; stopping here is reported as partial with the number of queued licence numbers left unprobed. Clamped to the deployment-configured value (recon.icp_licence_probes)",
				Required:    false,
			},
			{
				Name:        "icp_rounds",
				Type:        "integer",
				Description: "Raise the number of ICP scan rounds (default 1). The upstream returns a different ordering for the same pageNum at different times, so each extra round restarts at page 1 and the union is de-duplicated; rounds stop early on a rate limit or a failure, and the round count may not exceed the deployment's hard ceiling",
				Required:    false,
			},
			{
				Name:        "equity_rounds",
				Type:        "integer",
				Description: "Raise how many levels of 对外投资 / 股东 the equity stage walks (default 1: parents and children one level out, grandchildren require 2). This one may be raised, but never above the deployment's hard ceiling; it only spends more of the company channel's quota, and companies at a deeper level than this are still recorded as relationships but not expanded. The stage only runs when the deployment enables recon.equity_enabled and fengniao.enabled",
				Required:    false,
			},
			{
				Name:        "max_equity_companies",
				Type:        "integer",
				Description: "How many companies the equity tree may hold, seeds included (default 5). This is the same counter that decides whose 对外投资 / 股东 are read, so changing it changes both the tree and the number of company-channel requests; rows past the cap are still returned as relationships and the stage comes back partial. Clamped to the deployment-configured value (recon.max_equity_companies)",
				Required:    false,
			},
			{
				Name:        "recursion_rounds",
				Type:        "integer",
				Description: "How many extra rounds feed newly found root domains back as seeds (default 0: off). Each round only queries the domains the previous round discovered, and every round still shares the same engine-search, HTTP and asset budget, so extra rounds widen coverage rather than raise any ceiling. Expect a modest yield: most engine-reported hostnames normalise back to a root domain that was already queried, and the genuinely new ones come mainly from cross-root certificate or org hits. Clamped to the deployment-configured value (recon.max_recursion_rounds), so asking for more requires the deployment to raise it first",
				Required:    false,
			},
		},
		Returns: ReturnSchema{
			Type:        "object",
			Description: "One entity-expansion run: the normalised seeds (each with status ready or needs_resolution and the reason), the equity edges when that stage ran, the root domains that entered the later stages, the de-duplicated assets with their sources, confidence-scored relations, and one entry per stage carrying its own evidence (source, query, timestamp, outcome). uncertain[] lists everything this run could not answer as structured entries (kind / count / sample / detail): rate-limited ICP pages, unverified empty lists, failed engines, a company name that could not be confirmed, a company-channel quota that ran out. Classify by kind, not by parsing the text: budget_exhausted, deadline_reached, rate_limited, quota_exhausted, unverified_empty, auth_forbidden, invalid_credential, tool_unavailable, execution_failed, sampling, other - and an unverified_empty or rate_limited entry is NOT an absence. List-shaped entries inline at most 5 samples; the full list (when persistence is configured) is saved next to the run record and referenced from detail. next_steps carries suggested follow-up actions derived from this run's outcome (they are hints, not authorisation). truncated reports whether a budget, the deadline or a known-missing part stopped the run early. A truncated run is partial: it is never a complete picture.",
			Properties: map[string]interface{}{
				"run_id":      scalarProp("string", "Identifier of this run, also used for the saved run record"),
				"started_at":  scalarProp("string", "Run start (RFC3339)"),
				"finished_at": scalarProp("string", "Run end (RFC3339)"),
				"subjects": arrayProp("Normalised seeds, in the order they were given", objectProp(
					"One seed. status=needs_resolution means it was not queried at all and reason says why",
					[]string{"status"},
					map[string]interface{}{
						"unit_name":   scalarProp("string", "Complete registered company name, when given"),
						"root_domain": scalarProp("string", "Normalised root domain, when given or derived"),
						"licence":     scalarProp("string", "Filing licence number, copied verbatim from the list"),
						"relation":    scalarProp("string", "Relation label, copied verbatim"),
						"stake":       scalarProp("string", "Shareholding ratio, copied verbatim; never normalised"),
						"source":      scalarProp("string", "Where this seed came from"),
						"source_ref":  scalarProp("string", "Reference for that source"),
						"index":       scalarProp("integer", "Position in the request"),
						"status":      enumProp("string", "Whether this seed could be queried", "ready", "needs_resolution"),
						"reason":      scalarProp("string", "Why it could not be queried, present for needs_resolution"),
					})),
				"equity": arrayProp("Parent/child edges found by the equity stage, one per upstream row, in the order they were read. Empty when the stage did not run or found nothing - an empty list here means 'no edge was read', never 'this group has no subsidiaries'", objectProp(
					"One 母→子 edge. Parent is always the shareholder side and child the invested side, whichever direction the row came from",
					[]string{"level", "parent", "child", "relation", "source"},
					map[string]interface{}{
						"level":         scalarProp("integer", "Depth of the newly found side: the seed is level 1, its subsidiaries and its shareholders are level 2, and so on"),
						"parent":        scalarProp("string", "Shareholding side of this edge"),
						"child":         scalarProp("string", "Invested side of this edge"),
						"company":       scalarProp("string", "The side this edge discovered (the one that would join the tree)"),
						"relation":      scalarProp("string", "Relation as the upstream states it: 对外投资 or 股东, kept verbatim rather than collapsed into 控股/参股"),
						"source_ref":    scalarProp("string", "Upstream dimension this edge was read from: B4 (对外投资) or B2 (股东)"),
						"stake":         scalarProp("string", "Shareholding ratio exactly as the upstream row recorded it (B4 row: funderRatio, B2 row: fundedRatio). Never normalised and never used to infer control"),
						"subject_added": scalarProp("boolean", "True when this company also became a seed and went through the later stages; false when it only appears in the edge (name already in the tree, not an organisation-shaped name, or the company cap was reached)"),
						"source":        scalarProp("string", "Where this edge came from: fengniao"),
					})),
				"equity_count": scalarProp("integer", "Number of equity edges returned"),
				"root_domains": stringListProp("Root domains that entered the DNS and engine stages, in order"),
				"assets": arrayProp("De-duplicated assets. Every asset names the source(s) that reported it. body and banner here are UTF-8-safe fragments capped at 4096 bytes and omitted when empty; query_assets keeps the same body in extra.body and the banner in body_snippet", objectProp(
					"One asset. key is the de-duplication key: ip:port for a service, ip for a host address, host:<name> for a name-only claim",
					[]string{"key", "source"},
					map[string]interface{}{
						"key":      scalarProp("string", "De-duplication key"),
						"ip":       scalarProp("string", "Address, when known"),
						"port":     scalarProp("integer", "Port; 0 means no port-level claim"),
						"protocol": scalarProp("string", "Protocol as reported by the source"),
						"host":     scalarProp("string", "Hostname, when known"),
						"aliases":  stringListProp("Other hostnames that resolved to or served the same asset"),
						"url":      scalarProp("string", "URL as reported by the source"),
						"title":    scalarProp("string", "Page title as reported by the source"),
						"source":   scalarProp("string", "Primary source (engine name, dns, or an external source)"),
						"sources":  stringListProp("Every source that reported this asset"),
						"icon":     scalarProp("string", "Icon fingerprint, when the source reported one"),
						"cert":     scalarProp("string", "Certificate fingerprint, when the source reported one"),
						"body":     scalarProp("string", "HTTP response body fragment reported by the engine, capped at 4096 bytes"),
						"banner":   scalarProp("string", "Raw service banner or response fingerprint reported by the engine, capped at 4096 bytes"),
					})),
				"asset_count": scalarProp("integer", "Number of de-duplicated assets"),
				"dedupe_rate": scalarProp("number", "1 - kept/received; 0 when nothing was received (not the same as 'everything was de-duplicated')"),
				"relations": arrayProp("Inferred relations. confidence is a documented heuristic, and every entry says out loud that it is not proof", objectProp(
					"One inference between two assets sharing an attribute",
					[]string{"kind", "from", "to", "confidence", "basis"},
					map[string]interface{}{
						"kind":       enumProp("string", "Which attribute was shared", recon.RelationSameCertificate, recon.RelationSameIconHash, recon.RelationSameTitle),
						"from":       scalarProp("string", "Asset key the relation starts from"),
						"to":         scalarProp("string", "Asset key the relation points to"),
						"confidence": scalarProp("number", "Heuristic confidence for this kind of inference; it orders leads, it does not decide anything"),
						"basis":      scalarProp("string", "The shared value and why the confidence is what it is"),
						"caveat":     scalarProp("string", "Always present: this is an inference, not a fact, and it does not widen authorized scope"),
					})),
				"stages": arrayProp("One entry per stage, in fixed order (input, equity, icp, dns, engines, external_sources, correlate). Evidence inside a stage is what makes a conclusion traceable; an empty evidence list means the stage produced nothing", objectProp(
					"One stage of the run",
					[]string{"name", "status"},
					map[string]interface{}{
						"name":        scalarProp("string", "input | equity | icp | dns | engines | external_sources | correlate"),
						"status":      enumProp("string", "completed (every source answered), partial (some did), skipped (not executed, reason in summary) or failed (nothing came back)", "completed", "partial", "skipped", "failed"),
						"started_at":  scalarProp("string", "Stage start (RFC3339)"),
						"finished_at": scalarProp("string", "Stage end (RFC3339)"),
						"summary":     scalarProp("string", "What this stage did or why it was skipped"),
						"evidence": arrayProp("Traceable sources of this stage", objectProp(
							"One source record: which source, which query, when, with what outcome",
							[]string{"source", "outcome", "at"},
							map[string]interface{}{
								"kind":    scalarProp("string", "subject_input | equity_link | icp_filing | dns_record | engine_search | external_lookup | relation_inference"),
								"source":  scalarProp("string", "Engine name, icp, dns, or the external source's name"),
								"query":   scalarProp("string", "The query or keyword that produced this evidence"),
								"at":      scalarProp("string", "When this evidence was produced (RFC3339)"),
								"outcome": scalarProp("string", "Outcome as reported by the source (ok, empty_unverified, rate_limited, error, inferred, …)"),
								"count":   scalarProp("integer", "Items this evidence carried; 0 only means 'nothing' when outcome says the source answered"),
								"detail":  scalarProp("string", "Human-readable supplement"),
							})),
						"uncertain": uncertaintySchema("stage"),
						"notes":     stringListProp("Non-verdict notes, such as a third-party caveat"),
					})),
				"budget": objectProp(
					"What this run was allowed to spend and what it actually spent",
					[]string{"limits", "used", "truncated"},
					map[string]interface{}{
						"limits":    mapProp("Effective limits for this run", scalarProp("integer", "")),
						"used":      mapProp("Consumed budget by name; a name that does not appear was never used", scalarProp("integer", "")),
						"kinds":     stringListProp("Budget names that appeared, in first-use order"),
						"exhausted": stringListProp("Human-readable reasons the run was cut short"),
						"truncated": scalarProp("boolean", "True when a budget or the deadline stopped the run early"),
					}),
				"uncertain":  uncertaintySchema("run"),
				"next_steps": stringListProp("Suggested follow-up actions derived from this run's outcome (raise a limit within the deployment ceiling, fix credentials per self_check, verify DNS-only assets via check_reachability). They are hints, not authorisation: decide and scope them yourself"),
				"truncated":  scalarProp("boolean", "True when the run was cut short: partial results, not a complete picture"),
				"notes":      stringListProp("Run-level notes: dedupe accounting, recursion setting, where the run record was saved"),
				"caveat":     scalarProp("string", "Always present: what the results do and do not cover"),
			},
		},
	}
}

func (s *ReconSkill) IsEnabled() bool { return true }
