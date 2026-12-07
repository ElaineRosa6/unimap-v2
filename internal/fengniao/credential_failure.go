package fengniao

import (
	"context"
	"errors"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

// credentialFailure 把本包的上游判定翻译成引擎层统一的凭据失败分类。
//
// 轮换矩阵因此只有一份：风鸟和空间搜索引擎都只在"这把凭据有问题"时换下一把。
// 返回 nil 表示这个错误没有对凭据做出判断（取消、超时、参数错误、上游故障），
// 调用方据此保持当前槽位。刻意不复用 engine.ClassifyCredentialFailure 的兜底：
// 它的兜底是"上游故障"，会把风尼亚的传输错误错当成可以换 Key 的理由。
func credentialFailure(engineName string, err error) *engine.CredentialError {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	switch OutcomeOf(err) {
	case OutcomeAuthError:
		return engine.SearchFailureWithKind(engineName, engine.FailureInvalidCredential, 0, reasonOf(err), err)
	case OutcomeQuotaExhausted:
		return engine.SearchFailureWithKind(engineName, engine.FailureQuotaExhausted, 0, reasonOf(err), err)
	case OutcomeRateLimited:
		// 风鸟的 429 是账号级的，同账号换 Key 不增额度；标记限流只是为了记住
		// 这段时间别再撞它，不会因此换到下一把。
		return engine.SearchFailureWithKind(engineName, engine.FailureRateLimited, 0, reasonOf(err), err)
	default:
		return nil
	}
}

// reasonOf 取上游错误里那句给人看的原因；没有就退回 Error()。
func reasonOf(err error) string {
	var upstream *UpstreamError
	if errors.As(err, &upstream) && upstream.Reason != "" {
		return upstream.Reason
	}
	return err.Error()
}

// rotateOnRateLimit 说明本集成的限流是不是可以用换 Key 绕开。
//
// 风鸟的日额度按账号算——上游自己的说明就是"同一账号的多把 Key 共用一份日额度"，
// 所以 HTTP 429 也是账号级的：换同账号的另一把 Key 不增额度，只是把同一个拒绝
// 再撞一遍。决定关掉轮换；退避照记，这段时间不会重复撞它。
func rotateOnRateLimit() *bool {
	disabled := false
	return &disabled
}
