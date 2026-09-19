package credentials

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

const fileMagic = "UNIMAPC1"

// storeVersion 是当前写盘格式的版本。
//
// v1 是 map[engine]Record：一台引擎只存一份凭据。v2 是 map[engine][]Record，
// 每个引擎一个有序数组，顺序就是池子的选择顺序。读取同时支持两种格式，写入
// 一律是 v2，并把被替换掉的上一份文件留在 .bak——换格式之后，"回滚到旧二进制
// 并读回旧数据"仍然是有材料可用的动作，而不是一句承诺。
const storeVersion = 2

// Record 是一个凭据槽位。
//
// ID 必须稳定：它决定"哪把 Key 正在冷却"以及"这次消耗算谁头上"。它因此不是
// 显示名，而是槽位标识，见 LegacyCredentialID / SlotCredentialID。v1 存储里没
// 有 ID，迁移读取时按 legacy 槽位补上。
type Record struct {
	ID     string `json:"id"`
	Engine string `json:"engine"`
	Method string `json:"method"`
	APIKey string `json:"api_key,omitempty"`
	Email  string `json:"email,omitempty"`
	// Account 与 QuotaGroup 是可选的归属信息。QuotaGroup 参与判断：同组的
	// 成员共用一份额度，一个被限流或耗尽时，池子不会靠换同组的另一把 Key
	// 把同一笔账再花一遍。
	Account    string                `json:"account,omitempty"`
	QuotaGroup string                `json:"quota_group,omitempty"`
	Cookies    []engine.CookieConfig `json:"cookies,omitempty"`
	ExpiresAt  time.Time             `json:"expires_at,omitempty"`
	UpdatedAt  time.Time             `json:"updated_at"`
}

func (r Record) Expired(now time.Time) bool {
	return !r.ExpiresAt.IsZero() && !now.Before(r.ExpiresAt)
}

// LegacyCredentialID 是旧接口（/api/v2/auth/{engine}/apikey 与
// /api/v2/auth/{engine}/cookies）操作的槽位。旧接口只替换这一个槽位，不删除池
// 里的其他成员。
func LegacyCredentialID(engineName string) string {
	return normalizeEngine(engineName) + "#legacy"
}

// SlotCredentialID 是配置里第 index 个凭据的槽位 id。
func SlotCredentialID(engineName string, index int) string {
	return fmt.Sprintf("%s#%d", normalizeEngine(engineName), index)
}

// SessionCredentialID 是浏览器登录态回退通道的槽位 id。它与 legacy 槽位分开
// 命名：同一个引擎可以同时持有一把 API Key 和一份导出的会话，两者是不同的
// 凭据来源，不该互相覆盖，也不该在状态里被当成同一条通道。
func SessionCredentialID(engineName string) string {
	return normalizeEngine(engineName) + "#session"
}

// storedFile 是 v2 落盘结构。version 让格式判断不依赖字段猜测。
type storedFile struct {
	Version int                 `json:"version"`
	Engines map[string][]Record `json:"engines"`
}

type Store struct {
	path    string
	keyPath string
	mu      sync.Mutex
}

func NewStore(path, keyPath string) *Store {
	return &Store{path: path, keyPath: keyPath}
}

// Load 读取全部凭据，返回每个引擎的有序槽位列表。
func (s *Store) Load() (map[string][]Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	plaintext, err := s.loadPlaintext()
	if err != nil {
		return nil, err
	}
	records, err := decodeRecords(plaintext)
	if err != nil {
		return nil, err
	}
	return records, nil
}

func (s *Store) loadPlaintext() ([]byte, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		backup := s.path + ".bak"
		data, err = os.ReadFile(backup)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err == nil {
			_ = os.Rename(backup, s.path)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("read credential store: %w", err)
	}
	if len(data) == 0 {
		return nil, nil
	}
	key, err := s.loadKey(false)
	if err != nil {
		return nil, err
	}
	plaintext, err := decrypt(key, data)
	if err != nil {
		return nil, fmt.Errorf("decrypt credential store: %w", err)
	}
	return plaintext, nil
}

// Save 以 v2 格式写回全部凭据，继续加密并原子替换。
func (s *Store) Save(records map[string][]Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	key, err := s.loadKey(true)
	if err != nil {
		return err
	}
	plaintext, err := json.Marshal(storedFile{Version: storeVersion, Engines: normalizeRecords(records)})
	if err != nil {
		return fmt.Errorf("encode credential store: %w", err)
	}
	data, err := encrypt(key, plaintext)
	if err != nil {
		return fmt.Errorf("encrypt credential store: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("create credential store directory: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write credential store: %w", err)
	}
	backup := s.path + ".bak"
	_ = os.Remove(backup)
	if _, err := os.Stat(s.path); err == nil {
		if err := os.Rename(s.path, backup); err != nil {
			_ = os.Remove(tmp)
			return fmt.Errorf("backup credential store: %w", err)
		}
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Rename(backup, s.path)
		_ = os.Remove(tmp)
		return fmt.Errorf("replace credential store: %w", err)
	}
	// .bak 留在原地：它是回滚材料，不是临时文件。旧二进制读得懂它是 v1 时
	// 的那份数据；读不懂也只是多一份加密文件，不会影响正常运行。
	if _, err := os.Stat(backup); err == nil {
		_ = os.Chmod(backup, 0o600)
	}
	return os.Chmod(s.path, 0o600)
}

// decodeRecords 接受两种历史格式：
//
//	v2：{"version":2,"engines":{"fofa":[{...}]}}
//	v1：{"fofa":{...}}（每个引擎一份凭据）
//
// 先按 v2 解析，因为 v1 的顶层键就是引擎名，而 v2 的顶层只有 version/engines。
func decodeRecords(plaintext []byte) (map[string][]Record, error) {
	if len(plaintext) == 0 {
		return make(map[string][]Record), nil
	}
	var current storedFile
	if err := json.Unmarshal(plaintext, &current); err == nil &&
		(current.Version >= storeVersion || current.Engines != nil) {
		return normalizeRecords(current.Engines), nil
	}
	var legacy map[string]Record
	if err := json.Unmarshal(plaintext, &legacy); err != nil {
		return nil, fmt.Errorf("decode credential store: %w", err)
	}
	return recordsFromLegacy(legacy), nil
}

// recordsFromLegacy 把 v1 的单凭据映射迁移成池：每个引擎一个成员，id 就是
// legacy 槽位。旧接口以后仍然只动这个槽位。
func recordsFromLegacy(legacy map[string]Record) map[string][]Record {
	records := make(map[string][]Record, len(legacy))
	for name, record := range legacy {
		engineName := normalizeEngine(record.Engine)
		if engineName == "" {
			engineName = normalizeEngine(name)
		}
		record.Engine = engineName
		if strings.TrimSpace(record.ID) == "" {
			record.ID = LegacyCredentialID(engineName)
		}
		records[normalizeEngine(name)] = []Record{record}
	}
	return records
}

// normalizeRecords 补齐缺失的 id 与引擎名，并丢掉空槽位列表。写入与读取都走
// 这里，磁盘上的 id 因此永远是可用的。
func normalizeRecords(engines map[string][]Record) map[string][]Record {
	records := make(map[string][]Record, len(engines))
	for name, entries := range engines {
		engineName := normalizeEngine(name)
		slots := make([]Record, 0, len(entries))
		for index, entry := range entries {
			if entry.Engine == "" {
				entry.Engine = engineName
			}
			if strings.TrimSpace(entry.ID) == "" {
				entry.ID = SlotCredentialID(engineName, index)
			}
			slots = append(slots, entry)
		}
		if len(slots) > 0 {
			records[engineName] = slots
		}
	}
	return records
}

func (s *Store) loadKey(create bool) ([]byte, error) {
	if encoded := os.Getenv("UNIMAP_CREDENTIAL_KEY"); encoded != "" {
		key, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(key) != 32 {
			return nil, fmt.Errorf("UNIMAP_CREDENTIAL_KEY must be a base64-encoded 32-byte key")
		}
		return key, nil
	}
	if filepath.Clean(s.path) == filepath.Clean(s.keyPath) {
		return nil, errors.New("credential store and key file must use different paths")
	}
	data, err := os.ReadFile(s.keyPath)
	if err == nil {
		key, decodeErr := base64.StdEncoding.DecodeString(string(data))
		if decodeErr != nil || len(key) != 32 {
			return nil, fmt.Errorf("invalid credential key file %s", s.keyPath)
		}
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) || !create {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("credential key file %s is missing", s.keyPath)
		}
		return nil, fmt.Errorf("read credential key: %w", err)
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generate credential key: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.keyPath), 0o700); err != nil {
		return nil, fmt.Errorf("create credential key directory: %w", err)
	}
	encoded := []byte(base64.StdEncoding.EncodeToString(key))
	if err := os.WriteFile(s.keyPath, encoded, 0o600); err != nil {
		return nil, fmt.Errorf("write credential key: %w", err)
	}
	return key, nil
}

func encrypt(key, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	result := append([]byte(fileMagic), nonce...)
	return gcm.Seal(result, nonce, plaintext, []byte(fileMagic)), nil
}

func decrypt(key, data []byte) ([]byte, error) {
	if len(data) < len(fileMagic) || string(data[:len(fileMagic)]) != fileMagic {
		return nil, errors.New("invalid credential store header")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	offset := len(fileMagic)
	if len(data) < offset+gcm.NonceSize() {
		return nil, errors.New("truncated credential store")
	}
	nonce := data[offset : offset+gcm.NonceSize()]
	return gcm.Open(nil, nonce, data[offset+gcm.NonceSize():], []byte(fileMagic))
}
