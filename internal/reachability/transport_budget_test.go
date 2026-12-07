package reachability

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTransportBudgetDefaultsUnchanged 钉住派生比例在默认 10 秒预算下给出的
// 就是此前写死的 5 秒 / 5 秒 / 8 秒。这条是回归护栏：改比例等于悄悄改默认行为，
// 而默认行为是对外文档里承诺过的"每个域名 10 秒"。
func TestTransportBudgetDefaultsUnchanged(t *testing.T) {
	dial, tls, header := transportBudget(DefaultTimeout)
	assert.Equal(t, 5*time.Second, dial)
	assert.Equal(t, 5*time.Second, tls)
	assert.Equal(t, 8*time.Second, header)
}

// TestTransportBudgetScalesWithTheBudget 是上面那条的意义所在：预算被调大时
// 三个超时必须跟着放宽。否则 reachability.timeout_seconds 调成 60 秒也管不住
// 一个 20 秒才吐响应头的慢服务器——旋钮承诺的事没做到。
func TestTransportBudgetScalesWithTheBudget(t *testing.T) {
	dial, tls, header := transportBudget(60 * time.Second)
	assert.Equal(t, 30*time.Second, dial, "拨号应当拿到预算的一半")
	assert.Equal(t, 30*time.Second, tls)
	assert.Equal(t, 48*time.Second, header, "等响应头要留出余量，不能提前砍掉这次探测")

	assert.Less(t, header, 60*time.Second, "响应头超时必须仍小于总预算，否则预算就没有意义")
}

// TestProberTransportDerivesFromConfiguredTimeout 端到端钉住
// reachability.timeout_seconds：配了 40 秒，探测器手里的传输层就必须按 40 秒
// 派生，而不是还留着 10 秒默认值下算出来的那组数。少了这一条，配置面上那个
// timeout_seconds 对慢网络就是假的。
func TestProberTransportDerivesFromConfiguredTimeout(t *testing.T) {
	prober := NewProber(WithTimeout(40 * time.Second))

	transport, ok := prober.transport.(*http.Transport)
	require.True(t, ok, "默认传输层应当是 *http.Transport")
	assert.Equal(t, 32*time.Second, transport.ResponseHeaderTimeout)
	assert.Equal(t, 20*time.Second, transport.TLSHandshakeTimeout)
	assert.True(t, transport.DisableKeepAlives, "探测不应当复用连接")

	insecure, ok := prober.insecure.(*http.Transport)
	require.True(t, ok, "证书校验失败后的重试传输层也应按同一预算派生")
	assert.Equal(t, 32*time.Second, insecure.ResponseHeaderTimeout)
	assert.Equal(t, 20*time.Second, insecure.TLSHandshakeTimeout)
	require.NotNil(t, insecure.TLSClientConfig)
	assert.True(t, insecure.TLSClientConfig.InsecureSkipVerify)
}

// TestWithTransportStillWins 守住测试替身的注入路径：派生只在装配方没有显式
// 给传输层时发生，注入桩服务的调用方拿到的还是它给的那个。这条同时是回归护栏——
// NewProber 里若无条件重建传输层，注入的桩会被悄悄换回真的网络客户端，
// 于是一堆探测用例开始打真实网络。
func TestWithTransportStillWins(t *testing.T) {
	stub := stubTransport{byURL: map[string]stubResponse{
		"https://stub.example.com/": {status: 200, body: "<html><title>stub</title></html>"},
	}}
	prober := NewProber(WithTimeout(40*time.Second), WithTransport(stub))
	assert.Equal(t, stub, prober.transport, "注入的桩服务必须原样保留")
}

// TestTransportBudgetLeavesRoomAboveMeasuredLatencies 把 2026-10-12 那次真实测量
// 钉成回归数字：github / baidu / cloudflare / stackoverflow 四个站各三次，最慢的
// 一批是建连 1153ms、TLS 握手 1260ms、首字节 1678ms。比例的意义就是让默认预算下
// 的三个子超时都留足余量——网络慢三四倍也不被传输层提前砍掉，否则一次慢连接会被
// 报成"拨号超时"，而调用方看到的失败原因指向一个它没配过的值。
//
// 门槛取 3.5 倍而不是 4 倍：实测 TLS 握手那一项只有 5000/1260 ≈ 3.97 倍余量，把
// 门槛定成 4 会让这条测试永远红着，最后只会被人删掉。定 3.5 既能抓住"余量被明显
// 砍小"，又不假装比实测更宽裕。真实倍数打印在失败信息里，改比例之前先重测。
func TestTransportBudgetLeavesRoomAboveMeasuredLatencies(t *testing.T) {
	const minimumHeadroom = 3.5

	dial, tls, header := transportBudget(DefaultTimeout)

	for _, c := range []struct {
		name     string
		budget   time.Duration
		measured time.Duration
	}{
		{"拨号", dial, 1153 * time.Millisecond},
		{"TLS 握手", tls, 1260 * time.Millisecond},
		{"等响应头", header, 1678 * time.Millisecond},
	} {
		multiple := float64(c.budget) / float64(c.measured)
		assert.Greater(t, multiple, minimumHeadroom,
			"%s超时 %s 只有实测最慢值 %s 的 %.2f 倍余量，低于 %.1f 倍：网络稍慢就会被传输层提前砍掉",
			c.name, c.budget, c.measured, multiple, minimumHeadroom)
	}
}

// TestTransportBudgetKeepsEverySubTimeoutUnderTheBudget 守住另一条约束：每个子
// 超时都必须小于总预算。否则总预算先到期，超出的那个子超时永远轮不到它来失败，
// 等于一段死代码，还会让对外报的失败原因指向一个没配过的值。
func TestTransportBudgetKeepsEverySubTimeoutUnderTheBudget(t *testing.T) {
	for _, budget := range []time.Duration{
		500 * time.Millisecond,
		time.Second,
		10 * time.Second,
		45 * time.Second,
		3 * time.Minute,
	} {
		dial, tls, header := transportBudget(budget)
		assert.Less(t, dial, budget, "预算 %s 下拨号超时不能超过总预算", budget)
		assert.Less(t, tls, budget, "预算 %s 下 TLS 超时不能超过总预算", budget)
		assert.Less(t, header, budget, "预算 %s 下等响应头超时不能超过总预算", budget)
	}
}
