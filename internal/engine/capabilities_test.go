package engine_test

import (
	"strings"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildAllEngines 注册解析已落地的引擎，用来校验它们发布给 LLM 的语法速查表。
func buildAllEngines() *engine.EngineRegistry {
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("key", "user@example.test"))
	registry.Register("hunter", engine.NewHunterAdapter("key"))
	registry.Register("quake", engine.NewQuakeAdapter("key"))
	registry.Register("shodan", engine.NewShodanAdapter("key"))
	registry.Register("zoomeye", engine.NewZoomEyeAdapter("key"))
	registry.Register("daydaymap", engine.NewDayDayMapAdapter("key"))
	return registry
}

func TestEveryEnginePublishesACompleteSyntaxSheet(t *testing.T) {
	capabilities := buildAllEngines().GetCapabilities()
	require.Len(t, capabilities, 6)

	for name, capability := range capabilities {
		t.Run(name, func(t *testing.T) {
			syntax := capability.QuerySyntax
			assert.NotEmpty(t, syntax.Operators, "缺少运算符说明")
			assert.NotEmpty(t, syntax.FieldFormat, "缺少字段写法")
			assert.NotEmpty(t, syntax.Quoting, "缺少取值引号规则")
			assert.NotEmpty(t, syntax.ExampleSimple)
			assert.NotEmpty(t, syntax.ExampleCombined)
			assert.NotEmpty(t, syntax.ExampleComplex)
			assert.NotEmpty(t, syntax.Notes)
			assert.NotEmpty(t, syntax.Provenance)
			assert.NotEmpty(t, capability.SupportedFields)

			examples := map[string]struct{}{
				syntax.ExampleSimple:   {},
				syntax.ExampleCombined: {},
				syntax.ExampleComplex:  {},
			}
			assert.Len(t, examples, 3, "三条示例必须是三条不同的语句，重复等于少给一条")
		})
	}
}

// 最容易教错的是"用什么拼条件"：FOFA / Hunter / ZoomEye / DayDayMap 用符号 && ||，
// Quake 用英文词 AND / OR / NOT，Shodan 只能空格并列。示例里教错了，
// LLM 就会照着写出引擎直接拒绝的语句。
func TestEngineExamplesUseTheirOwnConnectors(t *testing.T) {
	capabilities := buildAllEngines().GetCapabilities()

	for _, name := range []string{"fofa", "hunter", "zoomeye", "daydaymap"} {
		syntax := capabilities[name].QuerySyntax
		assert.Contains(t, syntax.ExampleSimple, `="`, "%s 的示例要用 field=\"value\" 写法", name)
		assert.Contains(t, syntax.ExampleCombined, "&&", "%s 的组合示例要示范 && 连接", name)
	}

	// Quake 2026-10-12 实测：&& 与 AND、|| 与 OR 命中完全同一批数据
	// （app:"Apache" AND port:443 与 app:"Apache" && port:443 同为 131600841 条），
	// 所以四种连接符都可以用。这里不断言"Quake 不认 &&"了——那个说法是错的，
	// 照着它会教 agent 把合法查询判成非法。
	quake := capabilities["quake"].QuerySyntax
	assert.Contains(t, strings.ToUpper(quake.ExampleCombined), "AND", "Quake 的示例要示范 AND")
	assert.Contains(t, quake.Operators, "&&", "实测 Quake 接受 &&，运算符清单里要有")
	assert.NotContains(t, quake.FieldFormat, `="`, "Quake 的字段写法是 field:value，不是 field=\"value\"")

	shodan := capabilities["shodan"].QuerySyntax
	for _, example := range []string{shodan.ExampleSimple, shodan.ExampleCombined, shodan.ExampleComplex} {
		assert.NotContains(t, example, "&&", "Shodan 不支持 &&")
		assert.NotContains(t, example, "||", "Shodan 不支持跨字段 ||")
	}
	assert.Contains(t, shodan.Notes, "-", "Shodan 的取反是 -filter:value，必须写进说明")
}

// 分隔符是另一处容易搞混的地方：FOFA / Hunter / ZoomEye 用 =，Quake / Shodan 用 :。
func TestEngineFieldFormatsSplitOnEqualsVersusColon(t *testing.T) {
	capabilities := buildAllEngines().GetCapabilities()
	separators := map[string]string{
		"fofa":      `="`,
		"hunter":    `="`,
		"zoomeye":   `="`,
		"daydaymap": `="`,
		"quake":     ":",
		"shodan":    ":",
	}
	for name, separator := range separators {
		assert.Contains(t, capabilities[name].QuerySyntax.FieldFormat, separator,
			"%s 的字段写法里要出现 %q", name, separator)
	}
}

// 每台引擎的来源标注都要说清"验证到什么程度"和"出错时该怎么办"。没有后半句，
// 调用方（尤其是 LLM）会把一个未经核对的字段名当成既定事实，一次语法错误会被读成
// "这个域名没有资产"——那是一条空结果结论，不是一次写法问题。
func TestEverySyntaxSheetStatesItsProvenanceAndWhatToDo(t *testing.T) {
	capabilities := buildAllEngines().GetCapabilities()

	for name, capability := range capabilities {
		t.Run(name, func(t *testing.T) {
			provenance := capability.QuerySyntax.Provenance
			assert.Contains(t, provenance, "先怀疑这张表",
				"%s 的来源标注要给出遇到语法错误时的第一步", name)
			assert.Contains(t, provenance, "不要当成\"这个目标没有资产\"",
				"%s 的来源标注必须阻止把语法错误读成空结果", name)
			assert.Contains(t, provenance, "单条件 + 双引号",
				"%s 的来源标注要给出可执行的退路", name)
		})
	}

	// 誊写来的四台要直说"没验证过"，并且各自写清 2026-10-12 卡在哪一步：四台的
	// 卡点不同（额度耗尽 / 无 API 权限 / 积分不足 / 没有 Key），调用方该做的事也
	// 不同，压成一句"未验证"就等于没说。
	for _, name := range []string{"fofa", "hunter", "shodan", "zoomeye"} {
		provenance := capabilities[name].QuerySyntax.Provenance
		assert.Contains(t, provenance, "未用真实账号回跑验证",
			"%s 的来源标注必须写明这张表没验证过", name)
		assert.Contains(t, provenance, "2026-10-12",
			"%s 的来源标注要写清这一轮试到哪一步卡住了", name)
	}

	// Quake 是七台里唯一逐条回跑过的，措辞必须和另外几台区分开。
	quake := capabilities["quake"].QuerySyntax.Provenance
	assert.Contains(t, quake, "逐条回跑过", "Quake 的来源标注要说明它真跑过")
	assert.NotContains(t, quake, "未用真实账号回跑验证",
		"Quake 已经跑过了，不能还挂着“没验证”四个字")

	// DayDayMap 曾经验证过、但当前钥匙已失效——两件事都要写，只写一半会误导。
	daydaymap := capabilities["daydaymap"].QuerySyntax.Provenance
	assert.Contains(t, daydaymap, "实测过", "DayDayMap 的实测证据要写进来源标注")
	assert.Contains(t, daydaymap, "Key 已失效",
		"同时也要写清 2026-10-12 用同一份配置的 Key 再跑时上游判它无效")
	assert.Contains(t, daydaymap, "曾经验证过、当前钥匙不可用",
		"结论要落在“曾经验证过但当前不可用”，不能读成“已验证”")
}

// Hunter 这一轮拿到了比"文档说要登录"更硬的结论：这把账号根本没有 API 访问权限。
// 来源标注要写这个实测结论，而不是抄文档那句"帮助页需要登录态"。
func TestHunterProvenanceNamesItsExtraUncertainty(t *testing.T) {
	hunter := buildAllEngines().GetCapabilities()["hunter"].QuerySyntax.Provenance
	assert.Contains(t, hunter, "账号无 API 访问权限",
		"2026-10-12 实测到的卡点要写进来源标注")
	assert.Contains(t, hunter, "需升级为付费账号",
		"要写清卡点是账号档位，不是语法问题")
}

// 每台引擎都要公布三档精度分级，并且低精度档必须写清"为什么不可信"。
func TestEveryEnginePublishesQueryPrecisionTiers(t *testing.T) {
	capabilities := buildAllEngines().GetCapabilities()

	for name, capability := range capabilities {
		t.Run(name, func(t *testing.T) {
			require.Len(t, capability.PrecisionTiers, 3, "精度分级要覆盖 high/medium/low 三档")
			seen := map[string]engine.PrecisionTier{}
			for _, tier := range capability.PrecisionTiers {
				assert.NotEmpty(t, tier.Fields, "%s 档缺少字段清单", tier.Tier)
				assert.NotEmpty(t, tier.Note, "%s 档缺少说明", tier.Tier)
				seen[tier.Tier] = tier
			}
			high, ok := seen[engine.PrecisionHigh]
			require.True(t, ok, "缺少高精度档")
			assert.Contains(t, high.Fields, "ip", "高精度档至少要有 IP 这类结构化字段")

			low, ok := seen[engine.PrecisionLow]
			require.True(t, ok, "缺少低精度档")
			assert.Contains(t, low.Note, "误报", "低精度档要直说误报风险")
			assert.Contains(t, low.Note, "AssessKeywordConfidence",
				"低精度档要指向置信度评估，而不是只说\"小心\"")
		})
	}
}
