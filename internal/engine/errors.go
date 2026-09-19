package engine

import "errors"

var (
	ErrAdapterNotFound      = errors.New("engine adapter not found")
	ErrAuthenticationFailed = errors.New("authentication failed")
	ErrQuotaExceeded        = errors.New("quota exceeded")
	ErrSearchFailed         = errors.New("search execution failed")
	ErrInvalidQuery         = errors.New("invalid query syntax")
	// ErrNoUsableCredential 表示这台引擎现在没有任何可用凭据：池子里每个成员
	// 都在冷却，或池子本身是空的。它说的是"暂时没有可用的凭据"，不是"这台
	// 引擎不存在"，也不是"上游拒绝了这次请求"。跨通道回退把它当成值得换一条
	// 通道的证据：API Key 全在冷却，浏览器登录态仍然可能能问。
	ErrNoUsableCredential = errors.New("no usable credential")
)
