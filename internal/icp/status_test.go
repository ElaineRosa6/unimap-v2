package icp

import (
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/health"
	"github.com/stretchr/testify/assert"
)

func TestStatusDistinguishesDisabledMissingInvalidAndConfigured(t *testing.T) {
	cases := []struct {
		name       string
		config     Config
		wantState  health.State
		wantUsable bool
	}{
		{"disabled", Config{Enabled: false}, health.StateDisabled, false},
		{"enabled without base url", Config{Enabled: true}, health.StateMissingDependency, false},
		{"non http scheme", Config{Enabled: true, BaseURL: "ftp://icp.example.com"}, health.StateError, false},
		{"blank base url", Config{Enabled: true, BaseURL: "   "}, health.StateMissingDependency, false},
		{"configured", Config{Enabled: true, BaseURL: "http://127.0.0.1:16181/"}, health.StateUnverified, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status := NewClient(tc.config).Status()
			assert.Equal(t, tc.wantState, status.State)
			assert.Equal(t, tc.wantUsable, status.Usable())
			assert.NotEmpty(t, status.Detail)
		})
	}
}

func TestStatusOnNilClientIsErrorNotUsable(t *testing.T) {
	var client *Client

	status := client.Status()

	assert.Equal(t, health.StateError, status.State)
	assert.False(t, status.Usable())
}

// Status 必须是纯本地判断。这里指向一个必然拒绝连接的地址：如果将来有人给
// Status 加上上游探测，状态会变成 error，这个用例就会失败。
func TestStatusDoesNotProbeUpstream(t *testing.T) {
	status := NewClient(Config{Enabled: true, BaseURL: "http://127.0.0.1:1"}).Status()

	assert.Equal(t, health.StateUnverified, status.State)
	assert.True(t, status.Usable())
}
