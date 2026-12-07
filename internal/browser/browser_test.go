package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeRunner 记录命令行并回放固定输出，测试因此不依赖本机装没装浏览器。
type fakeRunner struct {
	calls int
	name  string
	args  []string
	// argsHistory 按调用顺序留下每次的命令行，用来断言"第一次带预算、第二次不带"。
	argsHistory [][]string
	stdout      []byte
	err         error
	// errs 按调用顺序返回失败，比 err 优先；用完后回落到 stdout。
	errs []error
}

func (r *fakeRunner) Run(_ context.Context, name string, args []string) ([]byte, error) {
	r.calls++
	r.name = name
	r.args = args
	r.argsHistory = append(r.argsHistory, args)
	if r.calls-1 < len(r.errs) {
		if err := r.errs[r.calls-1]; err != nil {
			return nil, err
		}
	}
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

// TestCaptureFallsBackWhenVirtualTimeStalls 复现实测场景：页面里挂着永不结束的
// 请求时，带 --virtual-time-budget 的抓取一直不返回；这时要退回不带预算的第二次
// 抓取，并标记 budget_skipped，而不是把"抓到了"报成"抓取失败"。
func TestCaptureFallsBackWhenVirtualTimeStalls(t *testing.T) {
	chrome := newTestChrome(t)
	profileDir := t.TempDir()
	runner := &fakeRunner{
		stdout: []byte("<html>渲染后的内容</html>"),
		errs:   []error{fmt.Errorf("浏览器在预算内没有返回：%w", context.DeadlineExceeded)},
	}
	capturer := NewCapturer(
		Config{Enabled: true, ChromePath: chrome, ProfileDir: profileDir, VirtualTimeBudget: 5 * time.Second},
		WithRunner(runner),
	)

	page, err := capturer.Capture(context.Background(), "https://aiqicha.baidu.com/company_detail_123")
	if err != nil {
		t.Fatalf("第一次卡住后应当退回无预算抓取并成功：%v", err)
	}
	if runner.calls != 2 {
		t.Fatalf("应当恰好尝试两次，实际 %d 次", runner.calls)
	}
	if !strings.Contains(strings.Join(runner.argsHistory[0], " "), "--virtual-time-budget=5000") {
		t.Fatalf("第一次应当带虚拟时间预算：%v", runner.argsHistory[0])
	}
	if strings.Contains(strings.Join(runner.argsHistory[1], " "), "--virtual-time-budget") {
		t.Fatalf("第二次不应当带虚拟时间预算：%v", runner.argsHistory[1])
	}
	if !page.BudgetSkipped || page.VirtualTime != 0 {
		t.Fatalf("退回抓取必须标记 budget_skipped 且不回显虚拟时间：%+v", page)
	}
	if !strings.Contains(page.HTML, "渲染后的内容") {
		t.Fatalf("DOM 没有被带回来：%q", page.HTML)
	}
}

// TestCaptureDoesNotRetryOccupiedProfile 说明哪些失败不该重试：实测退出码 21 是
// profile 目录被另一个浏览器实例占用，再跑一次还是同一个结果，所以只跑一次并把
// 这个码翻译成能照着做的说明。
func TestCaptureDoesNotRetryOccupiedProfile(t *testing.T) {
	runner := &fakeRunner{errs: []error{exitCodeError(t, 21)}}
	capturer := NewCapturer(
		Config{Enabled: true, ChromePath: newTestChrome(t), ProfileDir: t.TempDir()},
		WithRunner(runner),
	)

	_, err := capturer.Capture(context.Background(), "https://aiqicha.baidu.com/company_detail_123")
	if err == nil {
		t.Fatalf("profile 被占用时应当报错")
	}
	if runner.calls != 1 {
		t.Fatalf("这类失败重试也白搭，只该跑一次，实际 %d 次", runner.calls)
	}
	if !strings.Contains(err.Error(), "退出码 21") {
		t.Fatalf("错误信息应当把退出码 21 翻译成可执行的说明：%v", err)
	}
}

// exitCodeError 造一个带指定退出码的 *exec.ExitError，用真实进程而不是手搓
// os.ProcessState（后者没有公开构造方式）。
func exitCodeError(t *testing.T, code int) error {
	t.Helper()
	var command *exec.Cmd
	if runtime.GOOS == "windows" {
		command = exec.Command("cmd", "/c", "exit", strconv.Itoa(code))
	} else {
		command = exec.Command("sh", "-c", "exit "+strconv.Itoa(code))
	}
	err := command.Run()
	if err == nil {
		t.Fatalf("期望得到退出码 %d 的错误", code)
	}
	return err
}

// TestCaptureLeavesBudgetForTheFallback 说明两次尝试各自拿一份预算：带虚拟时间的那次
// 如果把整条链路的时间吃光，页面一卡住就再也不会发生第二次抓取。
func TestCaptureLeavesBudgetForTheFallback(t *testing.T) {
	runner := &deadlineRunner{}
	capturer := NewCapturer(
		Config{
			Enabled: true, ChromePath: newTestChrome(t), ProfileDir: t.TempDir(),
			VirtualTimeBudget: 2 * time.Second, Timeout: 30 * time.Second,
		},
		WithRunner(runner),
	)

	if _, err := capturer.Capture(context.Background(), "https://aiqicha.baidu.com/company_detail_123"); err != nil {
		t.Fatalf("第一次卡住后应当退回无预算抓取并成功：%v", err)
	}
	if len(runner.deadlines) != 2 {
		t.Fatalf("应当尝试两次，实际 %d 次", len(runner.deadlines))
	}
	if !runner.deadlines[1].After(runner.deadlines[0]) {
		t.Fatalf("第二次的预算必须比第一次宽：第一次 %s，第二次 %s", runner.deadlines[0], runner.deadlines[1])
	}
}

// deadlineRunner 记下每次调用拿到的截止时间：预算怎么切分只有这里看得出来。
type deadlineRunner struct{ deadlines []time.Time }

func (r *deadlineRunner) Run(ctx context.Context, _ string, _ []string) ([]byte, error) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return nil, errors.New("假执行器需要带截止时间的上下文")
	}
	r.deadlines = append(r.deadlines, deadline)
	if len(r.deadlines) == 1 {
		return nil, fmt.Errorf("浏览器在预算内没有返回：%w", context.DeadlineExceeded)
	}
	return []byte("<html>渲染后的内容</html>"), nil
}
