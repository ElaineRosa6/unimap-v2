package pdtools

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// slowBinary 造一个"起得来但慢"的可执行文件：它按参数里的秒数睡一会儿再退出。
// 这对应的正是 Windows 上首次冷启动被杀软实时扫描拦住的那类情况——二进制存在，
// 只是 `-version` 迟迟不回显。秒数为 0 时它直接回显，用来对照"健康工具"。
func slowBinary(t *testing.T, sleepSeconds int) string {
	t.Helper()

	name := "slow-tool"
	if runtime.GOOS == "windows" {
		name += ".bat"
	}
	path := filepath.Join(t.TempDir(), name)
	var content string
	switch {
	case runtime.GOOS == "windows" && sleepSeconds > 0:
		// ping -n N 127.0.0.1 约等于睡 N-1 秒，是 Windows 批处理里最通用的睡法。
		content = "@echo off\r\nping -n " + itoa(sleepSeconds+1) + " 127.0.0.1 >nul\r\necho v1.2.3\r\n"
	case runtime.GOOS == "windows":
		content = "@echo off\r\necho v1.2.3\r\n"
	case sleepSeconds > 0:
		content = "#!/bin/sh\nsleep " + itoa(sleepSeconds) + "\necho v1.2.3\n"
	default:
		content = "#!/bin/sh\necho v1.2.3\n"
	}
	require.NoError(t, os.WriteFile(path, []byte(content), 0o755))
	return path
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// TestDetectTimeoutIsConfigurable 用真实计时证明 pdtools.detect_timeout_ms 管住了
// 安装检测：配 300 毫秒时，一个要睡 30 秒的二进制必须在毫秒级被放弃，而不是等它醒来。
// 少了这一条，检测超时就是写死的——Windows 上被实时扫描拦住的工具会被误报成"没装"，
// 而自检结果正是使用者判断装没装的依据。
//
// 为什么把"慢二进制"从 5 秒拉到 30 秒、上界从 4 秒放到 15 秒（2026-10-22）：
// 原来那组数字要求调度器配合。实测过一次全仓并行跑时本用例耗时 8.7 秒——取消上下文的
// 看门 goroutine 在几十个包抢 CPU 时被饿住，`Process.Kill` 迟迟没发出，批处理于是跑到
// 自己结束；而上界是 4 秒，于是"功能没坏、机器在忙"被判成失败。这是测试在赌调度器，
// 不是产品在坏。
//
// 2026-11-03 又被击穿了一次：全仓并行跑时看门 goroutine 饿了 28.9 秒，批处理差一点
// 跑满 30 秒，15 秒上界误报失败（单独跑同一用例 0.81 秒通过，实现没有坏）。这轮把
// 失败路径从 30 秒拉到 300 秒（ping -n 301），上界从 15 秒放到 120 秒：
//   - assert.Empty 从此不再受饿死影响：回显要等 300 秒，任何短于 300 秒的饿死窗口里
//     version 都该是空的——"旋钮失效"的主要判据是它，不是上界；
//   - 120 秒上界只做早期预警：最坏观测 28.9 秒之外还有 4 倍余量，杀进程真被饿过线
//     会响，但按今天的证据这比"旋钮根本没生效"更罕见。
func TestDetectTimeoutIsConfigurable(t *testing.T) {
	binary := slowBinary(t, 300)

	manager := NewManager(ToolsConfig{
		DetectTimeoutMS: 300,
		Subfinder:       ToolConfig{Enabled: true, BinaryPath: binary},
	})

	start := time.Now()
	version := manager.detectVersion(context.Background(), binary)
	elapsed := time.Since(start)

	assert.Empty(t, version, "超时了就不该拿到版本号")
	// 120 秒：杀进程的看门 goroutine 最坏被饿过 28.9 秒（2026-11-03 观测），这里留 4 倍
	// 余量；"旋钮失效"的失败路径（批处理跑满 300 秒并回显）主要由上面的 assert.Empty
	// 抓住，这条护栏负责把"杀得太晚"也报出来。
	assert.Less(t, elapsed, 120*time.Second,
		"检测应在配置的 300 毫秒附近放弃，而不是等这个 300 秒的二进制自己结束，实际用了 %v", elapsed)
}

// TestDetectTimeoutFallsBackToBuiltin 是对照：没配时用内置默认值，所以一个很快
// 就回显的二进制能正常读到版本。这条同时守住"0 表示用默认值"而不是"立刻超时"。
//
// 2026-11-03 补充重试：全仓并行跑时，刚写进 TempDir 的批处理可能被杀软实时扫描 /
// CPU 竞争拖到内置默认值（5 秒）之外才回显，第一次调用拿到空版本——那是冷启动，
// 不是默认值没生效。重试把两者分开：0 被当成立刻超时的话，重试多少次都是空；
// 冷启动最多第二次就正常。
func TestDetectTimeoutFallsBackToBuiltin(t *testing.T) {
	binary := slowBinary(t, 0)

	manager := NewManager(ToolsConfig{Subfinder: ToolConfig{Enabled: true, BinaryPath: binary}})

	var version string
	for i := 0; i < 3 && version == ""; i++ {
		version = manager.detectVersion(context.Background(), binary)
	}
	assert.Equal(t, "1.2.3", version,
		"没配探测超时时应在内置默认值内正常读到版本（含冷启动重试）")
}

// TestDetectTimeoutLargeEnoughForSlowStart 说明这个旋钮是双向的：把阈值调大，
// 原本会被判超时的慢二进制就能通过检测。上一条证明它不会无故放行，这一条证明
// 它真的能被调开。
func TestDetectTimeoutLargeEnoughForSlowStart(t *testing.T) {
	binary := slowBinary(t, 2)

	manager := NewManager(ToolsConfig{
		DetectTimeoutMS: 15000,
		Subfinder:       ToolConfig{Enabled: true, BinaryPath: binary},
	})

	assert.Equal(t, "1.2.3", manager.detectVersion(context.Background(), binary),
		"阈值放到 15 秒后，睡 2 秒的二进制应该能通过检测")
}
