package runtime

import (
	"os"
	"strconv"
	"strings"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/logger"
)

// ConfiguredLoggerConfig 把配置里的 logging 段翻成 logger.Config。
//
// 每个字段遵循同一条规则：配置写了用配置，没写回落对应的 LOG_* 环境变量，两者都
// 没有就留零值，由 logger.Init 用自己的一套默认值兜底。这样容器里不改配置文件也
// 能换输出位置（挂一个卷、设一个 LOG_FILE），而长期运行的部署仍然把说法写在配置里。
//
// 两个例外写在这里，因为它们不是疏漏：
//   - Compress 与 Async 没有环境变量。配置里 false 与"没写"无法区分（不像 Rotate
//     用了 *bool），给它们一个只能"打开"的环境变量会让显式写了 false 的部署被悄悄
//     覆盖，所以这两个开关只认配置。
//   - Environment 没有配置字段，只认 UNIMAP_ENV。
//
// 这里不做"文件能不能建出来"的检查：logger 建不出来时会退回标准输出，启动不能因为
// 一个日志路径不可写就失败。
func ConfiguredLoggerConfig(cfg *config.Config, appName, version string) logger.Config {
	out := logger.Config{
		AppName:     appName,
		Version:     version,
		Environment: strings.TrimSpace(os.Getenv("UNIMAP_ENV")),
	}
	if cfg == nil {
		out.Level = logger.Level(strings.ToLower(strings.TrimSpace(os.Getenv("LOG_LEVEL"))))
		return out
	}

	out.Level = logger.Level(strings.ToLower(firstNonEmpty(cfg.Logging.Level, os.Getenv("LOG_LEVEL"))))
	out.File = firstNonEmpty(cfg.Logging.File, os.Getenv("LOG_FILE"))
	out.Encoding = firstNonEmpty(cfg.Logging.Encoding, os.Getenv("LOG_ENCODING"))
	// Rotate 在配置里是 *bool：nil 表示"没写"，这才有环境变量的余地；显式写了
	// false 就是真的不轮转，不能被 LOG_ROTATE 覆盖。
	if cfg.Logging.Rotate != nil {
		out.Rotate = *cfg.Logging.Rotate
	} else if raw, ok := os.LookupEnv("LOG_ROTATE"); ok {
		out.Rotate = parseBool(raw)
	}
	out.MaxSize = firstPositive(cfg.Logging.MaxSizeMB, envInt("LOG_MAX_SIZE_MB"))
	out.MaxBackups = firstPositive(cfg.Logging.MaxBackups, envInt("LOG_MAX_BACKUPS"))
	out.MaxAge = firstPositive(cfg.Logging.MaxAgeDays, envInt("LOG_MAX_AGE_DAYS"))
	out.BufferSize = firstPositive(cfg.Logging.BufferSize, envInt("LOG_BUFFER_SIZE"))
	out.Compress = cfg.Logging.Compress
	out.Async = cfg.Logging.Async
	return out
}

// firstNonEmpty 返回第一个去空白后非空的字符串。环境变量与配置字段都允许写成
// 空白，那种情况和没写一样。
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// firstPositive 返回第一个大于 0 的数字。配置层用 0 表示"用默认值"，环境变量空或
// 无法解析时也是 0，两者因此可以直接串起来。
func firstPositive(values ...int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

// envInt 读一个环境变量里的整数，缺失或无法解析时返回 0。
func envInt(name string) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return 0
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	return value
}

// parseBool 按常见写法解析布尔量。无法识别时按 false：一个写错的开关不该把轮转
// 悄悄打开。
func parseBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
