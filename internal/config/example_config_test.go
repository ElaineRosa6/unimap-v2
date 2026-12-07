package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestExampleConfigFofaFieldsAreNestedUnderEngine(t *testing.T) {
	path := filepath.Join("..", "..", "configs", "config.yaml.example")
	data, err := os.ReadFile(path)
	require.NoError(t, err)

	var cfg Config
	require.NoError(t, yaml.Unmarshal(data, &cfg))
	assert.Equal(t, "${FOFA_EMAIL}", cfg.Engines.Fofa.Email)
	assert.Equal(t, "https://fofa.info", cfg.Engines.Fofa.BaseURL)
	assert.Equal(t, 3, cfg.Engines.Fofa.QPS)
	assert.Equal(t, 30, cfg.Engines.Fofa.Timeout)
}

// 进程级的缓存、异步任务、凭据池，以及主动探测、可达性、日志三组参数，都要能在
// 样例里被直接表达。这里直接解 YAML 而不是走 Manager.Load：那条路会补默认值，
// "样例里写了这个键"和"默认值刚好是这个数"就分不开了。
func TestExampleConfigExpressesTheSystemAndProbeKnobs(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "configs", "config.yaml.example"))
	require.NoError(t, err)

	var cfg Config
	require.NoError(t, yaml.Unmarshal(data, &cfg))

	assert.Equal(t, 300, cfg.System.QueryCache.TTLSeconds)
	assert.Equal(t, 200, cfg.System.QueryCache.MaxEntries)
	assert.Equal(t, 200, cfg.System.AsyncQuery.MaxTasks)
	assert.Equal(t, 300, cfg.System.AsyncQuery.TimeoutSeconds)
	assert.Equal(t, 3, cfg.System.CredentialPool.MaxAttempts)
	assert.Equal(t, 3, cfg.System.PDToolsEnrichMaxTargets)

	assert.Equal(t, 5, cfg.Verifier.ConnectTimeoutSeconds)
	assert.Equal(t, 3, cfg.Verifier.ReadTimeoutSeconds)
	assert.Equal(t, 100, cfg.Verifier.Concurrency)
	assert.Equal(t, 10, cfg.Verifier.RateLimitMS)

	assert.Equal(t, 10, cfg.Reachability.TimeoutSeconds)
	assert.Equal(t, 8, cfg.Reachability.Concurrency)
	assert.Equal(t, 200, cfg.Reachability.MaxDomains)

	assert.Equal(t, "info", cfg.Logging.Level)
	assert.Equal(t, "console", cfg.Logging.Encoding)
	assert.Equal(t, 100, cfg.Logging.MaxSizeMB)
}

// TestExampleConfigExpressesTheSecondRoundOfKnobs 守住本轮补上的键真的出现在示例
// 配置里。用裸 yaml.Unmarshal 而不是 config.Load：那样字段的默认值会补上缺失的键，
// "示例里没写"就被掩盖了。
func TestExampleConfigExpressesTheSecondRoundOfKnobs(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "configs", "config.yaml.example"))
	require.NoError(t, err)

	var cfg Config
	require.NoError(t, yaml.Unmarshal(data, &cfg))

	// 引擎重试退避
	assert.Equal(t, 200, cfg.System.RetryWaitMS)
	assert.Equal(t, 2000, cfg.System.RetryMaxWaitMS)

	// ICP 退避天花板
	assert.Equal(t, 30000, cfg.ICP.MaxBackoffMS)

	// PDTools 安装探测超时
	assert.Equal(t, 5000, cfg.PDTools.DetectTimeoutMS)

	// crt.sh 单次查询超时
	assert.Equal(t, 30, cfg.Recon.ExternalSources.CrtSh.TimeoutSeconds)

	// 搜索线索单次回填上限
	assert.Equal(t, 1000, cfg.Evidence.MaxEntriesPerCall)
}
