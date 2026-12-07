package v2

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
)

// newCompanyHandler 装一个指向假上游的 handler：协议细节由 internal/fengniao 的用例
// 覆盖，这里只验证 HTTP 层把上游判定映射成了哪个状态码。
func newCompanyHandler(t *testing.T, upstream http.HandlerFunc) *Handler {
	t.Helper()
	server := httptest.NewServer(upstream)
	t.Cleanup(server.Close)
	handler := NewHandler(nil, nil)
	handler.SetFengniaoClient(fengniao.NewClient(fengniao.Config{
		Enabled: true,
		BaseURL: server.URL,
		Keys:    []fengniao.Key{{ID: "fengniao#test", APIKey: "secret"}},
		Timeout: 5 * time.Second,
	}))
	return handler
}

// postCompanyQuery 直接调 handler：路由注册由 router 的用例覆盖，这里要的是判定映射。
func postCompanyQuery(t *testing.T, handler *Handler, body string) (*httptest.ResponseRecorder, map[string]interface{}) {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/v2/company/query", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	handler.handleCompanyQuery(recorder, request)

	var decoded map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("响应不是 JSON：%v（%s）", err, recorder.Body.String())
	}
	return recorder, decoded
}

func TestCompanyQueryEndpointReturnsDimensionData(t *testing.T) {
	handler := newCompanyHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/skills/dataDimension" {
			t.Errorf("路径不符：%s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":20000,"msg":"成功","data":{"apiData":[{"shaName":"甲","fundedRatio":"60%"}],"totalCount":1},"success":true}`))
	})

	recorder, decoded := postCompanyQuery(t, handler, `{"entid":"757HLcSHedY","dimension":"B2"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("状态码应为 200，实际 %d（%s）", recorder.Code, recorder.Body.String())
	}
	data, ok := decoded["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("响应应带 data 信封：%s", recorder.Body.String())
	}
	if data["outcome"] != "ok" || data["dimension"] != "B2" {
		t.Errorf("判定与维度不符：%v", data)
	}
	if records, _ := data["records"].([]interface{}); len(records) != 1 {
		t.Errorf("记录数应为 1：%v", data["records"])
	}
}

// TestCompanyQueryEndpointAcceptsDueDiligencePlan 说明接口与技能走同一条路径：
// dimension=due_diligence（尽调）一次查完方案里的所有维度。
func TestCompanyQueryEndpointAcceptsDueDiligencePlan(t *testing.T) {
	handler := newCompanyHandler(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/skills/searchHint" {
			_, _ = w.Write([]byte(`{"code":20000,"msg":"成功","data":[{"entid":"757HLcSHedY","entName":"腾讯云计算（北京）有限责任公司"}],"success":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":20000,"msg":"成功","data":{"apiData":[{"entName":"腾讯云计算（北京）有限责任公司"}],"totalCount":1},"success":true}`))
	})

	recorder, decoded := postCompanyQuery(t, handler, `{"company":"腾讯云计算（北京）有限责任公司","dimension":"due_diligence"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("状态码应为 200，实际 %d（%s）", recorder.Code, recorder.Body.String())
	}
	data, _ := decoded["data"].(map[string]interface{})
	if data["group"] != "profile" || data["dimension"] != fengniao.ProfileDueDiligence {
		t.Fatalf("方案查询应标出 profile 与方案 id：%v", data)
	}
	dimensions, _ := data["dimensions"].([]interface{})
	if len(dimensions) != 11 {
		t.Errorf("方案应带回 11 个维度，实际 %d", len(dimensions))
	}
}

func TestCompanyQueryEndpointRejectsUnknownDimension(t *testing.T) {
	handler := newCompanyHandler(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("参数不合法时不该请求上游")
	})

	recorder, decoded := postCompanyQuery(t, handler, `{"company":"腾讯","dimension":"Z9"}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("状态码应为 400，实际 %d（%s）", recorder.Code, recorder.Body.String())
	}
	if decoded["error"] == nil && decoded["code"] == nil {
		t.Errorf("错误响应要带 code：%s", recorder.Body.String())
	}
}

// TestCompanyQueryEndpointMapsQuotaExhaustionToBadGateway 说明"额度用尽"不能被压成
// "查不到"：它要带 outcome 回到调用方，让人知道是额度问题而不是这家公司没有数据。
func TestCompanyQueryEndpointMapsQuotaExhaustionToBadGateway(t *testing.T) {
	handler := newCompanyHandler(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":9999,"msg":"访问已达上限","data":null,"success":false}`))
	})

	recorder, decoded := postCompanyQuery(t, handler, `{"entid":"757HLcSHedY","dimension":"B1"}`)
	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("状态码应为 502，实际 %d（%s）", recorder.Code, recorder.Body.String())
	}
	encoded, _ := json.Marshal(decoded)
	if !strings.Contains(string(encoded), string(fengniao.OutcomeQuotaExhausted)) {
		t.Errorf("错误详情应带 outcome=quota_exhausted：%s", encoded)
	}
}

func TestCompanyQueryEndpointSaysWhenNotConfigured(t *testing.T) {
	handler := NewHandler(nil, nil)
	recorder, _ := postCompanyQuery(t, handler, `{"company":"腾讯","dimension":"B1"}`)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("未配置时应回 503，实际 %d", recorder.Code)
	}
}
