//go:build windows

package verifier

import "syscall"

// errConnectionRefused 是 Winsock 的 WSAECONNREFUSED(10061)，也就是 Windows 上
// 对端明确拒绝 TCP 连接时真实返回的错误码。Go 在 Windows 上把
// syscall.ECONNREFUSED 定义成一个合成的 POSIX 风格错误码（APPLICATION_ERROR
// 偏移），既不等于 10061，errors.Is 也不会替我们换算，所以这里必须写实际值，
// 否则 Windows 上真实的"端口已关闭"会被读成"未知"。
const errConnectionRefused = syscall.Errno(10061)
