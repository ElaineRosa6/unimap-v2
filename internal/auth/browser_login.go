package auth

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

// BrowserLoginConfig 浏览器登录配置
type BrowserLoginConfig struct {
	Headless bool   `yaml:"headless"`
	Timeout  int    `yaml:"timeout"` // 秒
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// BrowserLoginManager 浏览器登录管理器
type BrowserLoginManager struct {
	config      BrowserLoginConfig
	authManager *AuthManager
}

// NewBrowserLoginManager 创建浏览器登录管理器
func NewBrowserLoginManager(config BrowserLoginConfig, authManager *AuthManager) *BrowserLoginManager {
	return &BrowserLoginManager{
		config:      config,
		authManager: authManager,
	}
}

// Login 执行浏览器登录
func (m *BrowserLoginManager) Login(ctx context.Context, engine string) (map[string]string, error) {
	// 创建浏览器上下文
	opts := []chromedp.ExecAllocatorOption{
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
		chromedp.Flag("disable-background-networking", true),
		chromedp.Flag("disable-background-timer-throttling", true),
		chromedp.Flag("disable-backgrounding-occluded-windows", true),
		chromedp.Flag("disable-breakpad", true),
		chromedp.Flag("disable-client-side-phishing-detection", true),
		chromedp.Flag("disable-default-apps", true),
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("disable-extensions", true),
		chromedp.Flag("disable-features=TranslateUI", true),
		chromedp.Flag("disable-hang-monitor", true),
		chromedp.Flag("disable-ipc-flooding-protection", true),
		chromedp.Flag("disable-popup-blocking", true),
		chromedp.Flag("disable-prompt-on-repost", true),
		chromedp.Flag("disable-renderer-backgrounding", true),
		chromedp.Flag("disable-sync", true),
		chromedp.Flag("enable-features=NetworkService,NetworkServiceInProcess", true),
		chromedp.Flag("force-color-profile=srgb", true),
		chromedp.Flag("metrics-recording-only", true),
		chromedp.Flag("safebrowsing-disable-auto-update", true),
		chromedp.Flag("enable-automation", false),
		chromedp.Flag("password-store", "basic"),
	}

	if m.config.Headless {
		opts = append(opts, chromedp.Headless)
	}

	allocCtx, allocCancel := chromedp.NewExecAllocator(ctx, opts...)
	defer allocCancel()

	browserCtx, browserCancel := chromedp.NewContext(allocCtx)
	defer browserCancel()

	// 设置超时
	timeout := time.Duration(m.config.Timeout) * time.Second
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	browserCtx, cancel := context.WithTimeout(browserCtx, timeout)
	defer cancel()

	// 根据引擎执行登录
	switch strings.ToLower(engine) {
	case "fofa":
		return m.loginFofa(browserCtx)
	case "hunter":
		return m.loginHunter(browserCtx)
	case "zoomeye":
		return m.loginZoomEye(browserCtx)
	case "quake":
		return m.loginQuake(browserCtx)
	default:
		return nil, fmt.Errorf("unsupported engine: %s", engine)
	}
}

// loginFofa 登录 FOFA
func (m *BrowserLoginManager) loginFofa(ctx context.Context) (map[string]string, error) {
	loginURL := "https://fofa.info/login"
	var cookies []*network.Cookie

	// 导航到登录页面
	err := chromedp.Run(ctx,
		chromedp.Navigate(loginURL),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to navigate to fofa login: %w", err)
	}

	// 填写登录表单
	err = chromedp.Run(ctx,
		chromedp.SendKeys(`input[name="email"]`, m.config.Username, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="password"]`, m.config.Password, chromedp.ByQuery),
		chromedp.Click(`button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.user-info`, chromedp.ByQuery),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to login to fofa: %w", err)
	}

	// 获取 Cookie
	err = chromedp.Run(ctx,
		chromedp.ActionFunc(func(ctx context.Context) error {
			c, err := network.GetCookies().Do(ctx)
			if err != nil {
				return err
			}
			cookies = c
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to get fofa cookies: %w", err)
	}

	// 转换 Cookie 格式
	result := make(map[string]string)
	for _, c := range cookies {
		result[c.Name] = c.Value
	}

	// 保存 Cookie（1 小时过期）
	m.authManager.SetCookies("fofa", result, time.Hour)

	return result, nil
}

// loginHunter 登录 Hunter
func (m *BrowserLoginManager) loginHunter(ctx context.Context) (map[string]string, error) {
	loginURL := "https://user.skyeye.qianxin.com/user/login"
	var cookies []*network.Cookie

	// 导航到登录页面
	err := chromedp.Run(ctx,
		chromedp.Navigate(loginURL),
		chromedp.WaitVisible(`input[name="username"]`, chromedp.ByQuery),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to navigate to hunter login: %w", err)
	}

	// 填写登录表单
	err = chromedp.Run(ctx,
		chromedp.SendKeys(`input[name="username"]`, m.config.Username, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="password"]`, m.config.Password, chromedp.ByQuery),
		chromedp.Click(`button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.user-avatar`, chromedp.ByQuery),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to login to hunter: %w", err)
	}

	// 获取 Cookie
	err = chromedp.Run(ctx,
		chromedp.ActionFunc(func(ctx context.Context) error {
			c, err := network.GetCookies().Do(ctx)
			if err != nil {
				return err
			}
			cookies = c
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to get hunter cookies: %w", err)
	}

	// 转换 Cookie 格式
	result := make(map[string]string)
	for _, c := range cookies {
		result[c.Name] = c.Value
	}

	// 保存 Cookie（1 小时过期）
	m.authManager.SetCookies("hunter", result, time.Hour)

	return result, nil
}

// loginZoomEye 登录 ZoomEye
func (m *BrowserLoginManager) loginZoomEye(ctx context.Context) (map[string]string, error) {
	loginURL := "https://www.zoomeye.org/login"
	var cookies []*network.Cookie

	// 导航到登录页面
	err := chromedp.Run(ctx,
		chromedp.Navigate(loginURL),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to navigate to zoomeye login: %w", err)
	}

	// 填写登录表单
	err = chromedp.Run(ctx,
		chromedp.SendKeys(`input[name="email"]`, m.config.Username, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="password"]`, m.config.Password, chromedp.ByQuery),
		chromedp.Click(`button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.user-info`, chromedp.ByQuery),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to login to zoomeye: %w", err)
	}

	// 获取 Cookie
	err = chromedp.Run(ctx,
		chromedp.ActionFunc(func(ctx context.Context) error {
			c, err := network.GetCookies().Do(ctx)
			if err != nil {
				return err
			}
			cookies = c
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to get zoomeye cookies: %w", err)
	}

	// 转换 Cookie 格式
	result := make(map[string]string)
	for _, c := range cookies {
		result[c.Name] = c.Value
	}

	// 保存 Cookie（1 小时过期）
	m.authManager.SetCookies("zoomeye", result, time.Hour)

	return result, nil
}

// loginQuake 登录 Quake
func (m *BrowserLoginManager) loginQuake(ctx context.Context) (map[string]string, error) {
	loginURL := "https://quake.360.net/quake/login"
	var cookies []*network.Cookie

	// 导航到登录页面
	err := chromedp.Run(ctx,
		chromedp.Navigate(loginURL),
		chromedp.WaitVisible(`input[name="username"]`, chromedp.ByQuery),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to navigate to quake login: %w", err)
	}

	// 填写登录表单
	err = chromedp.Run(ctx,
		chromedp.SendKeys(`input[name="username"]`, m.config.Username, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="password"]`, m.config.Password, chromedp.ByQuery),
		chromedp.Click(`button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.user-info`, chromedp.ByQuery),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to login to quake: %w", err)
	}

	// 获取 Cookie
	err = chromedp.Run(ctx,
		chromedp.ActionFunc(func(ctx context.Context) error {
			c, err := network.GetCookies().Do(ctx)
			if err != nil {
				return err
			}
			cookies = c
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to get quake cookies: %w", err)
	}

	// 转换 Cookie 格式
	result := make(map[string]string)
	for _, c := range cookies {
		result[c.Name] = c.Value
	}

	// 保存 Cookie（1 小时过期）
	m.authManager.SetCookies("quake", result, time.Hour)

	return result, nil
}
