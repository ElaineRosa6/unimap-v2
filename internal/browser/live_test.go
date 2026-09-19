//go:build integration

package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestLiveChromeCapturesRenderedDOM 用本机真实的 Chrome 抓一个本地页面：页面内容
// 由 800ms 后的定时器写入，只有真的跑完 JS 才可能出现。本机没装浏览器（多数 CI）
// 就跳过——跳过是"没验"，不是"通过"。
func TestLiveChromeCapturesRenderedDOM(t *testing.T) {
	if _, err := resolveChromePath(""); err != nil {
		t.Skipf("本机没有可用浏览器：%v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = writer.Write([]byte(`<!doctype html><html><head><title>延迟渲染</title></head><body>` +
			`<div id="app">加载中</div><script>` +
			`setTimeout(function(){document.getElementById("app").innerHTML=` +
			`'<table id="equity"><tr><td class="name">某某科技有限公司</td><td class="ratio">51%</td></tr></table>';},800);` +
			`</script></body></html>`))
	}))
	defer server.Close()

	capturer := NewCapturer(Config{
		Enabled:           true,
		ProfileDir:        t.TempDir(),
		VirtualTimeBudget: 5 * time.Second,
	})
	page, err := capturer.Capture(context.Background(), server.URL)
	if err != nil {
		t.Fatalf("真实抓取失败：%v", err)
	}
	if !strings.Contains(page.HTML, `id="equity"`) || !strings.Contains(page.HTML, "某某科技有限公司") {
		t.Fatalf("没有抓到 JS 渲染后的 DOM：%s", page.HTML)
	}
	if page.DurationMS <= 0 || page.Bytes == 0 {
		t.Fatalf("耗时与字节数应当有值：%+v", page)
	}
}
