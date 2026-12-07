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
//
// httpOpts 是这一台引擎自己的 HTTP 选项（当前是 timeout）。它在这里生效而不是等
// 注册表下发进程级选项：超时是每引擎一个值，而 UA 与重试次数是全进程一份，两条
// 路的下发时机不同。只有真的带超时时才应用，免得一次空选项把 UA 与重试提前钉在
// 默认值上。
func BuildAdapter(record Record, baseURLs map[string]string, httpOpts engine.HTTPOptions) (engine.EngineAdapter, error) {
	name := normalizeEngine(record.Engine)
	baseURL := strings.TrimSpace(baseURLs[name])
	var adapter engine.EngineAdapter
	switch name {
	case "fofa":
		adapter = engine.NewFofaAdapterWithBaseURL(record.APIKey, record.Email, baseURL)
	case "hunter":
		adapter = engine.NewHunterAdapterWithBaseURL(record.APIKey, baseURL)
	case "quake":
		adapter = engine.NewQuakeAdapterWithBaseURL(record.APIKey, baseURL)
	case "zoomeye":
		adapter = engine.NewZoomEyeAdapterWithBaseURL(record.APIKey, baseURL)
	case "shodan":
		adapter = engine.NewShodanAdapterWithBaseURL(record.APIKey, baseURL)
	case "censys":
		adapter = engine.NewCensysAdapterWithBaseURL(record.APIKey, baseURL)
	case "daydaymap":
		adapter = engine.NewDayDayMapAdapterWithBaseURL(record.APIKey, baseURL)
	default:
		return nil, invalid("unsupported engine %q", name)
	}
	if httpOpts.Timeout > 0 {
		engine.ApplyHTTPOptions(adapter, httpOpts)
	}
	return adapter, nil
}

// EmptyAdapter 返回一台引擎在没有可用凭据时的适配器。
//
// 它照常注册：调用方需要在引擎列表和 /auth/status 里看到这台引擎存在，只是
// IsAuthenticated() 为 false。用 Null Object 代替注册，会让"没配 Key"看起来像
// "这台引擎不存在"。
func EmptyAdapter(engineName string, baseURLs map[string]string, httpOpts engine.HTTPOptions) engine.EngineAdapter {
	adapter, _ := BuildAdapter(Record{Engine: engineName, Method: "api_key"}, baseURLs, httpOpts)
	return adapter
}
