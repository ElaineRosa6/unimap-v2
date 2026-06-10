package pdtools

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// ToolType 工具类型
type ToolType string

const (
	ToolSubfinder ToolType = "subfinder"
	ToolNaabu     ToolType = "naabu"
	ToolHttpx     ToolType = "httpx"
	ToolNuclei    ToolType = "nuclei"
	ToolDnsx      ToolType = "dnsx"
	ToolUncover   ToolType = "uncover"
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
	ScenarioSRC       ScanScenario = "src"        // SRC 安全应急响应中心
	ScenarioRedteam   ScanScenario = "redteam"    // 红队行动
	ScenarioPentest   ScanScenario = "pentest"    // 渗透测试
	ScenarioBugbounty ScanScenario = "bugbounty"  // Bug Bounty
)

// ToolConfig 工具配置
type ToolConfig struct {
	Enabled    bool     `yaml:"enabled"`
	BinaryPath string   `yaml:"binary_path"`
	ExtraArgs  []string `yaml:"extra_args"`
	Timeout    int      `yaml:"timeout"`
}

// ToolsConfig 所有工具配置
type ToolsConfig struct {
	Subfinder ToolConfig `yaml:"subfinder"`
	Naabu     ToolConfig `yaml:"naabu"`
	Httpx     ToolConfig `yaml:"httpx"`
	Nuclei    ToolConfig `yaml:"nuclei"`
	Dnsx      ToolConfig `yaml:"dnsx"`
	Uncover   ToolConfig `yaml:"uncover"`
	Tlsx      ToolConfig `yaml:"tlsx"`
	Mapcidr   ToolConfig `yaml:"mapcidr"`
	Cdncheck  ToolConfig `yaml:"cdncheck"`
}

// ToolResult 工具执行结果
type ToolResult struct {
	Tool      ToolType  `json:"tool"`
	Target    string    `json:"target"`
	Output    []string  `json:"output"`
	RawOutput string    `json:"raw_output"`
	Error     string    `json:"error,omitempty"`
	Duration  int64     `json:"duration_ms"`
}

// ReconResult 侦察结果
type ReconResult struct {
	ScanID     string            `json:"scan_id"`
	Target     string            `json:"target"`
	Timestamp  time.Time         `json:"timestamp"`
	Mode       ScanMode          `json:"mode"`
	Scenario   ScanScenario      `json:"scenario"`
	Summary    ReconSummary      `json:"summary"`
	Results    map[string]string `json:"results"` // 文件路径
	Findings   []Finding         `json:"findings"`
}

// ReconSummary 侦察摘要
type ReconSummary struct {
	TotalSubdomains   int `json:"total_subdomains"`
	ResolvedSubdomains int `json:"resolved_subdomains"`
	RealIPs           int `json:"real_ips"`
	OpenPorts         int `json:"open_ports"`
	AliveWeb          int `json:"alive_web"`
	CriticalVulns     int `json:"critical_vulns"`
	HighVulns         int `json:"high_vulns"`
	MediumVulns       int `json:"medium_vulns"`
	LowVulns          int `json:"low_vulns"`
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
	config ToolsConfig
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

// IsToolAvailable 检查工具是否可用
func (m *Manager) IsToolAvailable(tool ToolType) bool {
	cfg := m.getToolConfig(tool)
	if cfg == nil || !cfg.Enabled {
		return false
	}

	_, err := exec.LookPath(cfg.BinaryPath)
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
	case ToolUncover:
		return &m.config.Uncover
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

// RunTool 运行工具
func (m *Manager) RunTool(ctx context.Context, tool ToolType, args []string) (*ToolResult, error) {
	cfg := m.getToolConfig(tool)
	if cfg == nil || !cfg.Enabled {
		return nil, fmt.Errorf("tool %s is not enabled", tool)
	}

	// 合并参数：额外参数 + 代理参数 + 用户参数
	allArgs := append(cfg.ExtraArgs, m.proxyArgs...)
	allArgs = append(allArgs, args...)

	// 创建上下文
	timeout := time.Duration(cfg.Timeout) * time.Second
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// 执行命令
	start := time.Now()
	cmd := exec.CommandContext(ctx, cfg.BinaryPath, allArgs...)
	output, err := cmd.CombinedOutput()
	duration := time.Since(start)

	result := &ToolResult{
		Tool:      tool,
		RawOutput: string(output),
		Duration:  duration.Milliseconds(),
	}

	if err != nil {
		result.Error = err.Error()
		return result, fmt.Errorf("tool execution failed: %w", err)
	}

	return result, nil
}

// GetAvailableTools 获取可用工具列表
func (m *Manager) GetAvailableTools() []ToolType {
	tools := []ToolType{
		ToolSubfinder, ToolNaabu, ToolHttpx, ToolNuclei,
		ToolDnsx, ToolUncover, ToolTlsx, ToolMapcidr, ToolCdncheck,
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
	tool := ToolType(toolName)
	cfg := m.getToolConfig(tool)
	if cfg == nil || !cfg.Enabled {
		return nil, fmt.Errorf("tool %s is not enabled", toolName)
	}

	// 合并参数：额外参数 + 代理参数 + 用户参数
	allArgs := append(cfg.ExtraArgs, m.proxyArgs...)
	allArgs = append(allArgs, args...)

	// 创建上下文
	timeout := time.Duration(cfg.Timeout) * time.Second
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// 执行命令
	start := time.Now()
	cmd := exec.CommandContext(ctx, cfg.BinaryPath, allArgs...)
	output, err := cmd.CombinedOutput()
	duration := time.Since(start)

	result := &ToolResult{
		Tool:      tool,
		RawOutput: string(output),
		Duration:  duration.Milliseconds(),
	}

	if err != nil {
		result.Error = err.Error()
		return result, fmt.Errorf("tool execution failed: %w", err)
	}

	return result, nil
}

// runCLIWithStdin 执行 CLI 工具（带 stdin 输入）
func (m *Manager) runCLIWithStdin(ctx context.Context, toolName string, args []string, stdin string) (*ToolResult, error) {
	tool := ToolType(toolName)
	cfg := m.getToolConfig(tool)
	if cfg == nil || !cfg.Enabled {
		return nil, fmt.Errorf("tool %s is not enabled", toolName)
	}

	// 合并参数：额外参数 + 代理参数 + 用户参数
	allArgs := append(cfg.ExtraArgs, m.proxyArgs...)
	allArgs = append(allArgs, args...)

	// 创建上下文
	timeout := time.Duration(cfg.Timeout) * time.Second
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// 执行命令
	start := time.Now()
	cmd := exec.CommandContext(ctx, cfg.BinaryPath, allArgs...)
	cmd.Stdin = strings.NewReader(stdin)
	output, err := cmd.CombinedOutput()
	duration := time.Since(start)

	result := &ToolResult{
		Tool:      tool,
		RawOutput: string(output),
		Duration:  duration.Milliseconds(),
	}

	if err != nil {
		result.Error = err.Error()
		return result, fmt.Errorf("tool execution failed: %w", err)
	}

	return result, nil
}
