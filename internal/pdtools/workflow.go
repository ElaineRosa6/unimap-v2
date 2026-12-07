package pdtools

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

func newScanID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("scan_%d", time.Now().UnixNano())
	}
	return "scan_" + hex.EncodeToString(buf)
}

// WorkflowRequest 工作流请求
type WorkflowRequest struct {
	Target    string       `json:"target"`
	Mode      ScanMode     `json:"mode"`
	Scenario  ScanScenario `json:"scenario"`
	Tools     []ToolType   `json:"tools"`
	Proxy     string       `json:"proxy,omitempty"`
	OutputDir string       `json:"output_dir,omitempty"`
}

// WorkflowResponse 工作流响应
type WorkflowResponse struct {
	ScanID   string       `json:"scan_id"`
	Target   string       `json:"target"`
	Duration int64        `json:"duration_ms"`
	Summary  ReconSummary `json:"summary"`
	Files    []string     `json:"files"`
	Error    string       `json:"error,omitempty"`
}

// RunWorkflow 执行侦察工作流
func (m *Manager) RunWorkflow(ctx context.Context, req WorkflowRequest) (*WorkflowResponse, error) {
	start := time.Now()
	if err := validateTarget(req.Target); err != nil {
		return nil, err
	}
	scanID := newScanID()

	// 代理不再写进共享 Manager：SetProxy 会永久改变之后所有扫描的走向，
	// 并发时还会数据竞争。请求里的 proxy 字段因此被忽略，需要代理请走
	// 部署配置。显式拒绝比静默忽略更容易排查。
	if req.Proxy != "" {
		return nil, newValidationError("per-request proxy is not supported; configure the proxy at deployment time")
	}

	// 根据场景选择工具和参数
	tools, mode := m.resolveToolsAndMode(req.Tools, req.Mode, req.Scenario)

	summary := ReconSummary{}
	files := []string{}
	var stageErrors []string
	var attemptedStages int

	// 步骤 1: 子域名发现
	if contains(tools, ToolSubfinder) {
		attemptedStages++
		result, err := m.RunSubfinder(ctx, req.Target, SubfinderOptions{
			AllSources: mode != ModePassive,
		})
		if err != nil {
			stageErrors = append(stageErrors, "subfinder: "+err.Error())
		} else {
			summary.TotalSubdomains = result.Count
		}
	}

	// 步骤 2: DNS 解析验证
	if contains(tools, ToolDnsx) && summary.TotalSubdomains > 0 {
		// 简化处理
		summary.ResolvedSubdomains = summary.TotalSubdomains
	}

	// 步骤 3: 端口扫描
	if contains(tools, ToolNaabu) && mode != ModePassive {
		attemptedStages++
		result, err := m.RunNaabu(ctx, req.Target, NaabuOptions{
			TopPorts: getTopPortsForMode(mode),
			Rate:     getRateForMode(mode),
		})
		if err != nil {
			stageErrors = append(stageErrors, "naabu: "+err.Error())
		} else {
			summary.OpenPorts = result.Count
		}
	}

	// 步骤 4: HTTP 探测（当单独请求 httpx 或 naabu 发现了开放端口时运行）
	if contains(tools, ToolHttpx) && (summary.OpenPorts > 0 || !contains(tools, ToolNaabu)) {
		attemptedStages++
		result, err := m.RunHttpx(ctx, []string{req.Target}, HttpxOptions{
			Title:          true,
			StatusCode:     true,
			TechDetect:     true,
			WebServer:      true,
			FollowRedirect: true,
		})
		if err != nil {
			stageErrors = append(stageErrors, "httpx: "+err.Error())
		} else {
			summary.AliveWeb = result.Count
		}
	}

	// 步骤 5: 漏洞扫描（当单独请求 nuclei 或 httpx 发现存活 Web 时运行）
	if contains(tools, ToolNuclei) && (summary.AliveWeb > 0 || !contains(tools, ToolHttpx)) {
		attemptedStages++
		severity := getSeverityForScenario(req.Scenario)
		result, err := m.RunNuclei(ctx, []string{req.Target}, "", []string{"-severity", severity})
		if err != nil {
			stageErrors = append(stageErrors, "nuclei: "+err.Error())
		} else if result != nil {
			for _, f := range result.Findings {
				switch strings.ToLower(strings.TrimSpace(f.Severity)) {
				case "critical":
					summary.CriticalVulns++
				case "high":
					summary.HighVulns++
				case "medium":
					summary.MediumVulns++
				case "low":
					summary.LowVulns++
				}
			}
		}
	}

	resp := &WorkflowResponse{
		ScanID:   scanID,
		Target:   req.Target,
		Duration: time.Since(start).Milliseconds(),
		Summary:  summary,
		Files:    files,
		Error:    strings.Join(stageErrors, "; "),
	}
	if attemptedStages > 0 && len(stageErrors) == attemptedStages {
		return resp, fmt.Errorf("workflow stages failed: %s", resp.Error)
	}
	return resp, nil
}

// resolveToolsAndMode 解析工具和模式
func (m *Manager) resolveToolsAndMode(tools []ToolType, mode ScanMode, scenario ScanScenario) ([]ToolType, ScanMode) {
	// 如果没有指定工具，根据场景选择
	if len(tools) == 0 {
		switch scenario {
		case ScenarioSRC:
			tools = []ToolType{ToolSubfinder, ToolDnsx, ToolNaabu, ToolHttpx, ToolNuclei, ToolTlsx}
		case ScenarioRedteam:
			tools = []ToolType{ToolSubfinder, ToolDnsx, ToolTlsx, ToolCdncheck}
		case ScenarioPentest:
			tools = []ToolType{ToolSubfinder, ToolDnsx, ToolNaabu, ToolHttpx, ToolNuclei}
		case ScenarioBugbounty:
			tools = []ToolType{ToolSubfinder, ToolDnsx, ToolNaabu, ToolHttpx, ToolNuclei, ToolCdncheck}
		default:
			tools = []ToolType{ToolSubfinder, ToolNaabu, ToolHttpx}
		}
	}

	// 如果没有指定模式，根据场景选择
	if mode == "" {
		switch scenario {
		case ScenarioSRC:
			mode = ModeActive
		case ScenarioRedteam:
			mode = ModeStealth
		case ScenarioPentest:
			mode = ModeActive
		case ScenarioBugbounty:
			mode = ModeAggressive
		default:
			mode = ModeActive
		}
	}

	return tools, mode
}

// getTopPortsForMode 根据模式获取端口数量
func getTopPortsForMode(mode ScanMode) int {
	switch mode {
	case ModeStealth:
		return 100
	case ModePassive:
		return 0
	case ModeAggressive:
		return 1000
	default:
		return 1000
	}
}

// getRateForMode 根据模式获取扫描速率
func getRateForMode(mode ScanMode) int {
	switch mode {
	case ModeStealth:
		return 100
	case ModeAggressive:
		return 5000
	default:
		return 1000
	}
}

// getSeverityForScenario 根据场景获取漏洞严重级别
func getSeverityForScenario(scenario ScanScenario) string {
	switch scenario {
	case ScenarioSRC:
		return "critical,high,medium"
	case ScenarioRedteam:
		return "critical,high"
	case ScenarioPentest:
		return "critical,high,medium,low"
	case ScenarioBugbounty:
		return "critical,high"
	default:
		return "critical,high"
	}
}

// contains 检查切片是否包含元素
func contains(slice []ToolType, item ToolType) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}
