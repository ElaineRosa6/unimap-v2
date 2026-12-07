// Package hostinfo 承载"宿主是谁、声明了哪些能力"这一层信息。
//
// 唯一的来源是 MCP 客户端在 initialize 时提供的 clientInfo 与客户端能力：服务端
// 只有在会话里才读得到，所以用 context 值传递，不做全局状态。拿不到就是拿不到——
// 调用方必须据此标 unverified，不许猜。
package hostinfo

import "context"

// Info 是一次 MCP 会话告诉我们的宿主信息。每个字段都可能缺省：客户端可以不报
// clientInfo，也可以不声明任何能力。
type Info struct {
	// Session 为 true 表示这次调用确实来自 MCP 会话（服务端从请求上读到了会话）。
	// 为 false 时其余字段没有意义——那不是一个"什么都不会"的宿主，而是"看不见宿主"。
	Session         bool
	ClientName      string
	ClientTitle     string
	ClientVersion   string
	ProtocolVersion string
	// Roots / Sampling / Elicitation 是客户端在 initialize 里声明的能力。
	Roots       bool
	Sampling    bool
	Elicitation bool
	// Experimental 是客户端声明的非标准能力名，按字典序。
	Experimental []string
	// Extensions 是客户端声明的扩展标识（{vendor}/{name}），按字典序。
	Extensions []string
}

// Describe 把客户端身份压成一行，供自检报告直接引用。没有任何身份信息时返回空串，
// 让调用方自己决定怎么措辞，而不是在这里编一个 "unknown"。
func (i Info) Describe() string {
	switch {
	case i.ClientName == "" && i.ClientVersion == "":
		return ""
	case i.ClientVersion == "":
		return i.ClientName
	default:
		return i.ClientName + " " + i.ClientVersion
	}
}

type contextKey struct{}

// With 把宿主信息挂到 context 上。只有 MCP 传输层会调用它。
func With(ctx context.Context, info Info) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, contextKey{}, info)
}

// From 取回宿主信息；不在 MCP 会话里时返回零值（Session == false）。
func From(ctx context.Context) Info {
	if ctx == nil {
		return Info{}
	}
	info, _ := ctx.Value(contextKey{}).(Info)
	return info
}
