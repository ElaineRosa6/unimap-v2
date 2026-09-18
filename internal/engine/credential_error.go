package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
)

// CredentialFailureKind says what a failed call proved about the credential
// that was used. A credential pool rotates members based on this, never on the
// numeric HTTP status alone: 401/403/429 do not mean the same thing at every
// vendor, and a shared account limit cannot be escaped by trying every key in
// turn. Classification therefore belongs to the adapter, which knows how its
// upstream reports the difference.
type CredentialFailureKind string

const (
	// FailureInvalidCredential: the upstream rejected this key, token or cookie
	// set (HTTP 401, or an explicit "invalid key"/"授权失败" business error).
	// Another pool member may still work.
	FailureInvalidCredential CredentialFailureKind = "invalid_credential"
	// FailureForbidden: the credential is recognised but this account may not
	// make the call at all (403, IP allowlist, plan/permission restriction).
	// Rotating keys does not help, so rotation must not be attempted.
	FailureForbidden CredentialFailureKind = "forbidden"
	// FailureRateLimited: the upstream is throttling this caller (429, or an
	// explicit frequency/quota-limit business error). Another member may help,
	// but an account- or organisation-wide limit would be hit by every member,
	// which is why one logical operation has a bounded attempt budget instead of
	// walking the whole pool.
	FailureRateLimited CredentialFailureKind = "rate_limited"
	// FailureQuotaExhausted: the credential is valid and permitted, but has no
	// balance left. Another member may help.
	FailureQuotaExhausted CredentialFailureKind = "quota_exhausted"
	// FailureUpstream: the upstream itself failed (5xx, business error, garbage
	// response). Nothing about the credential is proven, so the pool keeps the
	// current member.
	FailureUpstream CredentialFailureKind = "upstream_error"
	// FailureNetwork: the call never reached a verdict (dial/TLS/read error).
	// Also tells nothing about the credential.
	FailureNetwork CredentialFailureKind = "network_error"
)

// CredentialError is a classified engine failure. It keeps the original cause
// wrapped so callers that only care about the transport error keep working.
type CredentialError struct {
	Engine string
	Kind   CredentialFailureKind
	// Status is the HTTP status when there was one, otherwise 0. Adapters whose
	// upstream reports its own error code put that code here when it follows the
	// HTTP meaning; otherwise the code belongs in Message.
	Status int
	// CredentialID names the pool slot this failure belongs to. It is empty for
	// adapters used outside a pool, and filled in by the pool when it attributes
	// a failure to a specific member.
	CredentialID string
	Message      string
	cause        error
}

func (e *CredentialError) Error() string {
	if e == nil {
		return ""
	}
	detail := strings.TrimSpace(e.Message)
	if detail == "" && e.cause != nil {
		detail = e.cause.Error()
	}
	where := e.Engine
	if e.CredentialID != "" {
		where = fmt.Sprintf("%s[%s]", e.Engine, e.CredentialID)
	}
	prefix := fmt.Sprintf("%s: %s", where, e.Kind)
	if e.Status > 0 {
		prefix = fmt.Sprintf("%s (http %d)", prefix, e.Status)
	}
	if detail == "" {
		return prefix
	}
	return prefix + ": " + detail
}

func (e *CredentialError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

// AnotherMemberMayHelp reports whether the pool is allowed to try a different
// credential. Permission, upstream and network failures say nothing about the
// other members, so they are not retried with someone else's key.
func (e *CredentialError) AnotherMemberMayHelp() bool {
	if e == nil {
		return false
	}
	switch e.Kind {
	case FailureInvalidCredential, FailureRateLimited, FailureQuotaExhausted:
		return true
	default:
		return false
	}
}

// Attribute returns a copy of the failure naming the pool slot that produced it.
// The copy keeps the original as the wrapped cause, so errors.Is/errors.As still
// answer the same questions.
func (e *CredentialError) Attribute(credentialID string) *CredentialError {
	if e == nil {
		return nil
	}
	attributed := *e
	if attributed.CredentialID == "" {
		attributed.CredentialID = credentialID
	}
	return &attributed
}

// SearchFailure classifies a failed search/quota call from the HTTP status when
// the upstream gave one, and from the upstream's own message otherwise.
func SearchFailure(engineName string, status int, message string, cause error) *CredentialError {
	kind := classifyHTTPStatus(status)
	if kind == FailureUpstream {
		// 状态码本身说明不了凭据的问题（包括"没有状态码"和"其他 4xx"）时，
		// 才看上游自己写的话。反过来不成立：状态码已经给出结论时，不用一句
		// 含糊的 errmsg 去推翻它。
		if byMessage := classifyBusinessMessage(message); byMessage != FailureUpstream {
			kind = byMessage
		} else if status == 0 && cause != nil && strings.TrimSpace(message) == "" {
			// 只有传输错误，没有状态码、没有上游的话：拨号/TLS/读取失败证明
			// 不了任何关于凭据的事情。
			kind = FailureNetwork
		}
	}
	return &CredentialError{Engine: engineName, Kind: kind, Status: status, Message: message, cause: cause}
}

// BusinessFailure classifies an upstream that reports failure inside a
// success-shaped response (FOFA answers HTTP 200 with {"error": true,
// "errmsg": "..."}). Such a response carries no status to classify from, so the
// message decides; a message with no known marker stays "upstream_error" and
// does not cause a key rotation.
func BusinessFailure(engineName, message string) *CredentialError {
	return SearchFailureWithKind(engineName, classifyBusinessMessage(message), 0, message, nil)
}

// SearchFailureWithKind is SearchFailure for adapters whose upstream does not
// follow the common status meaning (for example a vendor that answers 200 with
// an error code, or reports a stale cookie as 403 rather than 401).
func SearchFailureWithKind(engineName string, kind CredentialFailureKind, status int, message string, cause error) *CredentialError {
	return &CredentialError{Engine: engineName, Kind: kind, Status: status, Message: message, cause: cause}
}

// statusFromCode keeps a vendor's own error numbering out of the HTTP status
// space. Hunter answers code=1001 and ZoomEye code=60101 for failures that are
// not HTTP statuses at all; classifying those as if they were would invent a
// verdict the upstream never gave. Codes inside the HTTP range pass through,
// everything else becomes 0 and is decided by the message.
func statusFromCode(code int) int {
	if code >= 400 && code <= 599 {
		return code
	}
	return 0
}

// classifyHTTPStatus maps a status code to the credential verdict it implies.
// Adapters override it where their upstream disagrees with these meanings.
func classifyHTTPStatus(status int) CredentialFailureKind {
	switch {
	case status == 401 || status == 407:
		return FailureInvalidCredential
	case status == 403:
		return FailureForbidden
	case status == 402:
		// "Payment Required": 额度用尽，换一个还有余额的成员是有效动作。
		return FailureQuotaExhausted
	case status == 408 || status == 425 || status == 429:
		return FailureRateLimited
	case status >= 500:
		return FailureUpstream
	case status == 0:
		return FailureUpstream
	default:
		// Other 4xx: the request was rejected, which is not evidence about the
		// key. Treated as an upstream problem so the pool does not rotate.
		return FailureUpstream
	}
}

// businessMessageMarkers is a last-resort heuristic for upstreams that answer a
// success-shaped response with an error string and no machine-readable code. It
// only fires on these explicit markers; anything else stays "upstream_error" and
// does not cause a key rotation. Adapters that can read a real code should not
// rely on it.
var businessMessageMarkers = []struct {
	kind    CredentialFailureKind
	markers []string
}{
	{FailureInvalidCredential, []string{
		"invalid key", "invalid api key", "invalid apikey", "invalid token", "invalid email",
		"key is invalid", "apikey is invalid", "unauthorized", "authentication failed",
		"key无效", "key 无效", "无效的key", "无效的 key", "无效key", "token无效", "token 无效",
		"apikey无效", "apikey 无效", "未授权", "认证失败", "授权失败", "鉴权失败",
		"登录失效", "登录已失效", "请重新登录",
	}},
	{FailureForbidden, []string{
		"permission denied", "no permission", "not authorized", "insufficient permission",
		"forbidden", "权限不足", "无权限", "权限不够", "没有权限",
	}},
	{FailureRateLimited, []string{
		"rate limit", "too many requests", "too frequent", "frequency limit",
		"请求过于频繁", "请求频率", "频率超出", "限流", "访问过于频繁",
	}},
	{FailureQuotaExhausted, []string{
		"insufficient balance", "quota exceeded", "no balance", "insufficient quota",
		"额度不足", "余额不足", "积分不足", "次数不足", "额度已用完", "配额不足",
	}},
}

func classifyBusinessMessage(message string) CredentialFailureKind {
	lowered := strings.ToLower(strings.TrimSpace(message))
	if lowered == "" {
		return FailureUpstream
	}
	for _, group := range businessMessageMarkers {
		for _, marker := range group.markers {
			if strings.Contains(lowered, strings.ToLower(marker)) {
				return group.kind
			}
		}
	}
	return FailureUpstream
}

// ClassifyCredentialFailure returns the classified form of err, or nil when err
// carries no credential verdict (including cancellation, which describes the
// run rather than the credential). Callers use nil to mean "keep the original
// error and do not rotate".
func ClassifyCredentialFailure(engineName string, err error) *CredentialError {
	if err == nil {
		return nil
	}
	var classified *CredentialError
	if errors.As(err, &classified) {
		return classified
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return &CredentialError{Engine: engineName, Kind: FailureNetwork, cause: err}
	}
	return &CredentialError{Engine: engineName, Kind: FailureUpstream, cause: err}
}
