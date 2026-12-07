package runtime_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/logger"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
)

// TestConfiguredLoggerConfigPrefersConfigOverEnv：配置写了就用配置，环境变量只在
// 配置没写时兜底。少这条规则，容器里设了 LOG_FILE 会盖掉部署在配置里写死的路径。
func TestConfiguredLoggerConfigPrefersConfigOverEnv(t *testing.T) {
	t.Setenv("LOG_LEVEL", "warn")
	t.Setenv("LOG_FILE", filepath.Join(t.TempDir(), "from-env.log"))
	t.Setenv("LOG_ENCODING", "console")
	t.Setenv("LOG_MAX_SIZE_MB", "7")

	cfg := &config.Config{}
	cfg.Logging.Level = "debug"
	cfg.Logging.File = "logs/from-config.log"
	cfg.Logging.Encoding = "json"
	cfg.Logging.MaxSizeMB = 12
	cfg.Logging.MaxBackups = 3
	cfg.Logging.MaxAgeDays = 9
	cfg.Logging.BufferSize = 2048
	cfg.Logging.Compress = true
	cfg.Logging.Async = true

	out := skillruntime.ConfiguredLoggerConfig(cfg, "unimap-web", "test")
	assert.Equal(t, logger.Level("debug"), out.Level)
	assert.Equal(t, "logs/from-config.log", out.File)
	assert.Equal(t, "json", out.Encoding)
	assert.Equal(t, 12, out.MaxSize)
	assert.Equal(t, 3, out.MaxBackups)
	assert.Equal(t, 9, out.MaxAge)
	assert.Equal(t, 2048, out.BufferSize)
	assert.True(t, out.Compress)
	assert.True(t, out.Async)
	assert.Equal(t, "unimap-web", out.AppName)
	assert.Equal(t, "test", out.Version)
}

// TestConfiguredLoggerConfigFallsBackToEnv：每个字段都能只靠环境变量驱动，容器里
// 因此不必为了改一个日志路径去挂一份配置文件。
func TestConfiguredLoggerConfigFallsBackToEnv(t *testing.T) {
	want := filepath.Join(t.TempDir(), "from-env.log")
	t.Setenv("LOG_LEVEL", "WARN")
	t.Setenv("LOG_FILE", want)
	t.Setenv("LOG_ENCODING", "json")
	t.Setenv("LOG_MAX_SIZE_MB", "5")
	t.Setenv("LOG_MAX_BACKUPS", "4")
	t.Setenv("LOG_MAX_AGE_DAYS", "6")
	t.Setenv("LOG_BUFFER_SIZE", "512")
	t.Setenv("UNIMAP_ENV", "production")

	out := skillruntime.ConfiguredLoggerConfig(&config.Config{}, "unimap-web", "test")
	assert.Equal(t, logger.Level("warn"), out.Level, "级别统一按小写归一")
	assert.Equal(t, want, out.File)
	assert.Equal(t, "json", out.Encoding)
	assert.Equal(t, 5, out.MaxSize)
	assert.Equal(t, 4, out.MaxBackups)
	assert.Equal(t, 6, out.MaxAge)
	assert.Equal(t, 512, out.BufferSize)
	assert.Equal(t, "production", out.Environment)
}

// TestConfiguredLoggerConfigRotateOnlyFromEnvWhenUnset：Rotate 用 *bool 区分"没写"
// 与"写了 false"。没写时才看 LOG_ROTATE；显式写了 false 就不该被环境变量翻过来。
func TestConfiguredLoggerConfigRotateOnlyFromEnvWhenUnset(t *testing.T) {
	t.Setenv("LOG_ROTATE", "true")
	assert.True(t, skillruntime.ConfiguredLoggerConfig(&config.Config{}, "a", "b").Rotate,
		"没写 rotate 时环境变量说了算")

	off := false
	cfg := &config.Config{}
	cfg.Logging.Rotate = &off
	assert.False(t, skillruntime.ConfiguredLoggerConfig(cfg, "a", "b").Rotate,
		"显式写了 false 就是真的不轮转")
}

// TestConfiguredLoggerConfigKeepsCompressAndAsyncConfigOnly：这两个布尔量在配置里
// false 与"没写"分不清，所以不给环境变量——否则显式写了 false 会被悄悄覆盖。
func TestConfiguredLoggerConfigKeepsCompressAndAsyncConfigOnly(t *testing.T) {
	t.Setenv("LOG_COMPRESS", "true")
	t.Setenv("LOG_ASYNC", "true")

	out := skillruntime.ConfiguredLoggerConfig(&config.Config{}, "a", "b")
	assert.False(t, out.Compress, "compress 只认配置")
	assert.False(t, out.Async, "async 只认配置")

	cfg := &config.Config{}
	cfg.Logging.Compress = true
	cfg.Logging.Async = true
	out = skillruntime.ConfiguredLoggerConfig(cfg, "a", "b")
	assert.True(t, out.Compress)
	assert.True(t, out.Async)
}

// TestConfiguredLoggerConfigWithoutConfig：连配置对象都没有时（极少见，但 InitFromEnv
// 那条路就是）只按环境变量取级别，其余留零值由 logger 自己兜底。
func TestConfiguredLoggerConfigWithoutConfig(t *testing.T) {
	t.Setenv("LOG_LEVEL", "debug")
	out := skillruntime.ConfiguredLoggerConfig(nil, "unimap-web", "test")
	assert.Equal(t, logger.Level("debug"), out.Level)
	assert.Empty(t, out.File)
	assert.Zero(t, out.MaxSize)
}

// TestConfiguredLoggerConfigReachesTheLogFile 端到端证明配置真的管到了输出：按
// logging 段装配出来的 logger 必须把内容写进配置给的那个文件。少了这一步，整段
// 配置只是"看起来能配"。
func TestConfiguredLoggerConfigReachesTheLogFile(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "nested", "unimap.log")
	cfg := &config.Config{}
	cfg.Logging.File = logPath
	cfg.Logging.Level = "info"

	logger.Init(skillruntime.ConfiguredLoggerConfig(cfg, "unimap-web", "test"))
	t.Cleanup(func() {
		_ = logger.Sync()
		_ = logger.Close()
	})

	logger.Info("logging wired through config")
	require.NoError(t, logger.Sync())

	content, err := os.ReadFile(logPath)
	require.NoError(t, err, "配置给的文件必须被写进去")
	assert.Contains(t, string(content), "logging wired through config")
	assert.Contains(t, string(content), "unimap-web", "应用身份要带进去")
}
