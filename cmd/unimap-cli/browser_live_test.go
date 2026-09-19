//go:build integration

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/browser"
)

// TestRunBrowserCaptureWritesRenderedDOM 走完整的 CLI 路径：读配置、拼命令行、
// 起真实浏览器、把 DOM 写进文件。本机没装浏览器就跳过——跳过是"没验"。
func TestRunBrowserCaptureWritesRenderedDOM(t *testing.T) {
	profileDir := t.TempDir()
	if status := browser.NewCapturer(browser.Config{Enabled: true, ProfileDir: profileDir}).Status(); !status.Available {
		t.Skipf("本机没有可用浏览器：%s", status.Reason)
	}

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = writer.Write([]byte(`<!doctype html><html><head><title>本地验收页</title></head><body>` +
			`<div id="app">加载中</div><script>` +
			`setTimeout(function(){document.getElementById("app").innerHTML=` +
			`'<table id="equity"><tr><td class="name">某某科技有限公司</td><td class="ratio">51%</td></tr></table>';},900);` +
			`</script></body></html>`))
	}))
	defer server.Close()

	// 自写一份最小配置，而不是往随仓库发布的配置上追加：发布配置里已经有
	// browser 段，追加会变成重复键。
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	body := "browser:\n  enabled: true\n  profile_dir: \"" + strings.ReplaceAll(profileDir, `\`, `/`) + "\"\n  virtual_time_budget_ms: 5000\n"
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatalf("写入测试配置失败：%v", err)
	}

	out := filepath.Join(t.TempDir(), "page.html")
	runBrowser([]string{"capture", "-c", configPath, "--url", server.URL, "--out", out})

	captured, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("CLI 没有写出文件：%v", err)
	}
	if !strings.Contains(string(captured), `id="equity"`) || !strings.Contains(string(captured), "某某科技有限公司") {
		t.Fatalf("写出的不是渲染后的 DOM：%s", string(captured))
	}
}
