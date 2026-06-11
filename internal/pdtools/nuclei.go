package pdtools

import (
	"context"
	"fmt"
	"strings"
)

// NucleiResult nuclei 执行结果
type NucleiResult struct {
	Target   string          `json:"target"`
	Findings []NucleiFinding `json:"findings"`
	Count    int             `json:"count"`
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
	if err := validateFilePath(templatesPath, "templatesPath"); err != nil {
		return nil, err
	}

	// 构建参数
	args := []string{"-silent", "-json"}
	if templatesPath != "" {
		args = append(args, "-t", templatesPath)
	}
	for _, arg := range extraArgs {
		if strings.HasPrefix(arg, "-") {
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
		Target:   strings.Join(targets, ","),
		Findings: findings,
		Count:    len(findings),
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
	// 简单的 JSON 解析
	return &NucleiFinding{
		TemplateID: extractJSONField(line, "template-id"),
		Severity:   extractJSONField(line, "severity"),
		URL:        extractJSONField(line, "url"),
		Matched:    extractJSONField(line, "matched"),
		Name:       extractJSONField(line, "name"),
	}
}

// extractJSONField 提取 JSON 字段值（简化版本）
func extractJSONField(json, field string) string {
	key := `"` + field + `":"`
	start := strings.Index(json, key)
	if start == -1 {
		return ""
	}
	start += len(key)
	end := strings.Index(json[start:], `"`)
	if end == -1 {
		return ""
	}
	return json[start : start+end]
}
