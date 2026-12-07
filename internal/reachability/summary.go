package reachability

import "fmt"

// Report 是一批探测结果连同它的汇总。Skill 和 HTTP 接口都返回这个结构，
// 两条路径的响应因此永远一致。
type Report struct {
	Checked int `json:"checked"`
	// Counts 按分级计数。五个分级都会出现，值为 0 也写出来：缺一个键和
	// "这一档是零"是两回事，调用方不该靠猜。
	Counts map[string]int `json:"counts"`
	// Priority 是值得先看的域名，按输入顺序：带重点标签或独立 IP 段的那些。
	Priority []string `json:"priority"`
	Results  []Result `json:"results"`
}

// BuildReport 汇总一批结果。Priority 只做筛选，不改判定——域名是不是重点
// 由 9.5 的标签规则和批内基线决定，这里不额外排序、不额外打分。
func BuildReport(results []Result) Report {
	report := Report{
		Checked: len(results),
		Counts: map[string]int{
			string(GradeInvalid):         0,
			string(GradeUnresolved):      0,
			string(GradeUnreachable):     0,
			string(GradeRespondingError): 0,
			string(GradePublic):          0,
		},
		Priority: make([]string, 0),
		Results:  results,
	}
	for _, result := range results {
		report.Counts[string(result.Grade)]++
		if result.UnusualSegment || len(result.Tags) > 0 {
			report.Priority = append(report.Priority, result.Domain)
		}
	}
	return report
}

// TooManyDomainsMessage 返回越限说明。Skill 和 HTTP 接口共用这一句，
// 免得两处各写一份、上限改了只改一处。limit 由调用方按 Prober.DomainLimit()
// 传进来：这个上限可以配，说明里写的必须是真正生效的那个值。
func TooManyDomainsMessage(limit int) string {
	return fmt.Sprintf("domains exceeds the limit of %d per call", limit)
}
