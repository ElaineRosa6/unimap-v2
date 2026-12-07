package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/verifier"
)

// TestSetVerifierOptionsReachesExecutorVerifier 守住门面到执行器的这一跳：
// ApplySystemOptions 只认 V2QueryService，少这一行配置就停在写死的默认值上。
func TestSetVerifierOptionsReachesExecutorVerifier(t *testing.T) {
	svc := NewV2QueryService(engine.NewEngineRegistry())

	svc.SetVerifierOptions(verifier.Options{ConnectTimeout: 4 * time.Second, Concurrency: 11})

	assert.Equal(t, 4*time.Second, svc.executor.Verifier().ConnectTimeout)
	assert.Equal(t, 11, svc.executor.Verifier().Concurrency)
}
