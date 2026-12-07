package executor

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
	"github.com/ElaineRosa6/unimap-v2/internal/verifier"
)

// TestSetVerifierOptionsReachesVerifier：配置里的 verifier 段必须真的装到执行器内置
// 的验证器上。装配点漏掉一行的话，主动模式的探测参数永远停在写死的 5s/3s/100/10ms，
// 而这正是慢网络部署唯一能拧的旋钮。
func TestSetVerifierOptionsReachesVerifier(t *testing.T) {
	e := NewExecutor(engine.NewEngineRegistry(), processor.NewResultProcessor())
	assert.NotNil(t, e.Verifier())

	e.SetVerifierOptions(verifier.Options{
		ConnectTimeout: 2 * time.Second,
		ReadTimeout:    time.Second,
		Concurrency:    7,
		RateLimit:      time.Millisecond,
	})

	assert.Equal(t, 2*time.Second, e.Verifier().ConnectTimeout)
	assert.Equal(t, time.Second, e.Verifier().ReadTimeout)
	assert.Equal(t, 7, e.Verifier().Concurrency)
	assert.Equal(t, time.Millisecond, e.Verifier().RateLimit)
}

// TestSetVerifierOptionsKeepsDefaultsForMissingFields：零值字段不覆盖，验证器对零值
// 的解释是"用内置默认值"，与配置层 0 表示用默认值同一条规则。
func TestSetVerifierOptionsKeepsDefaultsForMissingFields(t *testing.T) {
	e := NewExecutor(engine.NewEngineRegistry(), processor.NewResultProcessor())
	before := *e.Verifier()

	e.SetVerifierOptions(verifier.Options{Concurrency: 3})

	assert.Equal(t, 3, e.Verifier().Concurrency)
	assert.Equal(t, before.ConnectTimeout, e.Verifier().ConnectTimeout)
	assert.Equal(t, before.ReadTimeout, e.Verifier().ReadTimeout)
	assert.Equal(t, before.RateLimit, e.Verifier().RateLimit)
}
