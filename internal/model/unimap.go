package model

// UnifiedAsset 统一资产结构 (用于引擎适配器返回)
type UnifiedAsset struct {
	IP          string                 `json:"ip"`
	Port        int                    `json:"port"`
	Protocol    string                 `json:"protocol"`
	Host        string                 `json:"host"`
	URL         string                 `json:"url"`
	Title       string                 `json:"title"`
	BodySnippet string                 `json:"body_snippet"`
	Server      string                 `json:"server"`
	Headers     map[string]string      `json:"headers"`
	StatusCode  int                    `json:"status_code"`
	CountryCode string                 `json:"country_code"`
	Region      string                 `json:"region"`
	City        string                 `json:"city"`
	ASN         string                 `json:"asn"`
	Org         string                 `json:"org"`
	ISP         string                 `json:"isp"`
	Source      string                 `json:"source"`
	Extra       map[string]interface{} `json:"extra"`
}
