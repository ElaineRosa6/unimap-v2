package verifier

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// TestConfigureOverridesOnlyGivenFields：Options 里大于 0 的字段才覆盖，没给的那几项
// 保留 NewPortVerifier 的内置默认值。配置层用 0 表示"用默认值"，两边必须是同一条
// 规则，否则漏配一项就会把默认超时改成 0（等于立刻超时）。
func TestConfigureOverridesOnlyGivenFields(t *testing.T) {
	v := NewPortVerifier()
	before := *v

	v.Configure(Options{ConnectTimeout: 2 * time.Second, Concurrency: 7})

	assert.Equal(t, 2*time.Second, v.ConnectTimeout)
	assert.Equal(t, 7, v.Concurrency)
	assert.Equal(t, before.ReadTimeout, v.ReadTimeout, "没给的字段必须保留内置默认值")
	assert.Equal(t, before.RateLimit, v.RateLimit, "没给的字段必须保留内置默认值")
}

// TestWithOptionsAppliesAtConstruction：构造选项与 Configure 是同一条路径，装配方
// 可以在建验证器时一次把配置带上。
func TestWithOptionsAppliesAtConstruction(t *testing.T) {
	v := NewPortVerifier(WithOptions(Options{
		ReadTimeout: 500 * time.Millisecond,
		RateLimit:   time.Millisecond,
	}))

	assert.Equal(t, 500*time.Millisecond, v.ReadTimeout)
	assert.Equal(t, time.Millisecond, v.RateLimit)
}
