//go:build !windows

package verifier

import "syscall"

// errConnectionRefused 是"对端明确拒绝"（RST）在这套平台上的错误值。
const errConnectionRefused = syscall.ECONNREFUSED
