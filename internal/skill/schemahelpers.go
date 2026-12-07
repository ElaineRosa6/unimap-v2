package skill

// 这些助手只拼 JSON Schema 片段。四个技能的返回结构都在各自的 GetSchema 里
// 用它们写一次，再由 DescribeSkill 统一发给三个传输层——结构只有一份定义，
// 不会在 REST、MCP 和工具描述之间各自漂移。

func scalarProp(typ, description string) map[string]interface{} {
	return map[string]interface{}{"type": typ, "description": description}
}

// enumProp 描述取值受限的字符串字段（例如执行 outcome）。枚举写进 schema 后
// 调用方可以直接校验，不用靠说明文字猜有哪些取值。
func enumProp(typ, description string, values ...string) map[string]interface{} {
	return map[string]interface{}{
		"type":        typ,
		"description": description,
		"enum":        values,
	}
}

func arrayProp(description string, items map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{
		"type":        "array",
		"description": description,
		"items":       items,
	}
}

// mapProp 描述"键不固定、值同构"的对象，例如逐引擎的计数或逐引擎的配额。
func mapProp(description string, values map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{
		"type":                 "object",
		"description":          description,
		"additionalProperties": values,
	}
}

func objectProp(description string, required []string, properties map[string]interface{}) map[string]interface{} {
	schema := map[string]interface{}{
		"type":        "object",
		"description": description,
		"properties":  properties,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

// stringListProp 描述字符串数组（错误列表、引擎名列表这类）。
func stringListProp(description string) map[string]interface{} {
	return arrayProp(description, scalarProp("string", ""))
}

// paginationSchema 描述逐引擎的分页与完整度证据。没有这一块，调用方无法区分
// "这个引擎只有 3 条"和"我们只取了 12,000 条里的第一页"。
func paginationSchema() map[string]interface{} {
	return objectProp(
		"Which upstream page this call fetched and whether more matches exist. Read stop_reason: has_more and truncated are only meaningful when has_more_known is true",
		[]string{"page", "page_size", "returned_count", "upstream_total", "upstream_total_known", "has_more", "has_more_known", "truncated", "stop_reason"},
		map[string]interface{}{
			"page":                 scalarProp("integer", "1-based upstream page requested"),
			"page_size":            scalarProp("integer", "Effective upstream page width requested"),
			"returned_count":       scalarProp("integer", "Assets this page returned"),
			"upstream_total":       scalarProp("integer", "Upstream match count for the whole query; only meaningful when upstream_total_known is true"),
			"upstream_total_known": scalarProp("boolean", "False means the engine reported no total: the zero value is unknown, not zero matches"),
			"has_more":             scalarProp("boolean", "True when the match set extends beyond this page; only meaningful when has_more_known is true"),
			"has_more_known":       scalarProp("boolean", "False means completeness is unknown, not that the result is complete"),
			"truncated":            scalarProp("boolean", "True when more matches exist beyond this page"),
			"stop_reason":          scalarProp("string", "complete (the match set ended inside this page), page_limit (more matches exist and only one page was fetched), or unknown (the engine reported no total)"),
		})
}

// costSchema 描述本次调用的消耗证据。七台空间引擎里只有 Hunter 在搜索响应里直接回
// 消耗计数，因此 known=false 是常态：那是"未知"，不是"免费"。配置单价（见
// get_engine_info 的 cost_model）是价目表，不是本次账单。
func costSchema() map[string]interface{} {
	return objectProp(
		"Consumption evidence for this call. known=false is the explicit unknown, not zero cost: only Hunter reports counters on the search response, and configured pricing is not a receipt",
		[]string{"known"},
		map[string]interface{}{
			"known":           scalarProp("boolean", "True only when the upstream response itself carried consumption counters"),
			"upstream_report": mapProp("The upstream's own counters copied verbatim under the upstream's field names (Hunter: consume_quota, rest_quota); their meaning is the upstream's, not this service's", scalarProp("number", "")),
			"source":          scalarProp("string", "Which response the counters came from; empty while known is false"),
		})
}

// engineSourceSchema 描述逐引擎的贡献与完整度：条数、耗时、失败原因、分页证据与消耗证据。
func engineSourceSchema() map[string]interface{} {
	return objectProp(
		"One engine's contribution to this response and how complete it is",
		[]string{"engine", "total_assets", "duration_ms", "pagination", "cost"},
		map[string]interface{}{
			"engine":        scalarProp("string", "Engine name"),
			"total_assets":  scalarProp("integer", "Assets this engine contributed to the response"),
			"duration_ms":   scalarProp("integer", "Wall-clock time spent on this engine"),
			"error":         scalarProp("string", "Why this engine contributed nothing; absent when it succeeded"),
			"pagination":    paginationSchema(),
			"cost":          costSchema(),
			"credential_id": scalarProp("string", "Which credential slot served this call when the engine runs on a pool of keys (engine#legacy or a configured credentials[].id); absent on a single-adapter engine"),
		})
}

// assetSchema 描述处理后资产的字段。query_assets 的输出契约和调用方对
// reliability / verification / annotations 的理解都引用这一份定义。
func assetSchema() map[string]interface{} {
	return objectProp(
		"One processed asset. Fields the engine and the verification pipeline left empty are omitted rather than defaulted",
		nil,
		map[string]interface{}{
			"ip":           scalarProp("string", "IPv4/IPv6 address"),
			"port":         scalarProp("integer", "Port"),
			"protocol":     scalarProp("string", "Transport or application protocol"),
			"host":         scalarProp("string", "Hostname as reported by the engine"),
			"url":          scalarProp("string", "URL when the engine reported one"),
			"title":        scalarProp("string", "Page title"),
			"body_snippet": scalarProp("string", "Service banner or fingerprint fragment, not the HTTP body; the body is in extra.body. Both are capped at 4096 bytes"),
			"server":       scalarProp("string", "Server header"),
			"headers":      mapProp("Response headers kept verbatim", scalarProp("string", "")),
			"status_code":  scalarProp("integer", "HTTP status code"),
			"country_code": scalarProp("string", "Country code"),
			"region":       scalarProp("string", "Region"),
			"city":         scalarProp("string", "City"),
			"asn":          scalarProp("string", "Autonomous system number"),
			"org":          scalarProp("string", "Organisation"),
			"isp":          scalarProp("string", "ISP"),
			"source":       scalarProp("string", "Engine that produced the record"),
			"extra":        mapProp("Engine-specific leftovers", map[string]interface{}{}),
			"reliability":  reliabilityProp(),
			"source_count": scalarProp("integer", "How many engines saw this asset"),
			"sources":      stringListProp("Engines that saw this asset"),
			"verified":     scalarProp("boolean", "Whether port verification ran and succeeded"),
			"verification": objectProp("Present only when verification ran", nil, verificationSchema()),
			"annotations":  objectProp("Present only in active/aggressive modes", nil, annotationSchema()),
			"first_seen":   scalarProp("string", "Earliest sighting (RFC3339)"),
			"last_seen":    scalarProp("string", "Latest sighting (RFC3339)"),
		})
}

// reliabilityProp 描述 L0-L3 等级。类型必须是 string：ReliabilityLevel 自己的
// MarshalJSON 就输出 "L0".."L3"，声明成 integer 会让调用方按数字解析。
func reliabilityProp() map[string]interface{} {
	return map[string]interface{}{
		"type":        "string",
		"description": "L0-L3 reliability: L0 single engine without verification, L1 single engine + port verification, L2 two-engine cross-validation, L3 three or more engines. Encoded as a string, not an integer",
		"enum":        []string{"L0", "L1", "L2", "L3"},
	}
}

func verificationSchema() map[string]interface{} {
	return map[string]interface{}{
		"status":           scalarProp("string", "Verified status"),
		"confidence":       scalarProp("number", "0-1 confidence"),
		"current_status":   scalarProp("string", "Status observed now"),
		"original_status":  scalarProp("string", "Status the engine reported"),
		"status_changed":   scalarProp("boolean", "Whether the two differ"),
		"response_time_ms": scalarProp("integer", "Probe round-trip time"),
		"service":          scalarProp("string", "Fingerprinted service"),
		"version":          scalarProp("string", "Service version when fingerprinted"),
		"fingerprint":      scalarProp("string", "Raw fingerprint evidence"),
		"verified_at":      scalarProp("string", "Probe time (RFC3339)"),
		"expires_at":       scalarProp("string", "When this verification goes stale (RFC3339)"),
	}
}

func annotationSchema() map[string]interface{} {
	return map[string]interface{}{
		"is_expired":              scalarProp("boolean", "Whether the record looks stale"),
		"risk_level":              scalarProp("string", "Risk bucket"),
		"risk_factors":            stringListProp("Reasons behind the risk level"),
		"freshness":               scalarProp("number", "0-1 freshness"),
		"cross_verified":          scalarProp("boolean", "Whether several engines agreed"),
		"verification_status":     scalarProp("string", "Verification outcome"),
		"verification_confidence": scalarProp("number", "0-1 confidence"),
		"geo":                     objectProp("Geolocation when resolved", nil, geoSchema()),
		"tags":                    stringListProp("Free-form tags"),
	}
}

func geoSchema() map[string]interface{} {
	return map[string]interface{}{
		"country":  scalarProp("string", "Country"),
		"province": scalarProp("string", "Province"),
		"city":     scalarProp("string", "City"),
		"lat":      scalarProp("number", "Latitude"),
		"lon":      scalarProp("number", "Longitude"),
	}
}

// quotaSchema 描述单个引擎的配额对象，check_quota 的两种返回形态共用它。
func quotaSchema() map[string]interface{} {
	return objectProp(
		"Quota and authentication state as the engine adapter reports it",
		nil,
		map[string]interface{}{
			"engine":          scalarProp("string", "Engine name"),
			"has_api_key":     scalarProp("boolean", "Whether an API key is configured"),
			"api_key_balance": scalarProp("number", "Balance, meaningful only when balance_known is true; otherwise it is just the zero value"),
			"balance_known":   scalarProp("boolean", "True only when the engine actually reported a balance. False means the balance is unknown (the lookup failed or was never made) — never read it as 'exhausted'"),
			"last_check_time": scalarProp("string", "Last quota check (RFC3339)"),
			"expires_at":      scalarProp("string", "Credential expiry (RFC3339); zero time when there is none"),
			"error":           scalarProp("string", "Why this engine's balance is unknown; present only on the unknown form"),
		})
}

// querySyntaxSchema 是引擎语法速查表，get_engine_info 的两种返回形态共用。
func querySyntaxSchema() map[string]interface{} {
	return objectProp(
		"Query cheat sheet. An empty field is a real gap, not a formatting choice",
		[]string{"operators", "field_format", "quoting"},
		map[string]interface{}{
			"operators":        scalarProp("string", "Which connectors this engine accepts"),
			"field_format":     scalarProp("string", "How a field is written: 'field=value' or 'field:value'"),
			"quoting":          scalarProp("string", "When values need quotes"),
			"example_simple":   scalarProp("string", "Single-condition example"),
			"example_combined": scalarProp("string", "Two-condition example"),
			"example_complex":  scalarProp("string", "Realistic multi-condition example"),
			"notes":            scalarProp("string", "Engine-specific traps"),
			"provenance":       scalarProp("string", "Where this table came from and how much to trust it"),
		})
}

func rateLimitSchema() map[string]interface{} {
	return objectProp("Declared rate limits", nil, map[string]interface{}{
		"qps":                 scalarProp("integer", "Queries per second"),
		"requests_per_minute": scalarProp("integer", "Requests per minute"),
		"requests_per_day":    scalarProp("integer", "Requests per day"),
	})
}

func costModelSchema() map[string]interface{} {
	return objectProp("How this engine charges", nil, map[string]interface{}{
		"cost_per_query": scalarProp("number", "Cost per query"),
		"cost_per_asset": scalarProp("number", "Cost per returned asset"),
		"free_quota":     scalarProp("integer", "Free quota"),
	})
}

// engineInfoSchema 描述单个引擎的语法速查表，get_engine_info 的两种返回形态
// 共用它。
func engineInfoSchema() map[string]interface{} {
	return objectProp(
		"Everything needed to write this engine's native queries",
		[]string{"name", "query_syntax", "supported_fields"},
		map[string]interface{}{
			"name":             scalarProp("string", "Engine name"),
			"type":             scalarProp("string", "Engine category"),
			"auth_method":      scalarProp("string", "How this engine authenticates"),
			"query_syntax":     querySyntaxSchema(),
			"supported_fields": stringListProp("Field names this engine accepts"),
			"strengths":        stringListProp("What this engine is good at"),
			"rate_limit":       rateLimitSchema(),
			"cost_model":       costModelSchema(),
			"enabled":          scalarProp("boolean", "Whether the adapter is enabled"),
		})
}

// uncertaintySchema 描述结构化不确定项（recon 的 stage.uncertain 与 run.uncertain
// 共用一套形状）。kind 是给 AI 决定下一步用的，Detail 只是人读的补充；列表类
// 不确定项只带 count 与至多 5 个样本，完整清单由 detail 里的落盘路径引用。
func uncertaintySchema(where string) map[string]interface{} {
	properties := map[string]interface{}{
		"kind": enumProp("string",
			"Machine-readable class the caller can act on without parsing the text: budget_exhausted | deadline_reached | rate_limited | quota_exhausted | unverified_empty | auth_forbidden | invalid_credential | tool_unavailable | execution_failed | sampling | other",
			"budget_exhausted", "deadline_reached", "rate_limited", "quota_exhausted", "unverified_empty",
			"auth_forbidden", "invalid_credential", "tool_unavailable", "execution_failed", "sampling", "other"),
		"count":  scalarProp("integer", "Affected item count (truncated seeds, unresolved hosts); 0 means the uncertainty is not itemised"),
		"sample": stringListProp("Up to 5 affected items; the full list is never inlined in the text (its saved path is in detail when persistence is configured)"),
		"source": scalarProp("string", "The source that produced it (engine name, dns, subfinder, dnsx, icp, input)"),
		"detail": scalarProp("string", "Human-readable supplement; the affected items live in count/sample, not here"),
	}
	description := "Everything this stage could not answer, machine-readable by kind: an unverified_empty or rate_limited entry is NOT an absence"
	if where == "run" {
		description = "Every reason this run could not give a reliable answer, machine-readable by kind; the stage field says where each entry came from"
		properties["stage"] = scalarProp("string", "The stage that produced this entry")
	}
	return arrayProp(description, objectProp("", []string{"kind"}, properties))
}
