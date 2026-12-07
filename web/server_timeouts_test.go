package web

import (
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
)

func TestServerTimeoutsFollowConfig(t *testing.T) {
	var cfg config.Config
	cfg.Web.Server.ReadHeaderTimeout = 3
	cfg.Web.Server.WriteTimeout = 900
	cfg.Web.Server.IdleTimeout = 45

	readHeader, write, idle := serverTimeouts(&cfg)
	if readHeader != 3*time.Second {
		t.Fatalf("read header timeout = %v, want 3s", readHeader)
	}
	if write != 900*time.Second {
		t.Fatalf("write timeout = %v, want 900s", write)
	}
	if idle != 45*time.Second {
		t.Fatalf("idle timeout = %v, want 45s", idle)
	}
}

func TestServerTimeoutsFallBackToDefaults(t *testing.T) {
	// 零值与缺失配置都必须回落内置默认：默认 WriteTimeout 不小于 aggressive
	// 模式的默认整轮预算，否则同步查询会在响应写完前被截断。
	for name, cfg := range map[string]*config.Config{
		"nil config":  nil,
		"zero values": {},
	} {
		readHeader, write, idle := serverTimeouts(cfg)
		if readHeader != 10*time.Second || write != 300*time.Second || idle != 120*time.Second {
			t.Fatalf("%s: got (%v, %v, %v), want (10s, 300s, 120s)", name, readHeader, write, idle)
		}
	}
}
