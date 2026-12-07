package evidence_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/evidence"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeURL(t *testing.T) {
	cases := map[string]string{
		"HTTPS://Example.COM":                   "https://example.com/",
		"https://example.com":                   "https://example.com/",
		"https://example.com:443/admin":         "https://example.com/admin",
		"http://example.com:80/admin":           "http://example.com/admin",
		"https://example.com:8443/admin":        "https://example.com:8443/admin",
		"https://example.com/login#fragment":    "https://example.com/login",
		"https://example.com/login?a=1":         "https://example.com/login?a=1",
		"https://user:secret@example.com/login": "https://example.com/login",
		"https://example.com./login":            "https://example.com/login",
	}
	for raw, want := range cases {
		t.Run(raw, func(t *testing.T) {
			got, err := evidence.NormalizeURL(raw)
			require.NoError(t, err)
			assert.Equal(t, want, got)
			assert.NotContains(t, got, "secret", "userinfo must never survive normalisation")
		})
	}
	for _, raw := range []string{"", "   ", "example.com/login", "ftp://example.com/x", "https:///nohost"} {
		_, err := evidence.NormalizeURL(raw)
		assert.Errorf(t, err, "%q must be rejected", raw)
	}
}

// 同一批里两次命中同一个地址：两条都要落盘（重复也是证据），但只算一条新线索。
func TestRecordStoresDuplicatesAndCountsOneLead(t *testing.T) {
	store := evidence.NewStore(t.TempDir(), 30, 1000)
	result, err := store.Record(context.Background(), []evidence.Entry{
		{Query: "site:example.com inurl:admin", URL: "https://example.com/admin", Client: "codex/1.0", FoundAt: time.Now()},
		{Query: "site:example.com inurl:signin", URL: "HTTPS://Example.com:443/admin#top", Client: "codex/1.0", FoundAt: time.Now()},
	})
	require.NoError(t, err)

	assert.Equal(t, 2, result.Received)
	assert.Equal(t, 2, result.Stored)
	assert.Equal(t, 1, result.Duplicates)
	assert.Equal(t, 1, result.NewLeads)
	assert.Equal(t, 1, result.KnownLeads)
	assert.Equal(t, evidence.SourceAIClientSearch, result.Source)
	assert.Contains(t, result.Caveat, "not reproducible")
	require.Len(t, result.Leads, 1)
	assert.Equal(t, 2, result.Leads[0].Sightings)
	assert.Equal(t, []string{"site:example.com inurl:admin", "site:example.com inurl:signin"}, result.Leads[0].Queries)
	assert.Equal(t, []string{"codex/1.0"}, result.Leads[0].Clients)

	// 换一次带上限的写入路径：文件里两行，重启后仍然知道这条线索已经存在。
	data, err := os.ReadFile(store.Path())
	require.NoError(t, err)
	assert.Equal(t, 2, strings.Count(strings.TrimSpace(string(data)), "\n")+1)

	again, err := evidence.NewStore(filepath.Dir(store.Path()), 30, 1000).Record(context.Background(), []evidence.Entry{
		{Query: "site:example.com inurl:admin", URL: "https://example.com/admin", FoundAt: time.Now()},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, again.Duplicates)
	assert.Equal(t, 0, again.NewLeads)
	assert.Equal(t, 1, again.KnownLeads)
}

func TestRecordRejectsEntriesWithoutAUsableURLOrQuery(t *testing.T) {
	store := evidence.NewStore(t.TempDir(), 30, 1000)
	result, err := store.Record(context.Background(), []evidence.Entry{
		{Query: "site:example.com inurl:admin"},
		{URL: "https://example.com/admin"},
		{Query: "site:example.com", URL: "not a url"},
		{Query: "site:example.com", URL: "https://ok.example.com/x"},
	})
	require.NoError(t, err)

	assert.Equal(t, 4, result.Received)
	assert.Equal(t, 1, result.Stored)
	assert.Equal(t, 1, result.KnownLeads)
	require.Len(t, result.Rejected, 3)
	assert.Equal(t, 0, result.Rejected[0].Index)
	assert.Contains(t, result.Rejected[0].Reason, "url is empty")
	assert.Equal(t, 1, result.Rejected[1].Index)
	assert.Contains(t, result.Rejected[1].Reason, "query is empty")
	assert.Equal(t, 2, result.Rejected[2].Index)
}

// 没报 found_at 时用入库时间，但必须留下"这是服务端时钟"的痕迹，而不是假装问到了。
func TestRecordWarnsWhenTheClientDidNotReportATime(t *testing.T) {
	store := evidence.NewStore(t.TempDir(), 30, 1000)
	result, err := store.Record(context.Background(), []evidence.Entry{
		{Query: "site:example.com inurl:admin", URL: "https://example.com/admin"},
	})
	require.NoError(t, err)
	require.Len(t, result.Warnings, 1)
	assert.Contains(t, result.Warnings[0].Message, "found_at was not reported")

	data, err := os.ReadFile(store.Path())
	require.NoError(t, err)
	assert.Contains(t, string(data), `"found_at_reported":false`)
}

// 来源与时间可查：每个 URL 的历次查询、客户端与首末时间都要能回读。
func TestLeadsKeepEverySightingTraceable(t *testing.T) {
	store := evidence.NewStore(t.TempDir(), 30, 1000)
	first := time.Date(2026, 9, 19, 10, 0, 0, 0, time.UTC)
	second := first.Add(2 * time.Hour)
	_, err := store.Record(context.Background(), []evidence.Entry{
		{Query: "q1", URL: "https://a.example.com/one", Client: "codex", FoundAt: first, Title: "登录"},
		{Query: "q2", URL: "https://a.example.com/one", Client: "ddg-mcp", FoundAt: second, Title: "登录页"},
		{Query: "q3", URL: "https://b.example.com/two", Client: "codex", FoundAt: first},
	})
	require.NoError(t, err)

	leads, err := store.Leads(context.Background(), 0)
	require.NoError(t, err)
	require.Len(t, leads, 2)
	// 最近命中的排前面。
	assert.Equal(t, "https://a.example.com/one", leads[0].URL)
	assert.Equal(t, 2, leads[0].Sightings)
	assert.Equal(t, []string{"q1", "q2"}, leads[0].Queries)
	assert.Equal(t, []string{"codex", "ddg-mcp"}, leads[0].Clients)
	assert.True(t, leads[0].FirstSeenAt.Equal(first))
	assert.True(t, leads[0].LastSeenAt.Equal(second))
	assert.Equal(t, "登录页", leads[0].Title)
	assert.Equal(t, evidence.SourceAIClientSearch, leads[0].Source)

	limited, err := store.Leads(context.Background(), 1)
	require.NoError(t, err)
	assert.Len(t, limited, 1)
}

// 超过条数上限时重写文件，只留最近的若干条。
func TestStoreCompactsBeyondTheRecordBudget(t *testing.T) {
	store := evidence.NewStore(t.TempDir(), 30, 2)
	for index, host := range []string{"a", "b", "c"} {
		_, err := store.Record(context.Background(), []evidence.Entry{
			{Query: "q", URL: "https://" + host + ".example.com/x", FoundAt: time.Now().Add(time.Duration(index) * time.Minute)},
		})
		require.NoError(t, err)
	}
	data, err := os.ReadFile(store.Path())
	require.NoError(t, err)
	assert.Equal(t, 2, strings.Count(strings.TrimSpace(string(data)), "\n")+1)

	leads, err := store.Leads(context.Background(), 0)
	require.NoError(t, err)
	assert.Len(t, leads, 2)
}

func TestRecordRefusesOversizedBatches(t *testing.T) {
	store := evidence.NewStore(t.TempDir(), 30, 1000)
	entries := make([]evidence.Entry, evidence.DefaultMaxEntriesPerCall+1)
	_, err := store.Record(context.Background(), entries)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at most")
}

// 一行坏数据不该让整份线索库不可用：坏行跳过，好行照常读。
func TestStoreSkipsCorruptLines(t *testing.T) {
	dir := t.TempDir()
	store := evidence.NewStore(dir, 30, 1000)
	_, err := store.Record(context.Background(), []evidence.Entry{
		{Query: "q", URL: "https://a.example.com/one", FoundAt: time.Now()},
	})
	require.NoError(t, err)
	file, err := os.OpenFile(store.Path(), os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = file.WriteString("{not json}\n")
	require.NoError(t, err)
	require.NoError(t, file.Close())

	fresh := evidence.NewStore(dir, 30, 1000)
	leads, err := fresh.Leads(context.Background(), 0)
	require.NoError(t, err)
	assert.Len(t, leads, 1)
}

func TestStoreWithoutADirectoryReportsIt(t *testing.T) {
	store := evidence.NewStore("", 30, 1000)
	_, err := store.Record(context.Background(), []evidence.Entry{{Query: "q", URL: "https://example.com/x"}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no directory")
}

// TestStoreMaxEntriesPerCallIsConfigurable 用真实 Record 证明
// evidence.max_entries_per_call 管得住入库：配 3 时第 4 条必须被整批拒绝。
// 少了这一条，这个上限就是写死的常量——部署想一次多交几条也没有余地。
func TestStoreMaxEntriesPerCallIsConfigurable(t *testing.T) {
	store := evidence.NewStore(t.TempDir(), 0, 0, evidence.WithMaxEntriesPerCall(3))
	require.Equal(t, 3, store.MaxEntriesPerCall())

	entries := []evidence.Entry{
		{Query: "q", URL: "https://example.com/1"},
		{Query: "q", URL: "https://example.com/2"},
		{Query: "q", URL: "https://example.com/3"},
	}
	result, err := store.Record(context.Background(), entries)
	require.NoError(t, err)
	assert.Equal(t, 3, result.Stored)

	entries = append(entries, evidence.Entry{Query: "q", URL: "https://example.com/4"})
	_, err = store.Record(context.Background(), entries)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at most 3 entries per call")
}

// TestStoreMaxEntriesPerCallFallsBackToBuiltin 是对照：没配时用内置默认值，所以
// 配 0 或负值都不是"一条都不收"。
func TestStoreMaxEntriesPerCallFallsBackToBuiltin(t *testing.T) {
	for _, configured := range []int{0, -5} {
		store := evidence.NewStore(t.TempDir(), 0, 0, evidence.WithMaxEntriesPerCall(configured))
		assert.Equal(t, evidence.DefaultMaxEntriesPerCall, store.MaxEntriesPerCall(),
			"configured=%d 应当回落到内置默认值", configured)
	}
}
