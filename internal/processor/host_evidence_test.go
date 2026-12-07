package processor

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
)

// F7 回归：domain-only 记录没有 IP，旧的 {IP, Port} 去重键会把它们全部折叠成
// {"", 0}，第二条开始被静默吞掉。
func TestDomainOnlyRecordsAreNotMergedIntoEachOther(t *testing.T) {
	p := NewResultProcessor()

	processed := p.Process([]*EngineRawResult{{
		Engine: "zoomeye",
		Assets: []model.UnifiedAsset{
			{Host: "a.example.test", Protocol: "http"},
			{Host: "b.example.test", Protocol: "http"},
		},
	}})

	require.Len(t, processed, 2, "两个不同域名是两条记录，不是一条")
	assert.Equal(t, "a.example.test", processed[0].Host)
	assert.Equal(t, "b.example.test", processed[1].Host)
}

func TestDomainOnlyRecordsFromTheSameHostStillDeduplicate(t *testing.T) {
	p := NewResultProcessor()

	processed := p.Process([]*EngineRawResult{
		{Engine: "fofa", Assets: []model.UnifiedAsset{{Host: "A.Example.test", Protocol: "http"}}},
		{Engine: "hunter", Assets: []model.UnifiedAsset{{Host: "a.example.test", Protocol: "http"}}},
	})

	require.Len(t, processed, 1)
	assert.Equal(t, 2, processed[0].SourceCount)
	assert.ElementsMatch(t, []string{"fofa", "hunter"}, processed[0].Sources)
}

// 只有 URL 的记录用 URL 的 hostname 参与去重，否则它会又落到 {"", 0} 上。
func TestUrlOnlyRecordSharesTheKeyOfItsHost(t *testing.T) {
	p := NewResultProcessor()

	processed := p.Process([]*EngineRawResult{
		{Engine: "fofa", Assets: []model.UnifiedAsset{{URL: "https://C.Example.test/login"}}},
		{Engine: "hunter", Assets: []model.UnifiedAsset{{Host: "c.example.test"}}},
	})

	require.Len(t, processed, 1)
	assert.Equal(t, 2, processed[0].SourceCount)
}

// 同 IP:port 合并成一条是有意为之，但每个 hostname 及其来源必须留下来，否则
// 实体扩展拿不到"这个端点上有哪些域名"。
func TestSharedEndpointKeepsEveryHostAndItsSource(t *testing.T) {
	p := NewResultProcessor()

	processed := p.Process([]*EngineRawResult{
		{Engine: "fofa", Assets: []model.UnifiedAsset{{IP: "192.0.2.10", Port: 443, Host: "a.example.test"}}},
		{Engine: "hunter", Assets: []model.UnifiedAsset{{IP: "192.0.2.10", Port: 443, Host: "b.example.test"}}},
	})

	require.Len(t, processed, 1)
	assert.Equal(t, []HostEvidence{
		{Host: "a.example.test", Sources: []string{"fofa"}},
		{Host: "b.example.test", Sources: []string{"hunter"}},
	}, processed[0].Hosts)
}

func TestSingleHostEndpointNeedsNoHostEvidence(t *testing.T) {
	p := NewResultProcessor()

	processed := p.Process([]*EngineRawResult{
		{Engine: "fofa", Assets: []model.UnifiedAsset{{IP: "192.0.2.10", Port: 443, Host: "a.example.test"}}},
		{Engine: "hunter", Assets: []model.UnifiedAsset{{IP: "192.0.2.10", Port: 443, Host: "a.example.test"}}},
	})

	require.Len(t, processed, 1)
	assert.Nil(t, processed[0].Hosts, "只有一个 hostname 时它已经在 Host 字段里，不重复输出")
}

// 端口验证的写回必须用同一套键，否则 domain-only 资产的验证结果会丢。
func TestMarkVerifiedMatchesDomainOnlyKeys(t *testing.T) {
	p := NewResultProcessor()
	processed := p.Process([]*EngineRawResult{{
		Engine: "zoomeye",
		Assets: []model.UnifiedAsset{
			{Host: "a.example.test"},
			{Host: "b.example.test"},
		},
	}})
	require.Len(t, processed, 2)

	p.MarkVerified(processed, map[AssetKey]bool{{Host: "a.example.test"}: true})

	assert.True(t, processed[0].Verified)
	assert.False(t, processed[1].Verified)
}
