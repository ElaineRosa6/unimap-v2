package engine

import "testing"

func TestParseZoomEyeQuota(t *testing.T) {
	tests := []struct {
		name string
		body string
		want float64
	}{
		{name: "current response", body: `{"code":60000,"plan":"developer","resources":{"search":10000},"quota_info":{"remain_total_quota":321}}`, want: 321},
		{name: "legacy response", body: `{"plan":{"resources":45}}`, want: 45},
		{name: "zero balance", body: `{"code":60000,"plan":"free","quota_info":{"remain_total_quota":0}}`, want: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseZoomEyeQuota([]byte(tc.body))
			if err != nil {
				t.Fatalf("parseZoomEyeQuota() error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("parseZoomEyeQuota() = %v, want %v", got, tc.want)
			}
		})
	}
}
