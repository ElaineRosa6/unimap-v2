package processor

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
)

// 模糊关键词查询的置信度档位。
const (
	KeywordConfidenceHigh   = "high"
	KeywordConfidenceMedium = "medium"
	KeywordConfidenceLow    = "low"
)

// 判定的阈值来自自动化信息收集参考包的实测做法（唯一 IP 数 + 标题命中比例），
// 写成常量是为了让文档和代码说的是同一组数。
const (
	keywordHighMinIPs        = 3
	keywordMediumMinIPs      = 2
	keywordHighMinTitleRatio = 0.5
	keywordMediumTitleRatio  = 0.25
)

// KeywordConfidence 是一次模糊关键词查询的置信度判定。
type KeywordConfidence struct {
	Level   string `json:"level"`
	Keyword string `json:"keyword"`
	// UniqueIPs 是结果里不同 IP 的数量。一个 IP 上的"命中"几乎必然是模板页、
	// 默认页或镜像，它说明不了关键词与资产的关联。
	UniqueIPs   int `json:"unique_ips"`
	TotalAssets int `json:"total_assets"`
	// TitleHitRatio 是有标题的结果里标题包含关键词的比例。标题命中说明命中的是
	// 页面主题，比正文里偶然出现要可信。
	TitleHitRatio float64 `json:"title_hit_ratio"`
	Reason        string  `json:"reason"`
}

// AssessKeywordConfidence 评估一次模糊查询（正文、Banner、裸词）的结果值不值得
// 当资产用。
//
// 为什么需要它：参考包实测这类查询的误报率是 70%–99%，同一批结果里出现过 424
// 个全误报 IP。字段类查询可以靠精度分级判断，模糊查询只能靠结果自身的形状判断
// ——唯一 IP 数说明"命中的是不是一堆同款页面"，标题命中比例说明"命中的是不是
// 页面主题"。两个都不达标时它照样返回 low，而不是给一个看起来还行的中间值。
func AssessKeywordConfidence(keyword string, assets []model.UnifiedAsset) KeywordConfidence {
	assessment := KeywordConfidence{
		Keyword:     strings.TrimSpace(keyword),
		TotalAssets: len(assets),
	}
	if len(assets) == 0 {
		assessment.Level = KeywordConfidenceLow
		assessment.Reason = "没有结果：模糊查询的空结果既可能是目标不存在，也可能是关键词被索引切分掉了，不能读成“没有”"
		return assessment
	}

	normalized := strings.ToLower(assessment.Keyword)
	ips := make(map[string]struct{}, len(assets))
	titled := 0
	titleHits := 0
	for _, asset := range assets {
		if ip := strings.TrimSpace(asset.IP); ip != "" {
			ips[ip] = struct{}{}
		}
		title := strings.ToLower(strings.TrimSpace(asset.Title))
		if title == "" {
			continue
		}
		titled++
		if normalized != "" && strings.Contains(title, normalized) {
			titleHits++
		}
	}
	assessment.UniqueIPs = len(ips)
	if titled > 0 {
		assessment.TitleHitRatio = math.Round(float64(titleHits)/float64(titled)*100) / 100
	}

	switch {
	case assessment.UniqueIPs < keywordMediumMinIPs:
		assessment.Level = KeywordConfidenceLow
		assessment.Reason = fmt.Sprintf("只命中 %d 个 IP：模糊搜索里的单点命中通常是模板页、默认页或镜像，不能当成多个资产",
			assessment.UniqueIPs)
	case assessment.UniqueIPs >= keywordHighMinIPs && assessment.TitleHitRatio >= keywordHighMinTitleRatio:
		assessment.Level = KeywordConfidenceHigh
		assessment.Reason = fmt.Sprintf("%d 个 IP 中有 %.0f%% 的标题带关键词：命中的是页面主题，不是正文里的偶然出现",
			assessment.UniqueIPs, assessment.TitleHitRatio*100)
	case assessment.TitleHitRatio >= keywordMediumTitleRatio:
		assessment.Level = KeywordConfidenceMedium
		assessment.Reason = fmt.Sprintf("%d 个 IP 中只有 %.0f%% 的标题带关键词：聚合里有这个关键词，但明细要靠人工逐条确认",
			assessment.UniqueIPs, assessment.TitleHitRatio*100)
	default:
		assessment.Level = KeywordConfidenceLow
		assessment.Reason = fmt.Sprintf("%d 个 IP 里标题命中比例只有 %.0f%%：命中的多半是正文里的偶然出现或同款模板，不能直接当资产",
			assessment.UniqueIPs, assessment.TitleHitRatio*100)
	}
	return assessment
}

// fieldOperatorPattern 匹配"字段名 + 比较符"，也就是把查询限定到某个字段上的写法。
// 五家引擎的比较符不同（= / : / == / != / >），这里只认统一的形状：字段名后面
// 紧跟一个比较符字符。它不锚定在开头，因为 Shodan 用空格并列条件（nginx country:JP）。
var fieldOperatorPattern = regexp.MustCompile(`(^|\s)[A-Za-z_][A-Za-z0-9_.\-]*\s*[:=><!]`)

// IsFuzzyKeywordQuery 判断一条引擎原生查询是不是"模糊关键词"查询：正文、Banner
// 与裸词这类没有字段限定的写法。
//
// 带字段的查询命中的是结构化索引，精度由能力表里的精度分级描述；只有模糊查询
// 需要靠结果形状反推可信度。混合查询（既有字段段又有裸词段）一律按字段查询
// 处理：用一个比例表达两种写法的混合结果，只会把精度差异抹平。
//
// 已知的保守偏差：裸词里自带冒号的写法（例如直接搜 http://...）会被当成字段
// 查询，从而不产出置信度。这个方向是安全的——少给一个结论，好过多给一个看起来
// 可信的结论。
func IsFuzzyKeywordQuery(query string) bool {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return false
	}
	return !fieldOperatorPattern.MatchString(trimmed)
}
