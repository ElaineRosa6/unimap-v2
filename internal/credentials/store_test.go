package credentials

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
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

	loaded["hunter"] = []Record{{Engine: "hunter", Method: "cookie", Cookies: []engine.CookieConfig{{Name: "sid", Value: "cookie-secret"}}, UpdatedAt: time.Now()}}
	require.NoError(t, store.Save(loaded))
	loadedAgain, err := store.Load()
	require.NoError(t, err)
	require.Len(t, loadedAgain, 2)
	assert.Equal(t, "cookie-secret", loadedAgain["hunter"][0].Cookies[0].Value)
	assert.Equal(t, "hunter#0", loadedAgain["hunter"][0].ID, "没有 id 的槽位按位置补上稳定 id")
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
	if err := json.Unmarshal(currentPlaintext, &v1); err == nil {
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

	if _, err := decodeRecords([]byte("not json")); err == nil {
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
