//go:build integration

package icp_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 真机验证"一分钟不超过 20 次查询"：这是对上游的承诺，不是内部字段。
//
// 它默认不跑（integration 标签），跑起来会对真实 ICP_Query 发 22 次请求，大约
// 需要 70 秒。配置路径由 UNIMAP_LIVE_CONFIG 指定，默认 configs/config.yaml
// （该文件不入库，本用例只读它建客户端，不打印任何凭据）。
//
// 判据是滑动窗口本身，而不是"总用时"：任意连续 60 秒里最多 20 次发车。客户端
// 的最小间隔（默认 1 秒）远快于这个速率，所以窗口上限必须自己把第 21 次拦到
// 第 1 次满 60 秒之后——退避只会让请求更慢，不会破坏这条不变量。
func TestLiveICPPacingKeepsTwentyRequestsPerMinute(t *testing.T) {
	path := os.Getenv("UNIMAP_LIVE_CONFIG")
	if path == "" {
		path = filepath.Join("..", "..", "configs", "config.yaml")
	}
	if _, err := os.Stat(path); err != nil {
		t.Skipf("没有真实配置 %s，跳过真机用例（设 UNIMAP_LIVE_CONFIG 指向含 icp.base_url 的配置）", path)
	}
	manager := config.NewManager(path)
	if err := manager.Load(); err != nil {
		t.Skipf("读取真实配置失败，跳过真机用例: %v", err)
	}
	client := skillruntime.BuildICPClient(manager.GetConfig())
	if !client.IsEnabled() {
		t.Skip("配置里 icp.enabled 不是 true 或 base_url 为空，跳过真机用例")
	}

	keyword := os.Getenv("UNIMAP_LIVE_ICP_KEYWORD")
	if keyword == "" {
		keyword = "深圳市腾讯计算机系统有限公司"
	}
	const requests = 22

	// 用调用前后的时间戳夹住每一次请求：客户端自己的账本（UpstreamDepartures）给出
	// 发车时刻，两者一起说明"发车被推到了什么时候"。
	started := make([]time.Time, 0, requests)
	finished := make([]time.Time, 0, requests)
	for index := 0; index < requests; index++ {
		begin := time.Now()
		started = append(started, begin)
		result, err := client.Search(context.Background(), keyword, []string{"web"}, 1, icp.MaxPageSize)
		if err != nil {
			t.Fatalf("第 %d 次查询失败: %v", index+1, err)
		}
		end := time.Now()
		finished = append(finished, end)
		if len(result.Groups) == 0 {
			t.Fatalf("第 %d 次查询没有任何类型分组", index+1)
		}
		ledger := client.UpstreamDepartures()
		if len(ledger) > icp.DefaultMaxPerMinute {
			t.Errorf("账本里有 %d 次发车，超过每分钟上限 %d", len(ledger), icp.DefaultMaxPerMinute)
		}
		t.Logf("request %2d started +%6.2fs finished +%6.2fs ledger=%2d outcome=%s rows=%d total=%d",
			index+1, begin.Sub(started[0]).Seconds(), end.Sub(started[0]).Seconds(), len(ledger),
			result.Groups[0].Outcome, len(result.Groups[0].Results), result.Groups[0].Total)
	}

	// 窗口上限的直接推论：第 21 次请求不可能在第 1 次之后的 60 秒内完成。没有这道
	// 上限时，最小间隔 1 秒会让它在 21 秒左右就结束——这正是这条判据能分辨的差别。
	require.Greater(t, len(finished), icp.DefaultMaxPerMinute, "用例至少要有 21 次请求才谈得上窗口")
	elapsed := finished[icp.DefaultMaxPerMinute].Sub(started[0])
	assert.GreaterOrEqual(t, elapsed, icp.RateWindow,
		"第 %d 次请求在第 1 次之后 %v 就完成了：一分钟里超过了 %d 次",
		icp.DefaultMaxPerMinute+1, elapsed.Round(time.Millisecond), icp.DefaultMaxPerMinute)

	ledger := client.UpstreamDepartures()
	assert.Len(t, ledger, icp.DefaultMaxPerMinute, "窗口填满之后账本会一直保持在上限条数")
	t.Logf("observed %d requests over %v（平均 %v/次）", requests,
		finished[len(finished)-1].Sub(started[0]).Round(time.Millisecond),
		(finished[len(finished)-1].Sub(started[0]) / time.Duration(requests-1)).Round(time.Millisecond))
}
