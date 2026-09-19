package browser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeRunner 记录命令行并回放固定输出，测试因此不依赖本机装没装浏览器。
type fakeRunner struct {
	calls  int
	name   string
	args   []string
	stdout []byte
	err    error
}

func (r *fakeRunner) Run(_ context.Context, name string, args []string) ([]byte, error) {
	r.calls++
	r.name = name
	r.args = args
	if r.err != nil {
		return nil, r.err
	}
	return r.stdout, nil
}

// newTestChrome 造一个"看起来存在"的浏览器可执行文件，绕开真实安装检测。
func newTestChrome(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "chrome")
	if err := os.WriteFile(path, []byte("stub"), 0o600); err != nil {
		t.Fatalf("写入测试用浏览器路径失败：%v", err)
	}
	return path
}

func TestStatusExplainsWhyCaptureIsUnavailable(t *testing.T) {
	chrome := newTestChrome(t)
	profileDir := t.TempDir()

	cases := []struct {
		name       string
		config     Config
		wantOK     bool
		wantReason string
	}{
		{
			name:       "没打开开关",
			config:     Config{ChromePath: chrome, ProfileDir: profileDir},
			wantReason: "browser.enabled",
		},
		{
			name:       "没有 profile 目录",
			config:     Config{Enabled: true, ChromePath: chrome},
			wantReason: "browser.profile_dir is empty",
		},
		{
			name:       "profile 目录不存在",
			config:     Config{Enabled: true, ChromePath: chrome, ProfileDir: filepath.Join(t.TempDir(), "missing")},
			wantReason: "先用它启动一次浏览器并登录目标站点",
		},
		{
			name:       "浏览器路径不可用",
			config:     Config{Enabled: true, ChromePath: filepath.Join(t.TempDir(), "nope"), ProfileDir: profileDir},
			wantReason: "browser.chrome_path",
		},
		{
			name:   "配置齐全",
			config: Config{Enabled: true, ChromePath: chrome, ProfileDir: profileDir},
			wantOK: true,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			status := NewCapturer(testCase.config).Status()
			if status.Available != testCase.wantOK {
				t.Fatalf("可用性不符：拿到 %v（原因 %q）", status.Available, status.Reason)
			}
			if testCase.wantOK {
				if status.Reason != "" {
					t.Fatalf("可用时不该有原因，实际 %q", status.Reason)
				}
				return
			}
			if status.Reason == "" {
				t.Fatalf("不可用时必须说明原因")
			}
			if !strings.Contains(status.Reason, testCase.wantReason) {
				t.Fatalf("原因不符：拿到 %q，期望包含 %q", status.Reason, testCase.wantReason)
			}
		})
	}
}

// 没有登录态就抓取，等于发一次不带 Cookie 的请求。这是明令禁止的，所以必须在
// 起浏览器之前就拒绝——用 fakeRunner 的调用次数锁住这条行为。
func TestCaptureRefusesWithoutProfileDirAndNeverStartsBrowser(t *testing.T) {
	runner := &fakeRunner{stdout: []byte("<html></html>")}
	capturer := NewCapturer(
		Config{Enabled: true, ChromePath: newTestChrome(t)},
		WithRunner(runner),
	)

	_, err := capturer.Capture(context.Background(), "https://example.com")
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("期望 ErrNotConfigured，实际 %v", err)
	}
	if runner.calls != 0 {
		t.Fatalf("拒绝时不该启动浏览器，实际启动 %d 次", runner.calls)
	}
}

func TestCaptureBuildsExpectedCommand(t *testing.T) {
	runner := &fakeRunner{stdout: []byte("<html><body>渲染后的内容</body></html>")}
	chrome := newTestChrome(t)
	profileDir := t.TempDir()
	capturer := NewCapturer(
		Config{
			Enabled:           true,
			ChromePath:        chrome,
			ProfileDir:        profileDir,
			VirtualTimeBudget: 5 * time.Second,
		},
		WithRunner(runner),
	)

	page, err := capturer.Capture(context.Background(), "https://aiqicha.baidu.com/company_detail_123")
	if err != nil {
		t.Fatalf("抓取应当成功：%v", err)
	}
	if runner.name != chrome {
		t.Fatalf("启动的可执行文件不符：拿到 %q，期望 %q", runner.name, chrome)
	}
	joined := strings.Join(runner.args, " ")
	for _, want := range []string{
		"--headless=new",
		"--dump-dom",
		"--user-data-dir=" + profileDir,
		"--virtual-time-budget=5000",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("命令行缺少 %q：%v", want, runner.args)
		}
	}
	if runner.args[len(runner.args)-1] != "https://aiqicha.baidu.com/company_detail_123" {
		t.Fatalf("URL 必须是最后一个参数：%v", runner.args)
	}
	if page.URL != "https://aiqicha.baidu.com/company_detail_123" || page.Bytes != len(page.HTML) {
		t.Fatalf("返回的页面信息不符：%+v", page)
	}
	if page.ProfileDir != profileDir || page.ChromePath != chrome {
		t.Fatalf("返回的证据字段不符：%+v", page)
	}
	if !strings.Contains(page.HTML, "渲染后的内容") {
		t.Fatalf("DOM 没有被带回来：%q", page.HTML)
	}
}

func TestCaptureRejectsNonHTTPTarget(t *testing.T) {
	runner := &fakeRunner{stdout: []byte("<html></html>")}
	capturer := NewCapturer(
		Config{Enabled: true, ChromePath: newTestChrome(t), ProfileDir: t.TempDir()},
		WithRunner(runner),
	)

	for _, target := range []string{"file:///C:/secret.html", "chrome://settings", "aiqicha.baidu.com"} {
		if _, err := capturer.Capture(context.Background(), target); err == nil {
			t.Fatalf("目标 %q 应当被拒绝", target)
		}
	}
	if runner.calls != 0 {
		t.Fatalf("目标不合法时不该启动浏览器，实际启动 %d 次", runner.calls)
	}
}

func TestCaptureSurfacesBrowserFailures(t *testing.T) {
	cases := []struct {
		name       string
		runner     *fakeRunner
		wantSubstr string
	}{
		{
			name:       "执行失败带原始原因",
			runner:     &fakeRunner{err: errors.New("浏览器执行失败：Failed to move to new namespace")},
			wantSubstr: "Failed to move to new namespace",
		},
		{
			name:       "没有输出",
			runner:     &fakeRunner{stdout: []byte("   \n")},
			wantSubstr: "没有输出任何 DOM",
		},
		{
			name:       "输出超过上限",
			runner:     &fakeRunner{stdout: []byte(strings.Repeat("a", 64))},
			wantSubstr: "超过上限",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			config := Config{Enabled: true, ChromePath: newTestChrome(t), ProfileDir: t.TempDir()}
			if testCase.name == "输出超过上限" {
				config.MaxOutputBytes = 16
			}
			_, err := NewCapturer(config, WithRunner(testCase.runner)).Capture(context.Background(), "https://example.com")
			if err == nil {
				t.Fatalf("期望报错")
			}
			if !strings.Contains(err.Error(), testCase.wantSubstr) {
				t.Fatalf("错误信息不符：拿到 %q，期望包含 %q", err.Error(), testCase.wantSubstr)
			}
		})
	}
}

func TestResolveChromePathUsesConfiguredPathOnly(t *testing.T) {
	configured := newTestChrome(t)
	if path, err := resolveChromePath(configured); err != nil || path != configured {
		t.Fatalf("应当直接采用配置路径：拿到 %q，%v", path, err)
	}
	if _, err := resolveChromePath(filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Fatalf("配置了不存在的路径应当报错，而不是悄悄换成别的浏览器")
	}
}
