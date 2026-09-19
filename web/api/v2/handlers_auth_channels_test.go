package v2

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/runtime"
	"github.com/gorilla/mux"
)

type authStatusBody struct {
	Data struct {
		Statuses []struct {
			Engine   string                 `json:"engine"`
			Channels []engine.ChannelStatus `json:"channels"`
		} `json:"statuses"`
	} `json:"data"`
}

func decodeAuthStatus(t *testing.T, cfg *config.Config) authStatusBody {
	t.Helper()

	handler := NewHandler(nil, authRouteServerInfo{})
	handler.SetRegistry(runtime.BuildEngineRegistry(cfg))
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v2/auth/status", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var body authStatusBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode response: %v (%s)", err, rec.Body.String())
	}
	if len(body.Data.Statuses) != 1 {
		t.Fatalf("expected one engine status, got %d: %s", len(body.Data.Statuses), rec.Body.String())
	}
	return body
}

// 同时配了 API Key 与浏览器登录态的引擎，要在 /api/v2/auth/status 里报出通道级
// 状态：只给一个 authenticated 布尔值，"没配登录态"和"登录态已失效"长得一样，
// 而后者不会报错、只会让查询持续返回空结果。
func TestAuthStatusReportsChannelLevelState(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.APIKey = "primary-key"
	cfg.Engines.Fofa.Email = "user@example.test"
	cfg.Engines.Fofa.Cookies = []config.Cookie{{Name: "fofa_token", Value: "session", Domain: ".fofa.info"}}

	channels := decodeAuthStatus(t, cfg).Data.Statuses[0].Channels
	if len(channels) != 2 {
		t.Fatalf("expected api and browser channels, got %d: %+v", len(channels), channels)
	}
	if channels[0].Source != engine.SourceAPI || channels[1].Source != engine.SourceBrowser {
		t.Fatalf("unexpected channel sources: %+v", channels)
	}
	if !channels[1].Configured || !channels[1].Authenticated {
		t.Fatalf("browser channel should be configured and locally usable: %+v", channels[1])
	}
	if channels[1].SessionExpired {
		t.Fatalf("session must not be reported expired before any upstream rejection: %+v", channels[1])
	}
}

// 没有浏览器登录态的引擎不该凭空多出 channels：字段缺席就是"只有一条通道"，
// 而不是"有一条没配的通道"。
func TestAuthStatusOmitsChannelsForSingleChannelEngines(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.APIKey = "primary-key"
	cfg.Engines.Fofa.Email = "user@example.test"

	if channels := decodeAuthStatus(t, cfg).Data.Statuses[0].Channels; len(channels) != 0 {
		t.Fatalf("single-channel engine should not report channels: %+v", channels)
	}
}
