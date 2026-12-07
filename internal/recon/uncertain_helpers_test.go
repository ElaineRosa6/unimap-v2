package recon

import "strings"

// uncertainText 把不确定项的 Detail 按分隔符拼起来，给既有的文案断言用。
// 新断言请直接检查 Uncertainty 的 Kind / Count / Sample 字段——那才是这次
// 结构化的本意，Detail 只是给人读的补充。
func uncertainText(entries []Uncertainty, sep string) string {
	return strings.Join(uncertainDetails(entries), sep)
}

func uncertainDetails(entries []Uncertainty) []string {
	parts := make([]string, 0, len(entries))
	for _, entry := range entries {
		parts = append(parts, entry.Detail)
	}
	return parts
}
