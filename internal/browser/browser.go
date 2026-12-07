// Package browser 用本机已安装的 Chrome/Edge 抓取"渲染完成后"的页面 DOM。
//
// 为什么不是自己发 HTTP：爱企查这类站点的数据在登录态之后，而且由前端异步渲染。
// 本包把这件事交给浏览器本身——`--user-data-dir` 指向一个已经登录过的用户数据目录，
// Cookie 留在浏览器里、由浏览器带着它发请求；v2 既不接收也不写任何 Cookie 明文，
// 也不发"不带 Cookie 的请求"。因此没有配置 profile_dir 时本包拒绝抓取：新建一个
// 空 profile 去请求目标站点，正是被明令禁止的那件事。
//
// 为什么不是 CDP：CDP 必须走 WebSocket（要么新增依赖，要么额外开调试端口）。而
// `--headless=new --dump-dom --virtual-time-budget` 已经能打印出异步渲染后的 DOM
// （本机实测：1.5 秒后才注入的表格，在 4 秒虚拟时间预算内被完整抓到），足够支撑
// "抓一页、解析一页"的用法。代价是不能点击、不能滚动、不能等待某个元素出现；
// 需要交互才会出数据的页面本包抓不到——这是能力边界，不是待修的缺陷。
package browser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	// DefaultVirtualTimeBudget 是 Chrome 在 dump DOM 前推进的虚拟时间。页面上的
	// 定时器与网络回调会在这段虚拟时间里跑完，所以异步渲染的内容有机会出现在
	// 输出里；调大它可以等更慢的页面，代价是每次抓取更久。
	DefaultVirtualTimeBudget = 8 * time.Second
	// DefaultTimeout 是一次抓取（含浏览器启动）的总预算。
	DefaultTimeout = 60 * time.Second
	// DefaultMaxOutputBytes 限制抓回来的 DOM 大小，超过就报错而不是悄悄截断，
	// 截断的 HTML 解析出来的结果是错的。
	DefaultMaxOutputBytes = 32 << 20
	// virtualAttemptSlack 是"带虚拟时间"那次抓取在虚拟时间预算之外额外给的时间：
	// 浏览器启动、退出和把 DOM 写出来都要花真实时间。
	virtualAttemptSlack = 20 * time.Second
)

// ErrNotConfigured 表示抓取能力没有配好。调用方据此返回 503，而不是把
// "没配"说成"抓取失败"。
var ErrNotConfigured = errors.New("browser capture is not configured: set browser.enabled=true and browser.profile_dir to a Chrome user data directory you have logged in with")

// Config 是抓取所需的全部外部信息。
type Config struct {
	// Enabled 关闭时一切抓取都拒绝执行。
	Enabled bool
	// ChromePath 留空时按平台默认路径查找 Chrome，再退到 PATH 里的 chromium/edge。
	ChromePath string
	// ProfileDir 是登录态所在的 Chrome 用户数据目录。它必须是一个已存在的目录：
	// 只有浏览器持有 Cookie 才谈得上"带 Cookie 的请求"，空的 profile 等于无凭据
	// 请求，本包不干这件事。
	ProfileDir string
	// VirtualTimeBudget 为 0 时用 DefaultVirtualTimeBudget。
	VirtualTimeBudget time.Duration
	// Timeout 为 0 时用 DefaultTimeout。
	Timeout time.Duration
	// MaxOutputBytes 为 0 时用 DefaultMaxOutputBytes。
	MaxOutputBytes int64
}

// Page 是一次抓取的结果。只有事实：命令行、耗时、字节数和 DOM 本身；标题之类
// 需要解析才知道的东西留给调用方，免得两处各解析一份。
type Page struct {
	URL         string `json:"url"`
	Bytes       int    `json:"bytes"`
	DurationMS  int64  `json:"duration_ms"`
	HTML        string `json:"-"`
	ChromePath  string `json:"chrome_path"`
	ProfileDir  string `json:"profile_dir"`
	VirtualTime int64  `json:"virtual_time_budget_ms"`
	// BudgetSkipped 为 true 表示这次没等虚拟时间，直接抓 load 之后的 DOM。
	// 页面里挂着长连接时（实测爱企查公司详情页）带预算的第一次永不返回，这一趟
	// 是正常结果的来源，不是降级失败：DOM 里已经有服务端渲染出来的内容。
	BudgetSkipped bool `json:"budget_skipped,omitempty"`
}

// Status 说明当前能不能抓、用的是什么。
type Status struct {
	Available  bool   `json:"available"`
	ChromePath string `json:"chrome_path,omitempty"`
	ProfileDir string `json:"profile_dir,omitempty"`
	// Reason 在 Available 为 false 时说明原因；为 true 时是空串。
	Reason string `json:"reason,omitempty"`
}

// Runner 跑一次外部进程并返回标准输出。抽成接口是为了让测试不真的拉起浏览器。
type Runner interface {
	Run(ctx context.Context, name string, args []string) ([]byte, error)
}

// Option 覆盖 Capturer 的默认行为。
type Option func(*Capturer)

// WithRunner 替换进程执行器。
func WithRunner(runner Runner) Option {
	return func(c *Capturer) {
		if runner != nil {
			c.runner = runner
		}
	}
}

// Capturer 抓取渲染后的 DOM。它是并发安全的：每次抓取各自起一个进程，不共享
// 可变状态。
type Capturer struct {
	config Config
	runner Runner
}

// NewCapturer 建一个抓取器。配置问题不在这里报错——它们由 Status 说明，
// Capture 再据此拒绝执行，这样启动流程不会因为一个可选能力没配好就失败。
func NewCapturer(config Config, opts ...Option) *Capturer {
	if config.VirtualTimeBudget <= 0 {
		config.VirtualTimeBudget = DefaultVirtualTimeBudget
	}
	if config.Timeout <= 0 {
		config.Timeout = DefaultTimeout
	}
	if config.MaxOutputBytes <= 0 {
		config.MaxOutputBytes = DefaultMaxOutputBytes
	}
	capturer := &Capturer{config: config, runner: execRunner{maxStdoutBytes: config.MaxOutputBytes + 1}}
	for _, opt := range opts {
		opt(capturer)
	}
	return capturer
}

// Status 报告可用性。它不启动浏览器，也不碰网络，可以随时调用。
func (c *Capturer) Status() Status {
	if !c.config.Enabled {
		return Status{Reason: "browser capture is disabled: set browser.enabled=true"}
	}
	chromePath, err := resolveChromePath(c.config.ChromePath)
	if err != nil {
		return Status{Reason: err.Error()}
	}
	if err := checkProfileDir(c.config.ProfileDir); err != nil {
		// 把配置里那个目录也回显出来：拒绝时最需要看清的就是"用错了哪个目录"。
		return Status{ChromePath: chromePath, ProfileDir: c.config.ProfileDir, Reason: err.Error()}
	}
	return Status{Available: true, ChromePath: chromePath, ProfileDir: c.config.ProfileDir}
}

// Capture 抓取一个 http/https 页面的渲染后 DOM。
func (c *Capturer) Capture(ctx context.Context, target string) (Page, error) {
	status := c.Status()
	if !status.Available {
		return Page{}, fmt.Errorf("%w（%s）", ErrNotConfigured, status.Reason)
	}

	parsed, err := url.Parse(strings.TrimSpace(target))
	if err != nil {
		return Page{}, fmt.Errorf("目标 %q 不是合法 URL：%w", target, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return Page{}, fmt.Errorf("目标 %q 的协议是 %q：只抓 http/https", target, parsed.Scheme)
	}
	if parsed.Host == "" {
		return Page{}, fmt.Errorf("目标 %q 没有主机名", target)
	}

	// 总预算之外再留一点给浏览器退出，否则超时后连错误信息都拿不到。
	// 两次尝试各自拿一份完整预算：先带虚拟时间（等异步渲染），再不带走一遍兜底。
	// 页面里挂着一个永不结束的请求时，虚拟时间会停在原地等它——实测爱企查的公司
	// 详情页就是这样，带预算的那次永远不返回（预算跑完只换来一个超时）。不带预算的
	// 抓取在 load 之后就输出 DOM，服务端已经渲染出来的内容照样在里面，所以第一次
	// 卡住时退回第二次，而不是把"页面里有长连接"报成"抓取失败"。
	var lastErr error
	for _, useVirtualTime := range []bool{true, false} {
		// 第一次（带虚拟时间）单独设预算：页面挂着长连接时它跑满预算也不会返回，
		// 若和第二次共用整条链路的时间，退回的那次就永远没机会跑。
		budget := c.config.Timeout
		if useVirtualTime {
			budget = virtualAttemptBudget(c.config.VirtualTimeBudget, c.config.Timeout)
		}
		runCtx, cancel := context.WithTimeout(ctx, budget)
		started := time.Now()
		stdout, runErr := c.runner.Run(runCtx, status.ChromePath, c.args(target, useVirtualTime))
		duration := time.Since(started)
		cancel()

		if runErr != nil {
			lastErr = describeBrowserFailure(runErr)
			// 只在"带虚拟时间卡住"时退回，而且调用方自己的预算已经用光时不再试：
			// 那时第二次也只会立刻超时。
			if useVirtualTime && isBudgetStall(runErr) && ctx.Err() == nil {
				continue
			}
			return Page{}, lastErr
		}
		if len(bytes.TrimSpace(stdout)) == 0 {
			return Page{}, errors.New("浏览器没有输出任何 DOM：检查那个 profile 目录是否真的登录过目标站点")
		}
		if int64(len(stdout)) > c.config.MaxOutputBytes {
			return Page{}, fmt.Errorf("DOM 有 %d 字节，超过上限 %d：调大 browser.max_output_bytes 或换一个页面", len(stdout), c.config.MaxOutputBytes)
		}

		page := Page{
			URL:        target,
			Bytes:      len(stdout),
			DurationMS: duration.Milliseconds(),
			HTML:       string(stdout),
			ChromePath: status.ChromePath,
			ProfileDir: status.ProfileDir,
		}
		if useVirtualTime {
			page.VirtualTime = c.config.VirtualTimeBudget.Milliseconds()
		} else {
			page.BudgetSkipped = true
		}
		return page, nil
	}
	return Page{}, lastErr
}

// args 拼出抓取用的命令行。顺序固定，便于日志与测试比对。
// useVirtualTime 为 false 时不带 --virtual-time-budget：这是页面卡住之后的兜底路线。
func (c *Capturer) args(target string, useVirtualTime bool) []string {
	args := []string{
		"--headless=new",
		"--disable-gpu",
		"--no-first-run",
		"--no-default-browser-check",
		"--user-data-dir=" + c.config.ProfileDir,
	}
	if useVirtualTime {
		args = append(args, fmt.Sprintf("--virtual-time-budget=%d", c.config.VirtualTimeBudget.Milliseconds()))
	}
	return append(args, "--dump-dom", target)
}

// isBudgetStall 判断这次失败是不是"带虚拟时间那次卡住了"：只有这一种失败值得
// 退回不带预算的抓取，其它失败（参数错、profile 被占用、浏览器缺失）重试也白搭。
func isBudgetStall(err error) bool {
	return errors.Is(err, context.DeadlineExceeded)
}

// virtualAttemptBudget 给带虚拟时间的那次抓取算预算：虚拟时间预算加上浏览器启停的
// 余量，但不超过整条链路的总预算。
func virtualAttemptBudget(virtualTime, total time.Duration) time.Duration {
	if budget := virtualTime + virtualAttemptSlack; budget < total {
		return budget
	}
	return total
}

// describeBrowserFailure 把浏览器进程的退出码翻译成能照着做的说明。退出码 21
// 的说明来自实测：同一个 profile 目录被另一个浏览器实例占用时，抓取就是这个码。
func describeBrowserFailure(err error) error {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 21 {
		return err
	}
	return fmt.Errorf("%w（退出码 21：浏览器拿不到 browser.profile_dir 的独占使用权。实测同一目录正被另一个浏览器实例使用时就是这个码——先关掉那个浏览器，或把 profile 目录复制一份再指向副本）", err)
}

// checkProfileDir 要求 profile 目录存在。它不存在时 Chrome 会新建一个空 profile，
// 那等于用无凭据的会话去请求目标站点——被明令禁止，所以直接拒绝并说清怎么办。
func checkProfileDir(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("browser.profile_dir is empty: point it at a Chrome user data directory you have logged in with, or leave browser.enabled=false")
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("browser.profile_dir %q 不可用（%v）：先用它启动一次浏览器并登录目标站点，再抓取", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("browser.profile_dir %q 不是目录", dir)
	}
	return nil
}

// resolveChromePath 找到可用的浏览器可执行文件。
func resolveChromePath(configured string) (string, error) {
	if configured != "" {
		if info, err := os.Stat(configured); err != nil || info.IsDir() {
			return "", fmt.Errorf("browser.chrome_path %q 不可用：指向 Chrome/Edge 的可执行文件", configured)
		}
		return configured, nil
	}
	for _, candidate := range defaultChromePaths() {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "chrome"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", errors.New("没有找到可用浏览器：在配置里写明 browser.chrome_path")
}

// defaultChromePaths 按平台给出候选路径。找不到时调用方还会查 PATH。
func defaultChromePaths() []string {
	switch runtime.GOOS {
	case "windows":
		roots := []string{
			os.Getenv("ProgramFiles"),
			os.Getenv("ProgramFiles(x86)"),
			os.Getenv("LOCALAPPDATA"),
		}
		relatives := []string{
			filepath.Join("Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join("Microsoft", "Edge", "Application", "msedge.exe"),
		}
		paths := make([]string, 0, len(roots)*len(relatives))
		for _, root := range roots {
			if root == "" {
				continue
			}
			for _, relative := range relatives {
				paths = append(paths, filepath.Join(root, relative))
			}
		}
		return paths
	case "darwin":
		return []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		}
	default:
		return nil
	}
}

const browserStderrCap = 64 * 1024

// execRunner 是真的执行器：跑进程、分开收 stdout/stderr，失败时把 stderr 原文
// 带回去（浏览器的问题几乎都写在 stderr 里）。
type execRunner struct {
	maxStdoutBytes int64
}

type boundedBuffer struct {
	buf   bytes.Buffer
	limit int64
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return b.buf.Write(p)
	}
	remaining := b.limit - int64(b.buf.Len())
	if remaining > 0 {
		n := len(p)
		if int64(n) > remaining {
			n = int(remaining)
		}
		_, _ = b.buf.Write(p[:n])
	}
	return len(p), nil
}

func (r execRunner) Run(ctx context.Context, name string, args []string) ([]byte, error) {
	maxOut := r.maxStdoutBytes
	if maxOut <= 0 {
		maxOut = DefaultMaxOutputBytes + 1
	}
	stdout := boundedBuffer{limit: maxOut}
	stderr := boundedBuffer{limit: browserStderrCap}
	command := exec.CommandContext(ctx, name, args...)
	command.WaitDelay = 2 * time.Second
	command.Stdout = &stdout
	command.Stderr = &stderr
	runErr := command.Run()
	if runErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("浏览器在预算内没有返回：%w", ctxErr)
		}
		message := strings.TrimSpace(stderr.buf.String())
		if message == "" {
			message = runErr.Error()
		}
		return nil, fmt.Errorf("浏览器执行失败：%s (%w)", message, runErr)
	}
	return stdout.buf.Bytes(), nil
}
