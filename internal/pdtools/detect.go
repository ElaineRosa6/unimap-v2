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
	ToolDnsx, ToolUncover, ToolTlsx, ToolMapcidr, ToolCdncheck,
}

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
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, binaryPath, "-version").CombinedOutput()
	if err != nil {
		// Some tools use --version
		out, err = exec.CommandContext(ctx, binaryPath, "--version").CombinedOutput()
		if err != nil {
			return ""
		}
	}
	return parseVersionString(string(out))
}

// parseVersionString extracts a semver-like version from tool output.
func parseVersionString(output string) string {
	// Match patterns like "v2.1.3", "2.1.3", "Version: 2.1.3"
	re := regexp.MustCompile(`v?(\d+\.\d+[\.\d]*[a-zA-Z0-9\-]*)`)
	if m := re.FindStringSubmatch(output); len(m) > 1 {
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

// AvailableToolsForMode returns the tools that should run for a given scan mode,
// filtered by what is actually installed.
func (m *Manager) AvailableToolsForMode(mode ScanMode) []ToolType {
	var required []ToolType
	switch mode {
	case ModePassive:
		required = []ToolType{ToolSubfinder, ToolDnsx}
	case ModeActive:
		required = []ToolType{ToolSubfinder, ToolNaabu, ToolHttpx, ToolDnsx}
	case ModeAggressive:
		required = []ToolType{ToolSubfinder, ToolNaabu, ToolHttpx, ToolNuclei, ToolDnsx, ToolTlsx}
	case ModeStealth:
		required = []ToolType{ToolSubfinder}
	default:
		required = []ToolType{ToolSubfinder}
	}

	var available []ToolType
	for _, tool := range required {
		if m.IsToolAvailable(tool) {
			available = append(available, tool)
		}
	}
	return available
}

// MissingToolsForMode returns tools required by a mode that are NOT installed.
func (m *Manager) MissingToolsForMode(mode ScanMode) []ToolType {
	var required []ToolType
	switch mode {
	case ModePassive:
		required = []ToolType{ToolSubfinder, ToolDnsx}
	case ModeActive:
		required = []ToolType{ToolSubfinder, ToolNaabu, ToolHttpx, ToolDnsx}
	case ModeAggressive:
		required = []ToolType{ToolSubfinder, ToolNaabu, ToolHttpx, ToolNuclei, ToolDnsx, ToolTlsx}
	case ModeStealth:
		required = []ToolType{ToolSubfinder}
	default:
		required = []ToolType{ToolSubfinder}
	}

	var missing []ToolType
	for _, tool := range required {
		if !m.IsToolAvailable(tool) {
			missing = append(missing, tool)
		}
	}
	return missing
}
