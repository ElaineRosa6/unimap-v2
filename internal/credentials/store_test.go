package credentials

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStoreEncryptsAndReloadsCredentials(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "credentials.enc"), filepath.Join(dir, "credentials.key"))
	records := map[string][]Record{
		"fofa": {
			{ID: "fofa#legacy", Engine: "fofa", Method: "api_key", APIKey: "secret-api-key", Email: "user@example.test", UpdatedAt: time.Now()},
			{ID: "fofa#0", Engine: "fofa", Method: "api_key", APIKey: "second-api-key", Email: "user@example.test"},
		},
	}
	require.NoError(t, store.Save(records))

	raw, err := os.ReadFile(filepath.Join(dir, "credentials.enc"))
	require.NoError(t, err)
	if bytes.Contains(raw, []byte("secret-api-key")) || bytes.Contains(raw, []byte("second-api-key")) {
		t.Fatal("credential store contains plaintext secrets")
	}

	loaded, err := store.Load()
	require.NoError(t, err)
	require.Len(t, loaded["fofa"], 2, "每个引擎的槽位顺序必须原样保留")
	assert.Equal(t, "secret-api-key", loaded["fofa"][0].APIKey)
	assert.Equal(t, "second-api-key", loaded["fofa"][1].APIKey)
	assert.Equal(t, "fofa#legacy", loaded["fofa"][0].ID)
	assert.Equal(t, "fofa#0", loaded["fofa"][1].ID)

	// 历史格式里的非 api_key 槽位在写入时被丢弃：空间搜索引擎已只有 API Key
	// 一条通道，留着它只会让"没有凭据"和"有一份谁也建不出来的凭据"看起来一样。
	loaded["hunter"] = []Record{{Engine: "hunter", Method: "cookie", UpdatedAt: time.Now()}}
	require.NoError(t, store.Save(loaded))
	loadedAgain, err := store.Load()
	require.NoError(t, err)
	require.Len(t, loadedAgain, 1)
	_, hasHunter := loadedAgain["hunter"]
	assert.False(t, hasHunter, "非 api_key 方法的历史槽位不该被恢复")
}

func TestStoreRejectsWrongKey(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "credentials.enc"), filepath.Join(dir, "credentials.key"))
	require.NoError(t, store.Save(map[string][]Record{"quake": {{Engine: "quake", Method: "api_key", APIKey: "secret"}}}))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "credentials.key"), []byte("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="), 0o600))
	if _, err := store.Load(); err == nil {
		t.Fatal("expected decryption failure with wrong key")
	}
}

func TestStoreRecoversInterruptedReplacementFromBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "credentials.enc")
	store := NewStore(path, filepath.Join(dir, "credentials.key"))
	require.NoError(t, store.Save(map[string][]Record{"hunter": {{Engine: "hunter", Method: "api_key", APIKey: "secret"}}}))
	require.NoError(t, os.Rename(path, path+".bak"))
	loaded, err := store.Load()
	require.NoError(t, err)
	assert.Equal(t, "secret", loaded["hunter"][0].APIKey)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("backup was not restored to primary path: %v", err)
	}
}

// v1 存储（map[engine]Record）必须继续能读，读出来就是 legacy 槽位；写回后是 v2，
// 而回滚材料还在 .bak 里：旧二进制仍然能按 v1 解开那份文件。
func TestStoreMigratesLegacySingleCredentialAndKeepsRollback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "credentials.enc")
	store := NewStore(path, filepath.Join(dir, "credentials.key"))
	key, err := store.loadKey(true)
	require.NoError(t, err)

	legacyPlaintext, err := json.Marshal(map[string]Record{
		"fofa": {Engine: "fofa", Method: "api_key", APIKey: "legacy-secret", Email: "user@example.test", UpdatedAt: time.Now()},
	})
	require.NoError(t, err)
	legacyData, err := encrypt(key, legacyPlaintext)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, legacyData, 0o600))

	loaded, err := store.Load()
	require.NoError(t, err)
	require.Len(t, loaded["fofa"], 1)
	assert.Equal(t, LegacyCredentialID("fofa"), loaded["fofa"][0].ID, "v1 记录迁移后就是 legacy 槽位")
	assert.Equal(t, "legacy-secret", loaded["fofa"][0].APIKey)

	require.NoError(t, store.Save(loaded))

	// 主文件已经是 v2，再用 v1 的解析方式读它会失败——格式确实换了。
	current, err := os.ReadFile(path)
	require.NoError(t, err)
	currentPlaintext, err := decrypt(key, current)
	require.NoError(t, err)
	var v1 map[string]Record
	if unmarshalErr := json.Unmarshal(currentPlaintext, &v1); unmarshalErr == nil {
		t.Fatal("换格式之后主文件不该还能当成 v1 读")
	}

	// 回滚材料：.bak 是换格式前的那一份，旧二进制按 v1 解得开。
	backup, err := os.ReadFile(path + ".bak")
	require.NoError(t, err)
	backupPlaintext, err := decrypt(key, backup)
	require.NoError(t, err)
	var rollback map[string]Record
	require.NoError(t, json.Unmarshal(backupPlaintext, &rollback), "回滚材料必须仍是旧格式")
	assert.Equal(t, "legacy-secret", rollback["fofa"].APIKey)
}

func TestDecodeRecordsHandlesEmptyAndUnknownPayloads(t *testing.T) {
	empty, err := decodeRecords(nil)
	require.NoError(t, err)
	assert.Empty(t, empty)

	if _, decodeErr := decodeRecords([]byte("not json")); decodeErr == nil {
		t.Fatal("无法解析的内容必须报错，而不是当成空存储")
	}

	// v2 的空引擎表也要能读，而不是被当成 v1。
	records, err := decodeRecords([]byte(`{"version":2,"engines":{}}`))
	require.NoError(t, err)
	assert.Empty(t, records)
}

func TestNormalizeRecordsFillsStableIDs(t *testing.T) {
	records := normalizeRecords(map[string][]Record{
		"fofa":  {{Engine: "fofa", APIKey: "a"}, {Engine: "fofa", APIKey: "b"}},
		"":      {{APIKey: "ignored"}},
		"quake": {},
	})
	assert.Equal(t, []string{"fofa#0", "fofa#1"}, []string{records["fofa"][0].ID, records["fofa"][1].ID})
	assert.NotContains(t, records, "quake", "空槽位列表不该留下一个空引擎")
}
