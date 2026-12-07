package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

// TestSystemKnobsLoadFromYAML 走一遍真文件加载，钉住 system.* 三个旋钮的 yaml
// 字段名与默认值。字段名写错的后果是配置面上有这一项、实际没人读。
func TestSystemKnobsLoadFromYAML(t *testing.T) {
	tests := []struct {
		name           string
		yaml           string
		wantConcurrent int
		wantRetries    int
		wantUserAgent  string
	}{
		{
			name:           "defaults fill the knobs nobody set",
			yaml:           "web:\n  port: 8449\n",
			wantConcurrent: DefaultMaxConcurrentEngineQueries,
			wantRetries:    0,
			wantUserAgent:  engine.DefaultUserAgent,
		},
		{
			name: "configured values win over the defaults",
			yaml: "system:\n  max_concurrent: 3\n  retry_attempts: 2\n  user_agent: unimap-lab/0.1\n" +
				"web:\n  port: 8449\n",
			wantConcurrent: 3,
			wantRetries:    2,
			wantUserAgent:  "unimap-lab/0.1",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tc.yaml), 0o600))

			mgr := NewManager(path)
			require.NoError(t, mgr.Load())
			cfg := mgr.GetConfig()
			require.NotNil(t, cfg)

			assert.Equal(t, tc.wantConcurrent, cfg.System.MaxConcurrent)
			assert.Equal(t, tc.wantRetries, cfg.System.RetryAttempts)
			assert.Equal(t, tc.wantUserAgent, cfg.System.UserAgent)
		})
	}
}

// TestSystemUserAgentResolvesEnv 让 user_agent 与 api_key 一样支持 $VAR：部署方
// 用环境变量区分"这次是谁在跑"是很自然的事。
func TestSystemUserAgentResolvesEnv(t *testing.T) {
	t.Setenv("UNIMAP_TEST_UA", "unimap-from-env/2.0")
	mgr := NewManager(filepath.Join(t.TempDir(), "config.yaml"))
	var cfg Config
	cfg.System.UserAgent = "$UNIMAP_TEST_UA"

	mgr.resolveEnv(&cfg)

	assert.Equal(t, "unimap-from-env/2.0", cfg.System.UserAgent)
}

// TestSystemKnobsRejectInvalidValues 守住启动时的拒绝：负数旋钮与控制字符 UA 在
// 加载配置时就该报错，而不是让运行期静默换成默认值。
func TestSystemKnobsRejectInvalidValues(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(cfg *Config)
		wantErr string
	}{
		{
			name:    "negative max_concurrent",
			mutate:  func(cfg *Config) { cfg.System.MaxConcurrent = -1 },
			wantErr: "system.max_concurrent must not be negative",
		},
		{
			name:    "negative retry_attempts",
			mutate:  func(cfg *Config) { cfg.System.RetryAttempts = -1 },
			wantErr: "system.retry_attempts must not be negative",
		},
		{
			name:    "user agent with a line break",
			mutate:  func(cfg *Config) { cfg.System.UserAgent = "unimap-v2\nX-Injected: 1" },
			wantErr: "system.user_agent must not contain control characters",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mgr := NewManager(filepath.Join(t.TempDir(), "config.yaml"))
			var cfg Config
			mgr.applyDefaults(&cfg)
			tc.mutate(&cfg)

			err := mgr.validate(&cfg)

			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}
