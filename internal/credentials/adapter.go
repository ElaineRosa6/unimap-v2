package credentials

import (
	"strings"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

// BuildAdapter 按槽位内容建出引擎适配器。
//
// 这里没有第二条认证通道：Cookie 槽位建的就是原本那几种 Cookie 适配器，API Key
// 槽位建的就是原本那几种 API 适配器。池子只负责在它们之间按失败分类选择，不改
// 写各引擎自己的认证实现。
func BuildAdapter(record Record, baseURLs map[string]string) (engine.EngineAdapter, error) {
	name := normalizeEngine(record.Engine)
	baseURL := strings.TrimSpace(baseURLs[name])
	if record.Method == "cookie" {
		switch name {
		case "fofa":
			return engine.NewFofaAdapterWithCookie(record.Cookies), nil
		case "hunter":
			return engine.NewHunterAdapterWithCookie(record.Cookies), nil
		case "quake":
			return engine.NewQuakeAdapterWithCookie(record.Cookies), nil
		case "zoomeye":
			return engine.NewZoomEyeAdapterWithCookie(record.Cookies), nil
		case "shodan":
			// Shodan 没有网页版会话可以复用，Cookie 认证对它不成立。
			return nil, invalid("shodan does not support cookie authentication")
		default:
			return nil, invalid("unsupported engine %q", name)
		}
	}
	switch name {
	case "fofa":
		return engine.NewFofaAdapterWithBaseURL(record.APIKey, record.Email, baseURL), nil
	case "hunter":
		return engine.NewHunterAdapter(record.APIKey), nil
	case "quake":
		return engine.NewQuakeAdapter(record.APIKey), nil
	case "zoomeye":
		return engine.NewZoomEyeAdapter(record.APIKey), nil
	case "shodan":
		return engine.NewShodanAdapter(record.APIKey), nil
	default:
		return nil, invalid("unsupported engine %q", name)
	}
}

// EmptyAdapter 返回一台引擎在没有可用凭据时的适配器。
//
// 它照常注册：调用方需要在引擎列表和 /auth/status 里看到这台引擎存在，只是
// IsAuthenticated() 为 false。用 Null Object 代替注册，会让"没配 Key"看起来像
// "这台引擎不存在"。
func EmptyAdapter(engineName string, baseURLs map[string]string) engine.EngineAdapter {
	adapter, _ := BuildAdapter(Record{Engine: engineName, Method: "api_key"}, baseURLs)
	return adapter
}
