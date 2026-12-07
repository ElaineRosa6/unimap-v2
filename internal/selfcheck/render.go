package selfcheck

import (
	"fmt"
	"strings"
	"time"
)

// renderSections 是 CLI 报告的层标题。每层都写清"这一层能看到什么"和"看不到什么"，
// 免得把 unverified 读成通过。
var renderSections = []struct {
	layer Layer
	title string
}{
	{LayerHost, "宿主层（host）：宿主提供什么；不在 MCP 会话里时整层都是 unverified"},
	{LayerService, "服务层（service）：本进程装了什么、配了什么"},
	{LayerUpstream, "上游层（upstream）：只做本地能判定的地址检查，不主动打上游"},
}

// RenderText 把报告渲染成给人看的清单。CLI 用它，MCP 只发结构化的 Report——
// 两个出口共用的是同一份 Report，不是两套判定。
func RenderText(report Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "UniMap 宿主能力自检（%s）\n", report.CheckedAt.Format(time.RFC3339))
	if report.Ready {
		b.WriteString("结果：没有缺项（退出码 0）\n")
	} else {
		fmt.Fprintf(&b, "结果：有缺项 %d 条（退出码 1）\n", len(report.NotReady))
	}

	b.WriteString("\n我现在能做什么\n")
	for _, line := range report.Summary {
		b.WriteString("  - " + line + "\n")
	}

	for _, section := range renderSections {
		items := itemsOfLayer(report.Items, section.layer)
		if len(items) == 0 {
			continue
		}
		b.WriteString("\n" + section.title + "\n")
		for _, item := range items {
			fmt.Fprintf(&b, "  %-26s %s\n", item.Name, item.State)
			if item.Detail != "" {
				fmt.Fprintf(&b, "      说明：%s\n", item.Detail)
			}
			for _, name := range sortedToolNames(item.Tools) {
				tool := item.Tools[name]
				fmt.Fprintf(&b, "      - %-22s %-18s %s\n", name, tool.State, tool.Detail)
			}
			if item.Fix != "" {
				fmt.Fprintf(&b, "      怎么补：%s\n", item.Fix)
			}
		}
	}

	if len(report.NotReady) > 0 {
		b.WriteString("\n缺什么\n")
		for _, name := range report.NotReady {
			b.WriteString("  - " + name + "\n")
		}
	}
	return b.String()
}

func itemsOfLayer(items []Item, layer Layer) []Item {
	filtered := make([]Item, 0, len(items))
	for _, item := range items {
		if item.Layer == layer {
			filtered = append(filtered, item)
		}
	}
	return filtered
}
