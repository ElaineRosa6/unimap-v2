package engine_test

import (
	"strings"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildAllEngines 注册全部五个引擎，用来校验它们发布给 LLM 的语法速查表。
func buildAllEngines() *engine.EngineRegistry {
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("key", "user@example.test"))
	registry.Register("hunter", engine.NewHunterAdapter("key"))
	registry.Register("quake", engine.NewQuakeAdapter("key"))
	registry.Register("shodan", engine.NewShodanAdapter("key"))
	registry.Register("zoomeye", engine.NewZoomEyeAdapter("key"))
	return registry
}

func TestEveryEnginePublishesACompleteSyntaxSheet(t *testing.T) {
	capabilities := buildAllEngines().GetCapabilities()
	require.Len(t, capabilities, 5)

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

// 五家里最容易教错的是"用什么拼条件"：FOFA / Hunter / ZoomEye 用符号 && ||，
// Quake 用英文词 AND / OR / NOT，Shodan 只能空格并列。示例里教错了，
// LLM 就会照着写出引擎直接拒绝的语句。
func TestEngineExamplesUseTheirOwnConnectors(t *testing.T) {
	capabilities := buildAllEngines().GetCapabilities()

	for _, name := range []string{"fofa", "hunter", "zoomeye"} {
		syntax := capabilities[name].QuerySyntax
		assert.Contains(t, syntax.ExampleSimple, `="`, "%s 的示例要用 field=\"value\" 写法", name)
		assert.Contains(t, syntax.ExampleCombined, "&&", "%s 的组合示例要示范 && 连接", name)
	}

	quake := capabilities["quake"].QuerySyntax
	assert.Contains(t, strings.ToUpper(quake.ExampleCombined), "AND", "Quake 用 AND/OR/NOT 英文词")
	assert.NotContains(t, quake.ExampleCombined, "&&", "Quake 不认 &&")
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
		"fofa":    `="`,
		"hunter":  `="`,
		"zoomeye": `="`,
		"quake":   ":",
		"shodan":  ":",
	}
	for name, separator := range separators {
		assert.Contains(t, capabilities[name].QuerySyntax.FieldFormat, separator,
			"%s 的字段写法里要出现 %q", name, separator)
	}
}
