package engine

import (
	"strings"
	"unicode/utf8"
)

const (
	// AssetBodyLimit 是单条资产保留的 HTTP 正文上限。正文用于人工核对和指纹辅助，
	// 不是完整网页归档；超过这一长度的内容没有额外价值，却会显著放大响应体。
	AssetBodyLimit = 4096
	// AssetBannerLimit 是 Banner 的统一上限。上游的抓包文本、响应头和
	// service.data 都可能非常长，各适配器分别截断会漂成不同口径。
	AssetBannerLimit = 4096
)

// ExtraBodyTruncatedKey / ExtraBannerTruncatedKey 标记"这段文本是被截断的样本，
// 不是全文"。读取方（AI 或人）要把截断样本当全文引用是读侧的真实风险——页面
// 声明、业务性质判断都可能因结尾缺失而读偏——所以截断必须显式说出来。
const (
	ExtraBodyTruncatedKey   = "body_truncated"
	ExtraBannerTruncatedKey = "banner_truncated"
)

// truncateAssetBody 把正文压到 AssetBodyLimit 字节以内，并保证结果仍是合法
// UTF-8。先去掉首尾空白；截断点若落在多字节字符中间，就退回该字符起点。
// 第二个返回值说明是否真的发生了截断：适配器把它写进 Extra 的
// body_truncated，空值不写。
func truncateAssetBody(body string) (string, bool) {
	return truncateUTF8Text(body, AssetBodyLimit)
}

// truncateAssetBanner 与正文共用同一套 UTF-8 安全截断，只保留首尾紧邻的空白
// 收口；Banner 里的换行和缩进是协议原文的一部分，不能在中间改写。第二个
// 返回值见 truncateAssetBody。
func truncateAssetBanner(banner string) (string, bool) {
	return truncateUTF8Text(banner, AssetBannerLimit)
}

func truncateUTF8Text(text string, limit int) (string, bool) {
	text = strings.TrimSpace(text)
	if limit <= 0 || len(text) <= limit {
		return text, false
	}
	cut := limit
	// 只在截断边界最多回退 utf8.UTFMax-1（3）字节，避免切半一个合法的多字节 UTF-8
	// 字符；不要用整串 utf8.ValidString 循环回退，否则正文前部若含 GBK 或二进制
	// 字节，会把整段正文清空并退化为 O(N^2)。
	for back := 0; back < utf8.UTFMax && cut > 0; back++ {
		start := cut - back
		if utf8.RuneStart(text[start]) {
			r, size := utf8.DecodeRuneInString(text[start:])
			if r != utf8.RuneError || size != 1 {
				if start+size > cut {
					cut = start
				}
			}
			break
		}
	}
	return text[:cut], true
}
