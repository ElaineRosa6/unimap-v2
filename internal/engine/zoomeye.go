package engine

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/go-resty/resty/v2"
	"github.com/unimap-icp-hunter/project/internal/model"
)

// ZoomEyeAdapter is the ZoomEye engine adapter for v2.0
type ZoomEyeAdapter struct {
	meta    EngineMeta
	apiKey  string
	baseURL string
	client  *resty.Client
	authed  bool
}

// NewZoomEyeAdapter creates a new ZoomEye adapter
func NewZoomEyeAdapter(apiKey string) *ZoomEyeAdapter {
	return &ZoomEyeAdapter{
		meta: EngineMeta{
			Name:       "zoomeye",
			Type:       EngineTypeBoth,
			AuthMethod: AuthMethodAPIKey,
			QuerySyntax: `Supports: ip, port, service, os, app, device, type, city, country, timestamp, etc.
Examples: ip:"1.2.3.4", port:80, service:http, app:"nginx", country:"CN"`,
			RateLimit: RateLimitConfig{
				QPS:             3,
				RequestsPerMinute: 30,
				RequestsPerDay:  5000,
			},
			CostModel: CostModel{
				CostPerQuery: 2.0,
				CostPerAsset: 0.2,
				FreeQuota:    50,
			},
			Enabled: true,
		},
		apiKey:  apiKey,
		baseURL: "https://api.zoomeye.org",
		client: resty.New().
			SetTimeout(30 * time.Second).
			SetHeader("API-KEY", apiKey),
		authed: apiKey != "",
	}
}

func (z *ZoomEyeAdapter) Meta() EngineMeta {
	return z.meta
}

func (z *ZoomEyeAdapter) Authenticate(ctx context.Context) error {
	if z.apiKey == "" {
		return ErrAuthenticationFailed
	}
	z.authed = true
	return nil
}

func (z *ZoomEyeAdapter) Search(ctx context.Context, req *model.SearchRequest) (*model.SearchResult, error) {
	if !z.authed {
		return nil, ErrAuthenticationFailed
	}

	var resp struct {
		Total   int `json:"total"`
		Matches []struct {
			Geoinfo struct {
				Country struct {
					Names struct {
						EN string `json:"en"`
						ZH string `json:"zh-CN"`
					} `json:"names"`
				} `json:"country"`
				City    string `json:"city"`
				Lon     float64 `json:"lon"`
				Lat     float64 `json:"lat"`
			} `json:"geoinfo"`
			IP          string   `json:"ip"`
			Portinfo    struct {
				Port     int      `json:"port"`
				Protocol string   `json:"protocol"`
				Service  string   `json:"service"`
				Banner   string   `json:"banner"`
				Title    string   `json:"title"`
				HTTP     string   `json:"http"`
				Hostname string   `json:"hostname"`
				Vuln     []string `json:"vuln"`
			} `json:"portinfo"`
			Timestamp string `json:"timestamp"`
		} `json:"matches"`
	}

	httpReq := z.client.R().
		SetContext(ctx).
		SetQueryParam("query", req.Query).
		SetQueryParam("page", "1").
		SetQueryParam("type", "host").
		SetResult(&resp)

	httpResp, err := httpReq.Get(z.baseURL + "/host/search")
	if err != nil {
		return nil, fmt.Errorf("zoomeye api request failed: %w", err)
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, fmt.Errorf("zoomeye api returned status %d", httpResp.StatusCode())
	}

	assets := make([]*model.Asset, 0, len(resp.Matches))
	for _, r := range resp.Matches {
		asset := &model.Asset{
			ID:       fmt.Sprintf("zoomeye_%s_%d", r.IP, r.Portinfo.Port),
			IP:       r.IP,
			Port:     r.Portinfo.Port,
			Protocol: r.Portinfo.Protocol,
			Title:    r.Portinfo.Title,
			Server:   r.Portinfo.Service,
			Banner:   r.Portinfo.Banner,
			Host:     r.Portinfo.Hostname,
			Source:   "zoomeye",
			Sources:  []string{"zoomeye"},
			Extra: map[string]interface{}{
				"country": r.Geoinfo.Country.Names.EN,
				"city":    r.Geoinfo.City,
				"lat":     r.Geoinfo.Lat,
				"lon":     r.Geoinfo.Lon,
				"vuln":    r.Portinfo.Vuln,
				"timestamp": r.Timestamp,
			},
		}
		assets = append(assets, asset)
	}

	return &model.SearchResult{
		Assets: assets,
		Total:  resp.Total,
		Stats: &model.SearchStats{
			EnginesUsed:   []string{"zoomeye"},
			Channel:       "api",
			VerifiedCount: 0,
			AliveCount:    len(assets),
		},
		QuotaConsumed: map[string]float64{
			"zoomeye": float64(len(assets)) * z.meta.CostModel.CostPerAsset,
		},
	}, nil
}

func (z *ZoomEyeAdapter) GetSearchURL(req *model.SearchRequest) string {
	return fmt.Sprintf("https://www.zoomeye.org/searchResult?q=%s", req.Query)
}

func (z *ZoomEyeAdapter) ParseResult(raw interface{}) ([]*model.Asset, error) {
	return nil, nil
}

func (z *ZoomEyeAdapter) GetQuota(ctx context.Context) (*QuotaStatus, error) {
	if !z.authed {
		return &QuotaStatus{
			Engine:        "zoomeye",
			HasAPIKey:     false,
			IsBrowserLogged: false,
		}, nil
	}

	var resp struct {
		Plan struct {
			Resources int `json:"resources"`
		} `json:"plan"`
	}

	_, err := z.client.R().
		SetContext(ctx).
		SetResult(&resp).
		Get(z.baseURL + "/resources-info")

	if err != nil {
		return nil, err
	}

	return &QuotaStatus{
		Engine:        "zoomeye",
		HasAPIKey:     true,
		APIKeyBalance: float64(resp.Plan.Resources),
		IsBrowserLogged: false,
		LastCheckTime: time.Now(),
	}, nil
}

func (z *ZoomEyeAdapter) IsAuthenticated() bool {
	return z.authed
}
