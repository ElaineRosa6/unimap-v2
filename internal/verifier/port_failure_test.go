package verifier

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
)

// stubTimeout 是 net.Error 的超时形态，用来覆盖没有真实网络也能触发的分支。
type stubTimeout struct{}

func (stubTimeout) Error() string   { return "i/o timeout" }
func (stubTimeout) Timeout() bool   { return true }
func (stubTimeout) Temporary() bool { return true }

// F8 回归：只有对端明确拒绝（RST）才证明端口关闭。取消、超时、不可达都只是
// "这次没探出结论"，旧代码把它们全部写成 closed/0.9。
func TestFailureEvidenceOnlyCallsARefusedDialClosed(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cancel()
	expiredCtx, expire := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer expire()

	tests := []struct {
		name        string
		ctx         context.Context
		err         error
		wantStatus  PortStatus
		wantCurrent string
		wantChanged bool
	}{
		{"caller canceled", canceledCtx, errors.New("dial tcp 127.0.0.1:80: operation was canceled"), StatusUnknown, "canceled", false},
		{"deadline exceeded", expiredCtx, context.DeadlineExceeded, StatusFiltered, "timeout", false},
		{"silent dial timeout", context.Background(), stubTimeout{}, StatusFiltered, "timeout", false},
		{"connection refused", context.Background(), fmt.Errorf("dial tcp 127.0.0.1:80: %w", errConnectionRefused), StatusClosed, "closed", true},
		{"network unreachable", context.Background(), &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("network is unreachable")}, StatusUnknown, "unreachable", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			evidence := failureEvidence(tc.ctx, tc.err)

			require.NotNil(t, evidence)
			assert.Equal(t, string(tc.wantStatus), evidence.Status)
			assert.Equal(t, tc.wantCurrent, evidence.CurrentStatus)
			assert.Equal(t, tc.wantChanged, evidence.StatusChanged)
			if tc.wantStatus != StatusClosed {
				assert.NotEqual(t, string(StatusClosed), evidence.Status, "没有拒绝证据就不能报 closed")
			}
		})
	}
}

// 真实连接：监听后立刻关闭，端口拒绝连接，这是唯一可以判 closed 的情形。
func TestVerifyReportsRefusedLoopbackAsClosed(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())

	asset := &model.Asset{IP: "127.0.0.1", Port: port}
	verified := NewPortVerifier(WithAllowPrivateIP(true)).Verify(context.Background(), asset)

	require.NotNil(t, verified.Verification)
	assert.Equal(t, string(StatusClosed), verified.Verification.Status)
	assert.Equal(t, 0.9, verified.Verification.Confidence)
}

// 取消上下文曾经被写成"端口已关闭"，这是验证器没有资格下的结论。
func TestVerifyReportsCancellationAsUnknownNotClosed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	asset := &model.Asset{IP: "127.0.0.1", Port: 1}
	verified := NewPortVerifier().Verify(ctx, asset)

	require.NotNil(t, verified.Verification)
	assert.Equal(t, string(StatusUnknown), verified.Verification.Status)
	assert.Equal(t, "canceled", verified.Verification.CurrentStatus)
	assert.Zero(t, verified.Verification.Confidence)
	assert.False(t, verified.Verification.StatusChanged)
}

// 被静默丢包或没有路由的地址说明不了端口状态；无论落在哪个分类，都不能是
// closed。这里不假设具体分类，只钉住"不得伪证"这条底线。
func TestVerifyNeverReportsAnUnanswerableAddressAsClosed(t *testing.T) {
	verifier := NewPortVerifier(func(v *PortVerifier) { v.ConnectTimeout = 300 * time.Millisecond })

	asset := &model.Asset{IP: "192.0.2.1", Port: 443}
	verified := verifier.Verify(context.Background(), asset)

	require.NotNil(t, verified.Verification)
	assert.NotEqual(t, string(StatusClosed), verified.Verification.Status)
	assert.False(t, verified.Verification.StatusChanged)
}

func TestVerifyBlocksPrivateAndMetadataIPsByDefault(t *testing.T) {
	v := NewPortVerifier()
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "0.0.0.1", "198.18.0.1", "240.0.0.1", "::1", "fc00::1"} {
		res := v.Verify(context.Background(), &model.Asset{IP: ip, Port: 80})
		require.NotNil(t, res.Verification)
		assert.Equal(t, string(StatusUnknown), res.Verification.Status)
		assert.Equal(t, "blocked_private_ip", res.Verification.CurrentStatus)
	}
}

func TestVerifyBatchZeroConcurrencyDoesNotDeadlock(t *testing.T) {
	v := NewPortVerifier(WithOptions(Options{Concurrency: 0, RateLimit: time.Millisecond}))
	v.Concurrency = 0
	results := v.VerifyBatch(context.Background(), []*model.Asset{{IP: "127.0.0.1", Port: 80}})
	require.Len(t, results, 1)
	assert.Equal(t, "blocked_private_ip", results[0].Verification.CurrentStatus)
}

func TestVerifyEmptyIPLabeledInvalidNotPrivate(t *testing.T) {
	v := NewPortVerifier(WithAllowPrivateIP(true))
	res := v.Verify(context.Background(), &model.Asset{Host: "domain-only.example.com"})
	require.NotNil(t, res.Verification)
	assert.Equal(t, "invalid_ip", res.Verification.CurrentStatus)
}
