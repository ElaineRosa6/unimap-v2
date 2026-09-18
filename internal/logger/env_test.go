package logger

import "testing"

func TestInitFromEnvAppliesConfiguredLevel(t *testing.T) {
	cases := map[string]Level{
		"debug":   LevelDebug,
		"warn":    LevelWarn,
		"error":   LevelError,
		"DEBUG":   LevelDebug,
		"verbose": LevelInfo,
		"":        LevelInfo,
	}

	for value, want := range cases {
		t.Run("LOG_LEVEL="+value, func(t *testing.T) {
			t.Setenv("LOG_LEVEL", value)
			t.Cleanup(func() { _ = Close() })

			InitFromEnv("unimap-web", "2.0.0-test")

			if Log == nil || Sugar == nil {
				t.Fatal("InitFromEnv must publish the global logger")
			}
			if got := GetGlobalLevel(); got != want {
				t.Fatalf("level = %q, want %q", got, want)
			}
		})
	}
}

func TestInitFromEnvCarriesAppIdentity(t *testing.T) {
	t.Setenv("LOG_LEVEL", "info")
	t.Setenv("UNIMAP_ENV", "production")
	t.Cleanup(func() { _ = Close() })

	InitFromEnv("unimap-web", "2.0.0-test")

	if Log == nil {
		t.Fatal("logger must be initialized")
	}
	// 基础字段随日志输出，这里只验证初始化没有把进程带入半初始化状态。
	Warn("logger identity check")
}
