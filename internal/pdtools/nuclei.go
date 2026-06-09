package pdtools

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// NucleiResult nuclei 执行结果
type NucleiResult struct {
	Target   string         `json:"target"`
	Findings []NucleiFinding `json:"findings"`
	Count    int            `json:"count"`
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
func (m *Manager) RunNuclei(ctx context.Context, targets []string, templatesPath string, extraArgs []string) (*NucleiResult, error) {
	if !m.IsToolAvailable(ToolNuclei) {
		return nil, fmt.Errorf("nuclei is not available")
	}

	// 构建参数
	args := []string{"-silent", "-json"}
	if templatesPath != "" {
		args = append(args, "-t", templatesPath)
	}
	args = append(args, extraArgs...)

	// 创建命令 - nuclei 从 stdin 读取目标
	cmd := exec.CommandContext(ctx, m.config.Nuclei.BinaryPath, args...)
	cmd.Stdin = strings.NewReader(strings.Join(targets, "\n"))

	// 执行
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("nuclei execution failed: %w", err)
	}

	// 解析输出
	findings := parseNucleiOutput(string(output))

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
		// {"template-id":"...","severity":"...","url":"...","matched":"...","name":"..."}
		finding := parseNucleiLine(line)
		if finding != nil {
			findings = append(findings, *finding)
		}
	}

	return findings
}

// parseNucleiLine 解析单行 nuclei 输出
func parseNucleiLine(line string) *NucleiFinding {
	// 简单的 JSON 解析，实际应该使用 json.Unmarshal
	// 这里返回基本结构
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
	// 简单实现，实际应该使用 json.Unmarshal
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
