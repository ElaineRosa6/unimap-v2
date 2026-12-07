package pdtools

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// ToolStatus describes the installation state of a single PD tool.
type ToolStatus struct {
	Tool       ToolType `json:"tool"`
	Installed  bool     `json:"installed"`
	Enabled    bool     `json:"enabled"`
	BinaryPath string   `json:"binary_path"`
	Version    string   `json:"version,omitempty"`
	Error      string   `json:"error,omitempty"`
}

// InstallationReport is the result of CheckInstallation.
type InstallationReport struct {
	Tools          []ToolStatus `json:"tools"`
	InstalledCount int          `json:"installed_count"`
	TotalCount     int          `json:"total_count"`
	AllInstalled   bool         `json:"all_installed"`
}

// allTools is the canonical list of supported PD tools.
var allTools = []ToolType{
	ToolSubfinder, ToolNaabu, ToolHttpx, ToolNuclei,
	ToolDnsx, ToolTlsx, ToolMapcidr, ToolCdncheck,
}

// DefaultDetectTimeout 是安装检测时等 `-version` 回显的内置超时，可被
// pdtools.detect_timeout_ms 覆盖。它只影响"探一下在不在"，不影响扫描本身。
const DefaultDetectTimeout = 5 * time.Second

// detectWaitDelay 兜住"子进程被杀但孙进程还攥着输出管道"这种情况。
//
// CommandContext 的取消只杀直接子进程：`sh -c "sleep 5; echo v1"` 被杀后 sleep
// 变成孤儿继续跑，而 CombinedOutput 要等管道写端全部关闭才返回，于是超时形同
// 虚设。WaitDelay 让 Wait 在进程已死、管道仍开的情况下等满这么久就放弃，
// 所以检测的总上界是 探测超时 + 这个值，而不是无限等。
//
// 它对健康的工具没有影响：那种工具自己打印完就退出，管道随进程一起关闭，
// WaitDelay 的计时根本不会成为瓶颈。
const detectWaitDelay = 500 * time.Millisecond

// CheckInstallation probes every tool and returns a detailed report.
func (m *Manager) CheckInstallation(ctx context.Context) *InstallationReport {
	report := &InstallationReport{TotalCount: len(allTools)}

	for _, tool := range allTools {
		status := m.checkTool(ctx, tool)
		report.Tools = append(report.Tools, status)
		if status.Installed {
			report.InstalledCount++
		}
	}
	report.AllInstalled = report.InstalledCount == report.TotalCount
	return report
}

// checkTool probes a single tool for availability and version.
func (m *Manager) checkTool(ctx context.Context, tool ToolType) ToolStatus {
	status := ToolStatus{Tool: tool}

	cfg := m.getToolConfig(tool)
	if cfg != nil {
		status.Enabled = cfg.Enabled
		status.BinaryPath = cfg.BinaryPath
	}
	if status.BinaryPath == "" {
		status.BinaryPath = string(tool)
	}

	path, err := exec.LookPath(status.BinaryPath)
	if err != nil {
		status.Installed = false
		status.Error = fmt.Sprintf("binary %q not found in PATH", status.BinaryPath)
		return status
	}
	status.BinaryPath = path
	status.Installed = true

	// Try to detect version (most PD tools support -version)
	version := m.detectVersion(ctx, path)
	if version != "" {
		status.Version = version
	}
	return status
}

// detectVersion runs `binary -version` and parses the output.
func (m *Manager) detectVersion(ctx context.Context, binaryPath string) string {
	timeout := time.Duration(m.config.DetectTimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = DefaultDetectTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	out, err := runVersionProbe(ctx, binaryPath, "-version")
	if err != nil {
		// Some tools use --version
		out, err = runVersionProbe(ctx, binaryPath, "--version")
		if err != nil {
			return ""
		}
	}
	return parseVersionString(string(out))
}

// runVersionProbe 跑一次 `binary <flag>` 并收回输出。WaitDelay 见 detectWaitDelay：
// 没有它，工具派生的孙进程能让一次探测拖到远超超时的时间。
func runVersionProbe(ctx context.Context, binaryPath, flag string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, binaryPath, flag)
	cmd.WaitDelay = detectWaitDelay
	return cmd.CombinedOutput()
}

var versionPattern = regexp.MustCompile(`v?(\d+\.\d+[\.\d]*[a-zA-Z0-9\-]*)`)

// parseVersionString extracts a semver-like version from tool output.
func parseVersionString(output string) string {
	// Match patterns like "v2.1.3", "2.1.3", "Version: 2.1.3"
	if m := versionPattern.FindStringSubmatch(output); len(m) > 1 {
		return m[1]
	}
	// Fallback: first non-empty line
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			if len(line) > 60 {
				line = line[:60]
			}
			return line
		}
	}
	return ""
}

func requiredToolsForMode(mode ScanMode) []ToolType {
	switch mode {
	case ModePassive:
		return []ToolType{ToolSubfinder, ToolDnsx}
	case ModeActive:
		return []ToolType{ToolSubfinder, ToolNaabu, ToolHttpx, ToolDnsx}
	case ModeAggressive:
		return []ToolType{ToolSubfinder, ToolNaabu, ToolHttpx, ToolNuclei, ToolDnsx, ToolTlsx}
	case ModeStealth:
		return []ToolType{ToolSubfinder}
	default:
		return []ToolType{ToolSubfinder}
	}
}

// AvailableToolsForMode returns the tools that should run for a given scan mode,
// filtered by what is actually installed.
func (m *Manager) AvailableToolsForMode(mode ScanMode) []ToolType {
	var available []ToolType
	for _, tool := range requiredToolsForMode(mode) {
		if m.IsToolAvailable(tool) {
			available = append(available, tool)
		}
	}
	return available
}

// MissingToolsForMode returns tools required by a mode that are NOT installed.
func (m *Manager) MissingToolsForMode(mode ScanMode) []ToolType {
	var missing []ToolType
	for _, tool := range requiredToolsForMode(mode) {
		if !m.IsToolAvailable(tool) {
			missing = append(missing, tool)
		}
	}
	return missing
}
