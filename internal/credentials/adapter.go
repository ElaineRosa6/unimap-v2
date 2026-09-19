package credentials

import (
	"strings"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

// BuildAdapter 按槽位内容建出引擎适配器。
//
// 空间搜索引擎只有 API Key 一条通道：Cookie/浏览器登录态通道已按决议从这五台
// 引擎上移除，池子只负责在同一个引擎的多把 Key 之间按失败分类选择，不改写各引擎
// 自己的认证实现。
func BuildAdapter(record Record, baseURLs map[string]string) (engine.EngineAdapter, error) {
	name := normalizeEngine(record.Engine)
	baseURL := strings.TrimSpace(baseURLs[name])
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
