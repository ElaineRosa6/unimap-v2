package engine

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"time"

	"github.com/go-resty/resty/v2"
	"github.com/unimap-icp-hunter/project/internal/model"
)

// HunterAdapter is the Hunter engine adapter for v2.0
type HunterAdapter struct {
	meta    EngineMeta
	apiKey  string
	baseURL string
	client  *resty.Client
	authed  bool
}

// NewHunterAdapter creates a new Hunter adapter
func NewHunterAdapter(apiKey string) *HunterAdapter {
	return &HunterAdapter{
		meta: EngineMeta{
			Name:       "hunter",
			Type:       EngineTypeBoth,
			AuthMethod: AuthMethodAPIKey,
			QuerySyntax: `Supports: ip, port, protocol, country, city, header, server, cert, domain, title, body, status_code, etc.
Examples: ip.ip="1.2.3.4", port=80, title="login", country.code="CN"`,
			RateLimit: RateLimitConfig{
				QPS:             5,
				RequestsPerMinute: 60,
				RequestsPerDay:  20000,
			},
			CostModel: CostModel{
				CostPerQuery: 0.5,
				CostPerAsset: 0.05,
				FreeQuota:    500,
			},
			Enabled: true,
		},
		apiKey:  apiKey,
		baseURL: "https://hunter.qianxin.com/openApi",
		client:  resty.New().SetTimeout(30 * time.Second),
		authed:  apiKey != "",
	}
}

func (h *HunterAdapter) Meta() EngineMeta {
	return h.meta
}

func (h *HunterAdapter) Authenticate(ctx context.Context) error {
	if h.apiKey == "" {
		return ErrAuthenticationFailed
	}
	h.authed = true
	return nil
}

func (h *HunterAdapter) Search(ctx context.Context, req *model.SearchRequest) (*model.SearchResult, error) {
	if !h.authed {
		return nil, ErrAuthenticationFailed
	}

	queryBase64 := base64.StdEncoding.EncodeToString([]byte(req.Query))

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Total     int `json:"total"`
			Arr       []struct {
				URL           string `json:"url"`
				IP            string `json:"ip"`
				Port          int    `json:"port"`
				Protocol      string `json:"protocol"`
				Title         string `json:"title"`
				Company       string `json:"company"`
				Component     string `json:"component"`
				IcpName       string `json:"icp_name"`
				IcpNumber     string `json:"icp_number"`
				Banner        string `json:"banner"`
				Domain        string `json:"domain"`
				Number        string `json:"number"`
				Country       string `json:"country"`
				Province      string `json:"province"`
				City          string `json:"city"`
				UpdatedAt     string `json:"updated_at"`
				IsRisk        string `json:"is_risk"`
				IsRiskProtocol string `json:"is_risk_protocol"`
			} `json:"arr"`
			ConsumeQuota int `json:"consume_quota"`
			RestQuota    int `json:"rest_quota"`
			SyntaxPrompt string `json:"syntax_prompt"`
		} `json:"data"`
	}

	httpReq := h.client.R().
		SetContext(ctx).
		SetQueryParam("search", queryBase64).
		SetQueryParam("api_key", h.apiKey).
		SetQueryParam("page", "1").
		SetQueryParam("page_size", fmt.Sprintf("%d", req.MaxAssets)).
		SetQueryParam("is_web", "3").
		SetResult(&resp)

	httpResp, err := httpReq.Get(h.baseURL + "/search")
	if err != nil {
		return nil, fmt.Errorf("hunter api request failed: %w", err)
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, fmt.Errorf("hunter api returned status %d", httpResp.StatusCode())
	}

	if resp.Code != 200 {
		return nil, fmt.Errorf("hunter api error: %s", resp.Message)
	}

	assets := make([]*model.Asset, 0, len(resp.Data.Arr))
	for _, r := range resp.Data.Arr {
		asset := &model.Asset{
			ID:       fmt.Sprintf("hunter_%s_%d", r.IP, r.Port),
			IP:       r.IP,
			Port:     r.Port,
			Protocol: r.Protocol,
			URL:      r.URL,
			Title:    r.Title,
			Banner:   r.Banner,
			Source:   "hunter",
			Sources:  []string{"hunter"},
			Extra: map[string]interface{}{
				"country":   r.Country,
				"province":  r.Province,
				"city":      r.City,
				"domain":    r.Domain,
				"company":   r.Company,
				"component": r.Component,
				"updated_at": r.UpdatedAt,
			},
		}
		assets = append(assets, asset)
	}

	return &model.SearchResult{
		Assets: assets,
		Total:  resp.Data.Total,
		Stats: &model.SearchStats{
			EnginesUsed:   []string{"hunter"},
			Channel:       "api",
			VerifiedCount: 0,
			AliveCount:    len(assets),
		},
		QuotaConsumed: map[string]float64{
			"hunter": float64(len(assets)) * h.meta.CostModel.CostPerAsset,
		},
	}, nil
}

func (h *HunterAdapter) GetSearchURL(req *model.SearchRequest) string {
	return fmt.Sprintf("https://hunter.qianxin.com/home/search?q=%s", req.Query)
}

func (h *HunterAdapter) ParseResult(raw interface{}) ([]*model.Asset, error) {
	return nil, nil
}

func (h *HunterAdapter) GetQuota(ctx context.Context) (*QuotaStatus, error) {
	if !h.authed {
		return &QuotaStatus{
			Engine:        "hunter",
			HasAPIKey:     false,
			IsBrowserLogged: false,
		}, nil
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			RestQuota int `json:"rest_quota"`
		} `json:"data"`
	}

	_, err := h.client.R().
		SetContext(ctx).
		SetQueryParam("api_key", h.apiKey).
		SetResult(&resp).
		Get(h.baseURL + "/account/quota")

	if err != nil {
		return nil, err
	}

	if resp.Code != 200 {
		return nil, fmt.Errorf("hunter quota query failed: %s", resp.Message)
	}

	return &QuotaStatus{
		Engine:        "hunter",
		HasAPIKey:     true,
		APIKeyBalance: float64(resp.Data.RestQuota),
		IsBrowserLogged: false,
		LastCheckTime: time.Now(),
	}, nil
}

func (h *HunterAdapter) IsAuthenticated() bool {
	return h.authed
}
