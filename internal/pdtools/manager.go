package pdtools

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const maxToolOutputBytes = 10 * 1024 * 1024

type limitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit <= 0 {
		b.limit = maxToolOutputBytes
	}
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		b.buf.Write(p[:remaining])
		b.truncated = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *limitedBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Bytes()
}

func runCommandWithLimit(ctx context.Context, binary string, args []string, stdin string, maxBytes int) ([]byte, bool, error) {
	if maxBytes <= 0 {
		maxBytes = maxToolOutputBytes
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.WaitDelay = 2 * time.Second
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out := &limitedBuffer{limit: maxBytes}
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	return out.Bytes(), out.truncated, err
}

// ToolType 工具类型
type ToolType string

const (
	ToolSubfinder ToolType = "subfinder"
	ToolNaabu     ToolType = "naabu"
	ToolHttpx     ToolType = "httpx"
	ToolNuclei    ToolType = "nuclei"
	ToolDnsx      ToolType = "dnsx"
	ToolTlsx      ToolType = "tlsx"
	ToolMapcidr   ToolType = "mapcidr"
	ToolCdncheck  ToolType = "cdncheck"
)

// ScanMode 扫描模式
type ScanMode string

const (
	ModePassive    ScanMode = "passive"    // 被动收集
	ModeActive     ScanMode = "active"     // 主动扫描
	ModeAggressive ScanMode = "aggressive" // 激进扫描
	ModeStealth    ScanMode = "stealth"    // 隐蔽扫描
)

// ScanScenario 扫描场景
type ScanScenario string

const (
	ScenarioSRC       ScanScenario = "src"       // SRC 安全应急响应中心
	ScenarioRedteam   ScanScenario = "redteam"   // 红队行动
	ScenarioPentest   ScanScenario = "pentest"   // 渗透测试
	ScenarioBugbounty ScanScenario = "bugbounty" // Bug Bounty
)

// ToolConfig 工具配置
type ToolConfig struct {
	Enabled      bool     `yaml:"enabled"`
	BinaryPath   string   `yaml:"binary_path"`
	ExtraArgs    []string `yaml:"extra_args"`
	Timeout      int      `yaml:"timeout"`
	TemplatesDir string   `yaml:"templates_dir,omitempty"`
}

// ToolsConfig 所有工具配置
type ToolsConfig struct {
	Subfinder ToolConfig `yaml:"subfinder"`
	Naabu     ToolConfig `yaml:"naabu"`
	Httpx     ToolConfig `yaml:"httpx"`
	Nuclei    ToolConfig `yaml:"nuclei"`
	Dnsx      ToolConfig `yaml:"dnsx"`
	Tlsx      ToolConfig `yaml:"tlsx"`
	Mapcidr   ToolConfig `yaml:"mapcidr"`
	Cdncheck  ToolConfig `yaml:"cdncheck"`
	// DetectTimeoutMS 是安装检测时等 `-version` 回显的毫秒数，<=0 用
	// DefaultDetectTimeout。它和每个工具的 timeout 是两件事：那个管一次扫描
	// 跑多久，这个只管"探一下它在不在"。
	//
	// 之所以可调：Windows 上首次冷启动一个二进制可能被杀软实时扫描拦住，
	// 5 秒内起不来的话检测会误报"没装"，而自检结果正是使用者判断装没装
	// 的依据。
	DetectTimeoutMS int `yaml:"detect_timeout_ms"`
	MaxOutputBytes  int `yaml:"max_output_bytes"`
}

// ToolResult 工具执行结果
type ToolResult struct {
	Tool      ToolType `json:"tool"`
	Target    string   `json:"target"`
	Output    []string `json:"output"`
	RawOutput string   `json:"raw_output"`
	Error     string   `json:"error,omitempty"`
	Duration  int64    `json:"duration_ms"`
}

// ReconResult 侦察结果
type ReconResult struct {
	ScanID    string            `json:"scan_id"`
	Target    string            `json:"target"`
	Timestamp time.Time         `json:"timestamp"`
	Mode      ScanMode          `json:"mode"`
	Scenario  ScanScenario      `json:"scenario"`
	Summary   ReconSummary      `json:"summary"`
	Results   map[string]string `json:"results"` // 文件路径
	Findings  []Finding         `json:"findings"`
}

// ReconSummary 侦察摘要
type ReconSummary struct {
	TotalSubdomains    int `json:"total_subdomains"`
	ResolvedSubdomains int `json:"resolved_subdomains"`
	RealIPs            int `json:"real_ips"`
	OpenPorts          int `json:"open_ports"`
	AliveWeb           int `json:"alive_web"`
	CriticalVulns      int `json:"critical_vulns"`
	HighVulns          int `json:"high_vulns"`
	MediumVulns        int `json:"medium_vulns"`
	LowVulns           int `json:"low_vulns"`
}

// Finding 发现
type Finding struct {
	Type        string `json:"type"`
	Template    string `json:"template,omitempty"`
	Host        string `json:"host"`
	Severity    string `json:"severity"`
	Description string `json:"description"`
}

// Manager ProjectDiscovery 工具管理器
type Manager struct {
	config    ToolsConfig
	proxyArgs []string
}

// NewManager 创建工具管理器
func NewManager(config ToolsConfig) *Manager {
	return &Manager{
		config: config,
	}
}

// SetProxy 设置代理参数
func (m *Manager) SetProxy(proxyURL string) {
	if proxyURL != "" {
		m.proxyArgs = []string{"-proxy", proxyURL}
	}
}

func toolBinary(tool ToolType, cfg *ToolConfig) string {
	if cfg != nil && strings.TrimSpace(cfg.BinaryPath) != "" {
		return cfg.BinaryPath
	}
	return string(tool)
}

// combineArgs 把配置里的额外参数、部署级代理参数和本次调用参数拼起来。
//
// 必须拷贝：直接 append(cfg.ExtraArgs, ...) 在容量足够时会写回配置切片的底层
// 数组，并发扫描之间会互相污染参数（甚至在 ExtraArgs 上产生数据竞争）。
func (m *Manager) combineArgs(tool ToolType, extraArgs, args []string) []string {
	useProxy := len(m.proxyArgs) > 0 && tool != ToolMapcidr
	capHint := len(extraArgs) + len(args)
	if useProxy {
		capHint += len(m.proxyArgs)
	}
	all := make([]string, 0, capHint)
	all = append(all, extraArgs...)
	if useProxy {
		all = append(all, m.proxyArgs...)
	}
	all = append(all, args...)
	return all
}

// IsToolAvailable 检查工具是否可用
func (m *Manager) IsToolAvailable(tool ToolType) bool {
	cfg := m.getToolConfig(tool)
	if cfg == nil || !cfg.Enabled {
		return false
	}

	_, err := exec.LookPath(toolBinary(tool, cfg))
	return err == nil
}

// getToolConfig 获取工具配置
func (m *Manager) getToolConfig(tool ToolType) *ToolConfig {
	switch tool {
	case ToolSubfinder:
		return &m.config.Subfinder
	case ToolNaabu:
		return &m.config.Naabu
	case ToolHttpx:
		return &m.config.Httpx
	case ToolNuclei:
		return &m.config.Nuclei
	case ToolDnsx:
		return &m.config.Dnsx
	case ToolTlsx:
		return &m.config.Tlsx
	case ToolMapcidr:
		return &m.config.Mapcidr
	case ToolCdncheck:
		return &m.config.Cdncheck
	default:
		return nil
	}
}

func (m *Manager) executeTool(ctx context.Context, tool ToolType, args []string, stdin string, timeoutOverrideSec int, fallbackTimeout time.Duration) ([]byte, bool, int64, error) {
	cfg := m.getToolConfig(tool)
	if cfg == nil || !cfg.Enabled {
		return nil, false, 0, fmt.Errorf("tool %s is not enabled", tool)
	}

	allArgs := m.combineArgs(tool, cfg.ExtraArgs, args)

	timeoutSec := cfg.Timeout
	if timeoutOverrideSec > 0 {
		timeoutSec = timeoutOverrideSec
	}
	timeout := time.Duration(timeoutSec) * time.Second
	if timeout <= 0 {
		timeout = fallbackTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	output, truncated, err := runCommandWithLimit(ctx, toolBinary(tool, cfg), allArgs, stdin, m.config.MaxOutputBytes)
	return output, truncated, time.Since(start).Milliseconds(), err
}

func (m *Manager) runCLIWithLimit(ctx context.Context, tool ToolType, args []string, stdin string) (*ToolResult, error) {
	output, truncated, durationMs, err := m.executeTool(ctx, tool, args, stdin, 0, 5*time.Minute)
	result := &ToolResult{
		Tool:      tool,
		RawOutput: string(output),
		Duration:  durationMs,
	}
	if err != nil {
		if result.Tool == "" {
			return nil, err
		}
		result.Error = err.Error()
		return result, fmt.Errorf("tool execution failed: %w", err)
	}
	if truncated {
		limitMB := m.config.MaxOutputBytes
		if limitMB <= 0 {
			limitMB = maxToolOutputBytes
		}
		result.Error = fmt.Sprintf("output truncated at %dMB limit", limitMB/(1024*1024))
	}
	return result, nil
}

// RunTool 运行工具
func (m *Manager) RunTool(ctx context.Context, tool ToolType, args []string) (*ToolResult, error) {
	return m.runCLIWithLimit(ctx, tool, args, "")
}

// GetAvailableTools 获取可用工具列表
func (m *Manager) GetAvailableTools() []ToolType {
	tools := []ToolType{
		ToolSubfinder, ToolNaabu, ToolHttpx, ToolNuclei,
		ToolDnsx, ToolTlsx, ToolMapcidr, ToolCdncheck,
	}

	var available []ToolType
	for _, tool := range tools {
		if m.IsToolAvailable(tool) {
			available = append(available, tool)
		}
	}
	return available
}

// parseOutputLines 解析输出行
func parseOutputLines(output string) []string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	var result []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "[") {
			result = append(result, line)
		}
	}
	return result
}

// runCLI 执行 CLI 工具
func (m *Manager) runCLI(ctx context.Context, toolName string, args []string) (*ToolResult, error) {
	return m.runCLIWithLimit(ctx, ToolType(toolName), args, "")
}

// runCLIWithStdin 执行 CLI 工具（带 stdin 输入）
func (m *Manager) runCLIWithStdin(ctx context.Context, toolName string, args []string, stdin string) (*ToolResult, error) {
	return m.runCLIWithLimit(ctx, ToolType(toolName), args, stdin)
}
