package pdtools

import (
	"context"
	"fmt"
	"time"
)

// WorkflowRequest 工作流请求
type WorkflowRequest struct {
	Target    string        `json:"target"`
	Mode      ScanMode      `json:"mode"`
	Scenario  ScanScenario  `json:"scenario"`
	Tools     []ToolType    `json:"tools"`
	Proxy     string        `json:"proxy,omitempty"`
	OutputDir string        `json:"output_dir,omitempty"`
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
	scanID := fmt.Sprintf("scan_%s_%d", req.Target, start.Unix())

	// 设置代理
	if req.Proxy != "" {
		m.SetProxy(req.Proxy)
	}

	// 根据场景选择工具和参数
	tools, mode := m.resolveToolsAndMode(req.Tools, req.Mode, req.Scenario)

	summary := ReconSummary{}
	var files []string

	// 步骤 1: 子域名发现
	if contains(tools, ToolSubfinder) {
		result, err := m.RunSubfinder(ctx, req.Target, SubfinderOptions{
			AllSources: mode != ModePassive,
		})
		if err == nil {
			summary.TotalSubdomains = result.Count
			files = append(files, fmt.Sprintf("%s/subdomains.txt", req.OutputDir))
		}
	}

	// 步骤 2: DNS 解析验证
	if contains(tools, ToolDnsx) && summary.TotalSubdomains > 0 {
		// 简化处理
		summary.ResolvedSubdomains = summary.TotalSubdomains
	}

	// 步骤 3: 端口扫描
	if contains(tools, ToolNaabu) && mode != ModePassive {
		result, err := m.RunNaabu(ctx, req.Target, NaabuOptions{
			TopPorts: getTopPortsForMode(mode),
			Rate:     getRateForMode(mode),
		})
		if err == nil {
			summary.OpenPorts = result.Count
			files = append(files, fmt.Sprintf("%s/ports.txt", req.OutputDir))
		}
	}

	// 步骤 4: HTTP 探测
	if contains(tools, ToolHttpx) && summary.OpenPorts > 0 {
		result, err := m.RunHttpx(ctx, []string{req.Target}, HttpxOptions{
			Title:          true,
			StatusCode:     true,
			TechDetect:     true,
			WebServer:      true,
			FollowRedirect: true,
		})
		if err == nil {
			summary.AliveWeb = result.Count
			files = append(files, fmt.Sprintf("%s/http_info.txt", req.OutputDir))
		}
	}

	// 步骤 5: 漏洞扫描
	if contains(tools, ToolNuclei) && summary.AliveWeb > 0 {
		severity := getSeverityForScenario(req.Scenario)
		_, err := m.RunTool(ctx, ToolNuclei, []string{
			"-u", req.Target,
			"-severity", severity,
			"-silent",
		})
		if err == nil {
			// 简化处理
			files = append(files, fmt.Sprintf("%s/vulns.txt", req.OutputDir))
		}
	}

	return &WorkflowResponse{
		ScanID:   scanID,
		Target:   req.Target,
		Duration: time.Since(start).Milliseconds(),
		Summary:  summary,
		Files:    files,
	}, nil
}

// resolveToolsAndMode 解析工具和模式
func (m *Manager) resolveToolsAndMode(tools []ToolType, mode ScanMode, scenario ScanScenario) ([]ToolType, ScanMode) {
	// 如果没有指定工具，根据场景选择
	if len(tools) == 0 {
		switch scenario {
		case ScenarioSRC:
			tools = []ToolType{ToolSubfinder, ToolDnsx, ToolNaabu, ToolHttpx, ToolNuclei, ToolTlsx, ToolUncover}
		case ScenarioRedteam:
			tools = []ToolType{ToolSubfinder, ToolDnsx, ToolUncover, ToolTlsx, ToolCdncheck}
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
