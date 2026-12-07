package pdtools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// NucleiResult nuclei 执行结果
type NucleiResult struct {
	Target    string          `json:"target"`
	Findings  []NucleiFinding `json:"findings"`
	Count     int             `json:"count"`
	Truncated bool            `json:"truncated,omitempty"`
}

// NucleiFinding nuclei 发现
type NucleiFinding struct {
	TemplateID string `json:"template_id"`
	Severity   string `json:"severity"`
	URL        string `json:"url"`
	Matched    string `json:"matched"`
	Name       string `json:"name"`
}

// RunNuclei 运行 nuclei 进行漏洞扫描
// 注意：当前实现使用 CLI 调用方式
func (m *Manager) RunNuclei(ctx context.Context, targets []string, templatesPath string, extraArgs []string) (*NucleiResult, error) {
	if len(targets) == 0 {
		return nil, newValidationError("targets are required")
	}
	for _, target := range targets {
		if err := validateTarget(target); err != nil {
			return nil, err
		}
	}
	safeTemplatesPath, err := validateTemplatesPath(templatesPath, m.config.Nuclei.TemplatesDir)
	if err != nil {
		return nil, err
	}

	// 构建参数
	args := []string{"-silent", "-json"}
	if safeTemplatesPath != "" {
		args = append(args, "-t", safeTemplatesPath)
	}
	for _, arg := range extraArgs {
		// 空参数直接丢掉；以 "-" 开头的标志是调用方要传的（例如 -severity），
		// 不能连标志一起过滤，否则值会被当成目标输入。合法标志由调用方保证。
		if strings.TrimSpace(arg) == "" {
			continue
		}
		args = append(args, arg)
	}

	// 使用 CLI 调用（nuclei 从 stdin 读取目标）
	result, err := m.runCLIWithStdin(ctx, "nuclei", args, strings.Join(targets, "\n"))
	if err != nil {
		return nil, fmt.Errorf("nuclei execution failed: %w", err)
	}

	// 解析输出
	findings := parseNucleiOutput(result.RawOutput)

	return &NucleiResult{
		Target:    strings.Join(targets, ","),
		Findings:  findings,
		Count:     len(findings),
		Truncated: result.Error != "",
	}, nil
}

// parseNucleiOutput 解析 nuclei JSON 输出
func parseNucleiOutput(output string) []NucleiFinding {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	var findings []NucleiFinding

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// nuclei JSON 输出格式
		finding := parseNucleiLine(line)
		if finding != nil {
			findings = append(findings, *finding)
		}
	}

	return findings
}

// parseNucleiLine 解析单行 nuclei 输出
func parseNucleiLine(line string) *NucleiFinding {
	var raw struct {
		TemplateID string `json:"template-id"`
		Severity   string `json:"severity"`
		URL        string `json:"url"`
		Host       string `json:"host"`
		Matched    string `json:"matched"`
		MatchedAt  string `json:"matched-at"`
		Name       string `json:"name"`
		Info       struct {
			Name     string `json:"name"`
			Severity string `json:"severity"`
		} `json:"info"`
	}
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return nil
	}
	if raw.TemplateID == "" && raw.URL == "" && raw.MatchedAt == "" && raw.Matched == "" {
		return nil
	}
	severity := raw.Info.Severity
	if severity == "" {
		severity = raw.Severity
	}
	name := raw.Info.Name
	if name == "" {
		name = raw.Name
	}
	urlVal := raw.URL
	if urlVal == "" {
		urlVal = raw.Host
	}
	matched := raw.MatchedAt
	if matched == "" {
		matched = raw.Matched
	}
	return &NucleiFinding{
		TemplateID: raw.TemplateID,
		Severity:   severity,
		URL:        urlVal,
		Matched:    matched,
		Name:       name,
	}
}
