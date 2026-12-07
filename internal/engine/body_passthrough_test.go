package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func getAssetExtra(t *testing.T, extra map[string]interface{}, key string) string {
	t.Helper()
	value, _ := extra[key].(string)
	return value
}

func TestHunterBodyPrefersWebBodyAndKeepsBanner(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "code": 200,
		  "message": "success",
		  "data": {"total": 2, "arr": [
		    {"ip":"203.0.113.10","port":443,"domain":"a.example.com",
		     "banner":"HTTP/1.1 200 OK","web_body":"<html>web body</html>",
		     "body":"top body","web":{"body":"nested body"}},
		    {"ip":"203.0.113.11","port":80,"domain":"b.example.com",
		     "body":"top body only","web":{"body":"nested body"}}
		  ]}
		}`))
	}))
	defer server.Close()

	adapter := NewHunterAdapterWithBaseURL("test-key", server.URL)
	result, err := adapter.Search(context.Background(), `domain="example.com"`, SearchOptions{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, result.Assets, 2)

	assert.Equal(t, "<html>web body</html>", getAssetExtra(t, result.Assets[0].Extra, "body"))
	assert.Equal(t, "HTTP/1.1 200 OK", result.Assets[0].Banner)
	assert.Equal(t, "top body only", getAssetExtra(t, result.Assets[1].Extra, "body"),
		"没有 web_body 时按 body > web.body 取")
}

func TestQuakeBodyPrefersHTTPBodyAndKeepsServiceBanner(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "code": 0, "message": "success", "data": [
		    {"ip":"203.0.113.10","port":443,"service":{"name":"https",
		     "banner":"service banner","response":"service response",
		     "http":{"title":"A","body":"http body"}}},
		    {"ip":"203.0.113.11","port":80,"response":"record response",
		     "service":{"name":"http","response":"service response"}},
		    {"ip":"203.0.113.12","port":8080,"response":"record response only"}
		  ]
		}`))
	}))
	defer server.Close()

	adapter := NewQuakeAdapter("test-key")
	adapter.baseURL = server.URL
	result, err := adapter.Search(context.Background(), `domain="example.com"`, SearchOptions{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, result.Assets, 3)

	assert.Equal(t, "http body", getAssetExtra(t, result.Assets[0].Extra, "body"))
	assert.Equal(t, "service banner", result.Assets[0].Banner)
	assert.Equal(t, "service response", getAssetExtra(t, result.Assets[1].Extra, "body"))
	assert.Equal(t, "record response only", getAssetExtra(t, result.Assets[2].Extra, "body"))
}

func TestZoomEyeBodyPrefersPortInfoHTTPBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "code": 60000, "message": "", "total": 2, "data": [
		    {"ip":"203.0.113.10","port":443,"portinfo":{"http":{"body":"http body"},"body":"legacy body"}},
		    {"ip":"203.0.113.11","port":80,"portinfo":{"body":"legacy body only"}}
		  ]
		}`))
	}))
	defer server.Close()

	adapter := NewZoomEyeAdapter("test-key")
	adapter.baseURL = server.URL
	result, err := adapter.Search(context.Background(), `domain="example.com"`, SearchOptions{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, result.Assets, 2)

	assert.Equal(t, "http body", getAssetExtra(t, result.Assets[0].Extra, "body"))
	assert.Equal(t, "legacy body only", getAssetExtra(t, result.Assets[1].Extra, "body"))
}

func TestShodanBodyComesFromHTTPHTMLAndBannerFromData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "total": 1,
		  "matches": [{
		    "ip_str":"203.0.113.10","port":443,"transport":"tcp",
		    "hostnames":["a.example.com"],"domain":"example.com",
		    "data":"SSH-2.0-OpenSSH_9.8",
		    "http":{"title":"A","server":"nginx","status_code":200,"html":"<html>shodan body</html>"}
		  }]
		}`))
	}))
	defer server.Close()

	adapter := NewShodanAdapter("test-key")
	adapter.baseURL = server.URL
	result, err := adapter.Search(context.Background(), `hostname:a.example.com`, SearchOptions{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, result.Assets, 1)

	assert.Equal(t, "<html>shodan body</html>", getAssetExtra(t, result.Assets[0].Extra, "body"))
	assert.Equal(t, "SSH-2.0-OpenSSH_9.8", result.Assets[0].Banner)
}

func TestDayDayMapBodyPriorityAndEmptyBody(t *testing.T) {
	upstream := &dayDayMapUpstream{body: `{
	  "code":200,"msg":"ok","data":{"list":[
	    {"ip":"203.0.113.10","port":443,"body":"top body","web_body":"web body","web":{"body":"nested body"}},
	    {"ip":"203.0.113.11","port":80,"web_body":"web body","web":{"body":"nested body"}},
	    {"ip":"203.0.113.12","port":8080,"web":{"body":"nested body"}},
	    {"ip":"203.0.113.13","port":8443,"body":"   "}
	  ],"total":4}}
	`}
	adapter := newDayDayMapUpstream(t, upstream)

	result, err := adapter.Search(context.Background(), `ip="203.0.113.10"`, SearchOptions{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, result.Assets, 4)

	assert.Equal(t, "top body", getAssetExtra(t, result.Assets[0].Extra, "body"))
	assert.Equal(t, "web body", getAssetExtra(t, result.Assets[1].Extra, "body"))
	assert.Equal(t, "nested body", getAssetExtra(t, result.Assets[2].Extra, "body"))
	_, present := result.Assets[3].Extra["body"]
	assert.False(t, present, "空正文不能写成 Extra[body]")
}

func TestCensysBodyAndBannerTolerateNullableAndPartialHTTP(t *testing.T) {
	tests := []struct {
		name       string
		httpValue  string
		wantBody   string
		wantBanner string
	}{
		{
			name:       "null http",
			httpValue:  `null`,
			wantBody:   "",
			wantBanner: "",
		},
		{
			name:       "empty http object",
			httpValue:  `{}`,
			wantBody:   "",
			wantBanner: "",
		},
		{
			name:       "body and status reason",
			httpValue:  `{"body":"<html>censys body</html>","protocol":"HTTP/1.1","status_code":200,"status_reason":"OK","headers":{"Content-Type":{"headers":["text/html"]}}}`,
			wantBody:   "<html>censys body</html>",
			wantBanner: "HTTP/1.1 200 OK\r\nContent-Type: text/html",
		},
		{
			name:       "status only",
			httpValue:  `{"status_code":200,"status_reason":"OK"}`,
			wantBody:   "",
			wantBanner: "HTTP 200 OK",
		},
		{
			name:       "headers only",
			httpValue:  `{"headers":{"Server":{"headers":["nginx"]}}}`,
			wantBody:   "",
			wantBanner: "Server: nginx",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"code":200,"result":{"resource":{"ip":"203.0.113.10","services":[
			  {"port":443,"transport_protocol":"tcp","service_name":"HTTPS","endpoints":[
			    {"ip":"203.0.113.10","port":443,"protocol":"HTTPS","http":` + tc.httpValue + `}
			  ]}
			]}}}`
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()

			adapter := NewCensysAdapterWithBaseURL("test-key", server.URL)
			result, err := adapter.Lookup(context.Background(), "203.0.113.10")
			require.NoError(t, err)
			require.Len(t, result.Assets, 1)

			assert.Equal(t, tc.wantBody, getAssetExtra(t, result.Assets[0].Extra, "body"))
			assert.Equal(t, tc.wantBanner, result.Assets[0].Banner)
		})
	}
}

func TestFOFABodyIsIgnoredWhenEmptyAndBannerFallsBackToHeader(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fields := strings.Split(r.URL.Query().Get("fields"), ",")
		fixtures := []map[string]string{
			{
				"ip": "203.0.113.10", "port": "443", "protocol": "https",
				"host": "a.example.com", "title": "A", "server": "nginx",
				"header": "HTTP/1.1 200 OK", "country_name": "CN", "region": "BJ",
				"city": "BJ", "body": "<html>fofa body</html>", "icon_hash": "icon",
				"cert": "cert",
			},
			{
				"ip": "203.0.113.11", "port": "80", "protocol": "http",
				"host": "b.example.com", "title": "B", "server": "Apache",
				"header": "HTTP/1.1 200 OK", "country_name": "CN", "region": "BJ",
				"city": "BJ", "body": " ", "icon_hash": "icon2", "cert": "cert2",
			},
		}
		// 测试响应按当前请求的 fields 顺序回列，模拟 FOFA 的列序契约。
		rows := make([][]string, 0, len(fixtures))
		for _, fixture := range fixtures {
			row := make([]string, len(fields))
			for index, field := range fields {
				row[index] = fixture[field]
			}
			rows = append(rows, row)
		}
		payload, _ := json.Marshal(map[string]interface{}{
			"error": false, "errmsg": "", "size": len(rows), "results": rows,
		})
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
	require.NoError(t, adapter.Authenticate(context.Background()))
	result, err := adapter.Search(context.Background(), `domain="example.com"`, SearchOptions{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, result.Assets, 2)

	assert.Equal(t, "<html>fofa body</html>", getAssetExtra(t, result.Assets[0].Extra, "body"))
	assert.Equal(t, "HTTP/1.1 200 OK", result.Assets[0].Banner)
	_, present := result.Assets[1].Extra["body"]
	assert.False(t, present, "只有空白的正文不能写成 Extra[body]")
	assert.Equal(t, "HTTP/1.1 200 OK", result.Assets[1].Banner)
}

// TestTruncationFlagsMarkOversizedBodyAndBanner 截断必须显式说出来：正文与 Banner
// 超过上限被截成样本时，Extra 里要有 body_truncated / banner_truncated——读取方
// （AI）把截断样本当全文引用是读侧的真实风险；未截断的资产不得带标记。
func TestTruncationFlagsMarkOversizedBodyAndBanner(t *testing.T) {
	bigBody := strings.Repeat("正", AssetBodyLimit+64)
	bigBanner := "HTTP/1.1 200 OK\r\n" + strings.Repeat("头", AssetBannerLimit)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "code": 0, "message": "success", "data": [
		    {"ip":"203.0.113.10","port":443,"service":{"name":"https",
		     "banner":` + quoteJSON(bigBanner) + `,"http":{"title":"A","body":` + quoteJSON(bigBody) + `}}},
		    {"ip":"203.0.113.11","port":80,"service":{"name":"http",
		     "banner":"short banner","http":{"title":"B","body":"short body"}}}
		  ]
		}`))
	}))
	defer server.Close()

	adapter := NewQuakeAdapter("test-key")
	adapter.baseURL = server.URL
	result, err := adapter.Search(context.Background(), `domain="example.com"`, SearchOptions{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, result.Assets, 2)

	body, _ := getAssetExtra(t, result.Assets[0].Extra, "body"), result.Assets[0].Extra["body_truncated"]
	assert.LessOrEqual(t, len(body), AssetBodyLimit)
	assert.Equal(t, true, result.Assets[0].Extra[ExtraBodyTruncatedKey], "截断的正文必须带标记")
	assert.Equal(t, true, result.Assets[0].Extra[ExtraBannerTruncatedKey], "截断的 Banner 必须带标记")

	assert.Equal(t, "short body", getAssetExtra(t, result.Assets[1].Extra, "body"))
	_, bodyFlag := result.Assets[1].Extra[ExtraBodyTruncatedKey]
	assert.False(t, bodyFlag, "没截断就不打标记")
	_, bannerFlag := result.Assets[1].Extra[ExtraBannerTruncatedKey]
	assert.False(t, bannerFlag)
}

// quoteJSON 把字符串编成 JSON 字符串字面量，让超长 fixture 能嵌进报文模板。
func quoteJSON(text string) string {
	encoded, err := json.Marshal(text)
	if err != nil {
		return `""`
	}
	return string(encoded)
}
