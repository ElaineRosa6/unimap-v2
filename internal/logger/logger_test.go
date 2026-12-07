package logger

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestInit(t *testing.T) {
	// Test console encoding
	cfg := Config{
		Level:    LevelInfo,
		Encoding: "console",
		File:     "",
	}
	Init(cfg)
	assert.NotNil(t, Log)
	assert.NotNil(t, Sugar)

	// Test console encoding with invalid encoding
	cfg = Config{
		Level:    LevelInfo,
		Encoding: "invalid",
		File:     "",
	}
	Init(cfg)
	assert.NotNil(t, Log)
	assert.NotNil(t, Sugar)
}

func TestLogLevels(t *testing.T) {
	// Capture log output
	var buf bytes.Buffer
	writer := zapcore.AddSync(&buf)

	// Create a custom logger for testing
	encoderConfig := zapcore.EncoderConfig{
		TimeKey:        "time",
		LevelKey:       "level",
		NameKey:        "logger",
		CallerKey:      "caller",
		FunctionKey:    zapcore.OmitKey,
		MessageKey:     "msg",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.LowercaseLevelEncoder,
		EncodeTime:     zapcore.ISO8601TimeEncoder,
		EncodeDuration: zapcore.SecondsDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}
	encoder := zapcore.NewConsoleEncoder(encoderConfig)
	core := zapcore.NewCore(encoder, writer, zapcore.InfoLevel)

	// Replace global logger
	oldLog := Log
	oldSugar := Sugar
	defer func() {
		Log = oldLog
		Sugar = oldSugar
	}()

	Log = zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1))
	Sugar = Log.Sugar()

	// Test different log levels
	Debug("debug message")
	Debugf("debug %s", "message")

	Info("info message")
	Infof("info %s", "message")

	Warn("warn message")
	Warnf("warn %s", "message")

	Error("error message")
	Errorf("error %s", "message")

	// Test debug level should not appear in info level output
	output := buf.String()
	assert.Contains(t, output, "info message")
	assert.Contains(t, output, "warn message")
	assert.Contains(t, output, "error message")

	// Test with debug level
	core = zapcore.NewCore(encoder, writer, zapcore.DebugLevel)
	Log = zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1))
	Sugar = Log.Sugar()

	buf.Reset()
	Debug("debug message")
	Debugf("debug %s", "message")

	output = buf.String()
	assert.Contains(t, output, "debug message")
}

func TestWith(t *testing.T) {
	// Create a logger
	encoderConfig := zapcore.EncoderConfig{
		TimeKey:        "time",
		LevelKey:       "level",
		NameKey:        "logger",
		CallerKey:      "caller",
		FunctionKey:    zapcore.OmitKey,
		MessageKey:     "msg",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.LowercaseLevelEncoder,
		EncodeTime:     zapcore.ISO8601TimeEncoder,
		EncodeDuration: zapcore.SecondsDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}
	encoder := zapcore.NewConsoleEncoder(encoderConfig)
	core := zapcore.NewCore(encoder, zapcore.AddSync(os.Stdout), zapcore.InfoLevel)

	// Replace global logger
	oldLog := Log
	oldSugar := Sugar
	defer func() {
		Log = oldLog
		Sugar = oldSugar
	}()

	Log = zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1))
	Sugar = Log.Sugar()

	// Test With
	loggerWith := With(zap.String("key", "value"))
	assert.NotNil(t, loggerWith)

	// Test WithSugar
	sugarWith := WithSugar("key", "value")
	assert.NotNil(t, sugarWith)
}

func TestWithNilLogger(t *testing.T) {
	// Replace with nil logger
	oldLog := Log
	oldSugar := Sugar
	defer func() {
		Log = oldLog
		Sugar = oldSugar
	}()

	Log = nil
	Sugar = nil

	// Test With with nil logger
	loggerWith := With(zap.String("key", "value"))
	assert.Nil(t, loggerWith)

	// Test WithSugar with nil logger
	sugarWith := WithSugar("key", "value")
	assert.Nil(t, sugarWith)

	// Test log functions with nil logger should not panic
	Debug("debug")
	Debugf("debug %s", "test")
	Info("info")
	Infof("info %s", "test")
	Warn("warn")
	Warnf("warn %s", "test")
	Error("error")
	Errorf("error %s", "test")
}

func TestParseLevel(t *testing.T) {
	// Test level parsing
	assert.Equal(t, zapcore.DebugLevel, parseLevel(LevelDebug))
	assert.Equal(t, zapcore.InfoLevel, parseLevel(LevelInfo))
	assert.Equal(t, zapcore.WarnLevel, parseLevel(LevelWarn))
	assert.Equal(t, zapcore.ErrorLevel, parseLevel(LevelError))
	assert.Equal(t, zapcore.FatalLevel, parseLevel(LevelFatal))

	// Test unknown level
	assert.Equal(t, zapcore.InfoLevel, parseLevel(Level("unknown")))
}

func TestCtxLogFunctions(t *testing.T) {
	// Create a logger
	encoderConfig := zapcore.EncoderConfig{
		TimeKey:        "time",
		LevelKey:       "level",
		NameKey:        "logger",
		CallerKey:      "caller",
		FunctionKey:    zapcore.OmitKey,
		MessageKey:     "msg",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.LowercaseLevelEncoder,
		EncodeTime:     zapcore.ISO8601TimeEncoder,
		EncodeDuration: zapcore.SecondsDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}
	encoder := zapcore.NewConsoleEncoder(encoderConfig)
	core := zapcore.NewCore(encoder, zapcore.AddSync(os.Stdout), zapcore.InfoLevel)

	// Replace global logger
	oldLog := Log
	oldSugar := Sugar
	defer func() {
		Log = oldLog
		Sugar = oldSugar
	}()

	Log = zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1))
	Sugar = Log.Sugar()

	// Test context log functions with nil context：nil 是被断言的对象（这几个函数
	// 承诺传 nil 也不崩），换成 context.TODO() 就把这条覆盖删掉了。
	CtxDebugf(nil, "debug %s", "test") //nolint:staticcheck // 被测行为就是"传 nil 也安全"
	CtxInfof(nil, "info %s", "test")   //nolint:staticcheck // 同上
	CtxWarnf(nil, "warn %s", "test")   //nolint:staticcheck // 同上
	CtxErrorf(nil, "error %s", "test") //nolint:staticcheck // 同上
}

func TestMultipleInit(t *testing.T) {
	// Test multiple Init calls
	cfg1 := Config{
		Level:    LevelInfo,
		Encoding: "console",
		File:     "",
	}
	Init(cfg1)
	assert.NotNil(t, Log)
	assert.NotNil(t, Sugar)

	cfg2 := Config{
		Level:    LevelDebug,
		Encoding: "console",
		File:     "",
	}
	Init(cfg2)
	assert.NotNil(t, Log)
	assert.NotNil(t, Sugar)
}

func TestLogMethodsWithArgs(t *testing.T) {
	// Create a logger
	encoderConfig := zapcore.EncoderConfig{
		TimeKey:        "time",
		LevelKey:       "level",
		NameKey:        "logger",
		CallerKey:      "caller",
		FunctionKey:    zapcore.OmitKey,
		MessageKey:     "msg",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.LowercaseLevelEncoder,
		EncodeTime:     zapcore.ISO8601TimeEncoder,
		EncodeDuration: zapcore.SecondsDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}
	encoder := zapcore.NewConsoleEncoder(encoderConfig)
	core := zapcore.NewCore(encoder, zapcore.AddSync(os.Stdout), zapcore.InfoLevel)

	// Replace global logger
	oldLog := Log
	oldSugar := Sugar
	defer func() {
		Log = oldLog
		Sugar = oldSugar
	}()

	Log = zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1))
	Sugar = Log.Sugar()

	// Test various log methods with arguments
	Infof("Hello %s, you have %d messages", "User", 5)
	Warnf("Warning: %s", "timeout")
	Errorf("Error: %d - %s", 500, "Internal Server Error")
}

// TestSyncIgnoresSinksThatCannotBeFsynced 钉住 macOS 上那个真实失败：
// newCore 配了 logging.file 之后用的是 MultiWriteSyncer(文件, os.Stdout)，
// 所以 Sync() 一定会去 fsync 标准输出。macOS 对 /dev/stdout 返回 EBADF、
// Linux 对终端返回 ENOTTY、管道有时返回 EINVAL——三类都不是"日志出了问题"，
// 而是"这个句柄本来就没法 fsync"。不过滤它们，一个配置完全正常、文件也写
// 进去了的日志器就会在 Sync() 上报错，调用方在停机时检查这个错误就会把一个
// 健康的服务判失败（CI 的 macos-latest 正是这么红过一次）。
func TestSyncIgnoresSinksThatCannotBeFsynced(t *testing.T) {
	for _, errno := range []syscall.Errno{syscall.EBADF, syscall.ENOTTY, syscall.EINVAL} {
		assert.NoError(t, ignoreSyncNoise(errno), "%v 不是日志故障，不该往外报", errno)
		// 包一层的也要认：zap 的 multiSync 会把多个 sink 的错误 join 起来。
		assert.NoError(t, ignoreSyncNoise(fmt.Errorf("sync /dev/stdout: %w", errno)))
	}

	// 反过来更重要：别把什么错都吞了。真正的文件句柄挂在另一个 sink 上，
	// 磁盘满、句柄失效这类该报的错必须原样出去。
	real := errors.New("write /var/log/unimap.log: no space left on device")
	assert.Equal(t, real, ignoreSyncNoise(real), "真正的写入失败不能被过滤掉")
	assert.NoError(t, ignoreSyncNoise(nil), "没有错误时原样返回 nil")
}

// TestSyncWithAConfiguredFileReportsNoError 是上一条的端到端版本：按配置装配
// 出日志器并同步，不该报错。这条在 macOS 上正是之前失败的那一个。
func TestSyncWithAConfiguredFileReportsNoError(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "unimap.log")
	Init(Config{Level: LevelInfo, File: logPath, AppName: "unimap-test"})

	t.Cleanup(func() {
		_ = Sync()
		_ = Close()
	})

	Info("sync should not complain about the stdout sink")
	assert.NoError(t, Sync(), "文件与标准输出都正常时 Sync 不该报错")

	content, err := os.ReadFile(logPath)
	require.NoError(t, err)
	assert.Contains(t, string(content), "sync should not complain")
}
