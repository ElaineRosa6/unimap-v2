package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/logger"

	unierror "github.com/ElaineRosa6/unimap-v2/internal/error"
)

var (
	hmacSecretMu sync.RWMutex
	hmacSecret   = loadHMACSecret()
)

func loadHMACSecret() []byte {
	secretFile := os.Getenv("UNIMAP_HMAC_SECRET_FILE")
	if secretFile == "" {
		logger.Warn("UNIMAP_HMAC_SECRET_FILE not set, generating random HMAC secret (keys will be invalidated on restart)")
		keyBytes := make([]byte, 32)
		if _, err := rand.Read(keyBytes); err != nil {
			logger.Errorf("Failed to generate random HMAC secret: %v", err)
			return nil
		}
		return keyBytes
	}
	data, err := readOrCreateHMACSecretFile(secretFile)
	if err != nil {
		logger.Errorf("Failed to load HMAC secret file %s: %v", secretFile, err)
		return nil
	}
	return data
}

func readOrCreateHMACSecretFile(secretFile string) ([]byte, error) {
	data, err := os.ReadFile(secretFile)
	if errors.Is(err, os.ErrNotExist) {
		data, err = createHMACSecretFile(secretFile)
	}
	if err != nil {
		return nil, err
	}
	if len(data) < 32 {
		return nil, fmt.Errorf("HMAC secret file %s must contain at least 32 bytes", secretFile)
	}
	return data, nil
}

func loadAndStoreHMACSecret(secretFile string) error {
	data, err := readOrCreateHMACSecretFile(secretFile)
	if err != nil {
		return err
	}
	hmacSecretMu.Lock()
	hmacSecret = append([]byte(nil), data...)
	hmacSecretMu.Unlock()
	return nil
}

func getHMACSecret() ([]byte, error) {
	hmacSecretMu.RLock()
	secret := hmacSecret
	hmacSecretMu.RUnlock()
	if len(secret) < 32 {
		return nil, fmt.Errorf("HMAC secret is uninitialized or shorter than 32 bytes")
	}
	return secret, nil
}

func createHMACSecretFile(path string) ([]byte, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("generate HMAC secret: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("create HMAC secret directory: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return os.ReadFile(path)
	}
	if err != nil {
		return nil, fmt.Errorf("create HMAC secret file: %w", err)
	}
	if _, err := file.Write(secret); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("write HMAC secret file: %w", err)
	}
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("close HMAC secret file: %w", err)
	}
	return secret, nil
}

type APIKey struct {
	ID          string    `json:"id"`
	Key         string    `json:"key,omitempty"`
	KeyHash     string    `json:"key_hash,omitempty"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	LastUsed    time.Time `json:"last_used,omitempty"`
	Permissions []string  `json:"permissions"`
	Status      string    `json:"status"`
}

type APIKeyManager struct {
	keys         map[string]*APIKey
	keyHashIndex map[string]string
	mutex        sync.RWMutex
	storagePath  string
	dirty        atomic.Bool
	flushTicker  *time.Ticker
	stopFlush    chan struct{}
	stopped      atomic.Bool
}

func NewAPIKeyManager(storagePath string) *APIKeyManager {
	manager := &APIKeyManager{
		keys:         make(map[string]*APIKey),
		keyHashIndex: make(map[string]string),
		storagePath:  storagePath,
		stopFlush:    make(chan struct{}),
	}

	manager.loadFromStorage()

	go manager.periodicFlush()

	return manager
}

func (m *APIKeyManager) periodicFlush() {
	m.flushTicker = time.NewTicker(30 * time.Second)
	defer m.flushTicker.Stop()

	for {
		select {
		case <-m.flushTicker.C:
			if m.dirty.Load() {
				_ = m.flushToStorage()
			}
		case <-m.stopFlush:
			_ = m.flushToStorage()
			return
		}
	}
}

func (m *APIKeyManager) flushToStorage() error {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	if !m.dirty.Load() {
		return nil
	}

	err := m.saveToStorageLocked()
	if err != nil {
		logger.Errorf("Failed to flush API keys to storage: %v", err)
		return err
	}
	m.dirty.Store(false)
	return nil
}

func (m *APIKeyManager) Stop() {
	if m.stopped.CompareAndSwap(false, true) {
		_ = m.flushToStorage()
		close(m.stopFlush)
	}
}

func (m *APIKeyManager) Sync() {
	_ = m.flushToStorage()
}

// SyncErr flushes pending API key changes to disk and returns any persistence error.
func (m *APIKeyManager) SyncErr() error {
	return m.flushToStorage()
}

func (m *APIKeyManager) GenerateAPIKey(description string, permissions []string, expiresIn time.Duration) (*APIKey, error) {
	keyBytes := make([]byte, 32)
	if _, err := rand.Read(keyBytes); err != nil {
		return nil, unierror.New(unierror.ErrorTypeRuntime, unierror.ErrAPIInternalServer, "Failed to generate API key")
	}
	key := base64.URLEncoding.EncodeToString(keyBytes)
	keyHash, err := hashKeyWithHMACChecked(key)
	if err != nil {
		return nil, unierror.New(unierror.ErrorTypeRuntime, unierror.ErrAPIInternalServer, "%s", err.Error())
	}

	m.mutex.Lock()
	defer m.mutex.Unlock()

	idBytes := make([]byte, 8)
	if _, err := rand.Read(idBytes); err != nil {
		return nil, unierror.New(unierror.ErrorTypeRuntime, unierror.ErrAPIInternalServer, "Failed to generate API key ID")
	}
	id := fmt.Sprintf("key_%s", base64.RawURLEncoding.EncodeToString(idBytes))

	permsCopy := append([]string(nil), permissions...)
	apiKey := &APIKey{
		ID:          id,
		Key:         key,
		KeyHash:     keyHash,
		Description: description,
		CreatedAt:   time.Now(),
		ExpiresAt:   zeroOrExpiry(expiresIn),
		Permissions: permsCopy,
		Status:      "active",
	}

	m.keys[id] = apiKey
	m.keyHashIndex[keyHash] = id
	m.dirty.Store(true)

	return apiKey, nil
}

func (m *APIKeyManager) ValidateAPIKey(key string) (*APIKey, error) {
	keyHash, err := hashKeyWithHMACChecked(key)
	if err != nil {
		return nil, unierror.APIUnauthorized("API key verification unavailable")
	}

	m.mutex.Lock()
	defer m.mutex.Unlock()

	id, exists := m.keyHashIndex[keyHash]
	if !exists {
		return nil, unierror.APIUnauthorized("Invalid API key")
	}

	apiKey, exists := m.keys[id]
	if !exists {
		return nil, unierror.APIUnauthorized("Invalid API key")
	}

	if apiKey.KeyHash != "" && apiKey.KeyHash != keyHash {
		return nil, unierror.APIUnauthorized("Invalid API key")
	}

	if apiKey.Status != "active" {
		return nil, unierror.APIUnauthorized("API key is not active")
	}

	if !apiKey.ExpiresAt.IsZero() && time.Now().After(apiKey.ExpiresAt) {
		apiKey.Status = "expired"
		m.dirty.Store(true)
		return nil, unierror.APIUnauthorized("API key has expired")
	}

	return apiKey, nil
}

// CheckPermission 检查密钥是否有权限
func (m *APIKeyManager) CheckPermission(key string, permission string) bool {
	apiKey, err := m.ValidateAPIKey(key)
	if err != nil {
		return false
	}

	for _, p := range apiKey.Permissions {
		if p == permission || p == "admin" {
			return true
		}
	}

	return false
}

// GetAPIKey 获取API密钥信息（不返回原始密钥）
func (m *APIKeyManager) GetAPIKey(id string) *APIKey {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	for _, apiKey := range m.keys {
		if apiKey.ID == id {
			keyCopy := *apiKey
			keyCopy.Key = ""
			return &keyCopy
		}
	}

	return nil
}

// ListAPIKeys 列出所有API密钥
func (m *APIKeyManager) ListAPIKeys() []*APIKey {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	var keys []*APIKey
	for _, apiKey := range m.keys {
		// 不返回实际密钥，只返回元数据
		keyCopy := *apiKey
		keyCopy.Key = ""
		keys = append(keys, &keyCopy)
	}

	return keys
}

func (m *APIKeyManager) RevokeAPIKey(id string) error {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	apiKey, exists := m.keys[id]
	if !exists {
		return errors.New("API key not found")
	}

	if apiKey.KeyHash != "" {
		delete(m.keyHashIndex, apiKey.KeyHash)
	}

	apiKey.Status = "revoked"
	apiKey.Key = ""
	m.dirty.Store(true)

	return nil
}

func (m *APIKeyManager) UpdateLastUsed(key string) {
	keyHash, err := hashKeyWithHMACChecked(key)
	if err != nil {
		return
	}

	m.mutex.Lock()
	defer m.mutex.Unlock()
	id, exists := m.keyHashIndex[keyHash]
	if !exists {
		return
	}

	apiKey, exists := m.keys[id]
	if !exists {
		return
	}

	apiKey.LastUsed = time.Now()
	m.dirty.Store(true)
}

func (m *APIKeyManager) saveToStorageLocked() error {
	if m.storagePath == "" {
		return nil
	}

	dir := filepath.Dir(m.storagePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create storage directory: %w", err)
	}

	var keysToSave []*APIKey
	for _, apiKey := range m.keys {
		keyCopy := *apiKey
		keyCopy.Key = ""
		keysToSave = append(keysToSave, &keyCopy)
	}

	data, err := json.MarshalIndent(keysToSave, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal API keys: %w", err)
	}

	tmpFile, err := os.CreateTemp(dir, ".api_keys_*.tmp")
	if err != nil {
		return fmt.Errorf("failed to create temp API keys file: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}
	if err := tmpFile.Chmod(0600); err != nil {
		cleanupTmp()
		return fmt.Errorf("failed to chmod temp API keys file: %w", err)
	}
	if _, err := tmpFile.Write(data); err != nil {
		cleanupTmp()
		return fmt.Errorf("failed to write temp API keys file: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		cleanupTmp()
		return fmt.Errorf("failed to sync temp API keys file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to close temp API keys file: %w", err)
	}
	if err := os.Rename(tmpPath, m.storagePath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to replace API keys file: %w", err)
	}

	return nil
}

func (m *APIKeyManager) saveToStorage() {
	if err := m.saveToStorageLocked(); err != nil {
		logger.Errorf("Failed to save API keys to storage: %v", err)
		return
	}
	m.dirty.Store(false)
}

func (m *APIKeyManager) loadFromStorage() {
	if m.storagePath == "" || !fileExists(m.storagePath) {
		return
	}

	data, err := os.ReadFile(m.storagePath)
	if err != nil {
		logger.Errorf("Failed to read API keys file: %v", err)
		return
	}

	var keys []*APIKey
	if err := json.Unmarshal(data, &keys); err != nil {
		logger.Errorf("Failed to unmarshal API keys: %v", err)
		return
	}

	m.mutex.Lock()
	defer m.mutex.Unlock()

	for _, key := range keys {
		if key == nil || key.ID == "" {
			continue
		}
		m.keys[key.ID] = key
		if key.KeyHash != "" {
			m.keyHashIndex[key.KeyHash] = key.ID
		}
	}
}

func hashKeyWithHMACChecked(key string) (string, error) {
	secret, err := getHMACSecret()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write([]byte(key))
	rawHash := h.Sum(nil)

	h2 := hmac.New(sha256.New, secret)
	h2.Write(rawHash)
	return hex.EncodeToString(h2.Sum(nil)), nil
}

// zeroOrExpiry returns zero time for no expiration, otherwise the computed expiry.
func zeroOrExpiry(d time.Duration) time.Time {
	if d == 0 {
		return time.Time{}
	}
	return time.Now().Add(d)
}

// fileExists 检查文件是否存在
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return !os.IsNotExist(err)
}

func (m *APIKeyManager) CleanupExpiredKeys() {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	now := time.Now()
	modified := false

	for _, apiKey := range m.keys {
		if !apiKey.ExpiresAt.IsZero() && now.After(apiKey.ExpiresAt) && apiKey.Status == "active" {
			apiKey.Status = "expired"
			modified = true
		}
	}

	if modified {
		m.dirty.Store(true)
	}
}

// RotateKey revokes an active, unexpired key and generates a new one with a copy of its permissions.
func (m *APIKeyManager) RotateKey(id string) (*APIKey, error) {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	oldKey, exists := m.keys[id]
	if !exists {
		return nil, fmt.Errorf("API key not found")
	}
	if oldKey.Status != "active" {
		return nil, fmt.Errorf("cannot rotate non-active API key (status=%s)", oldKey.Status)
	}
	if !oldKey.ExpiresAt.IsZero() && time.Now().After(oldKey.ExpiresAt) {
		oldKey.Status = "expired"
		m.dirty.Store(true)
		return nil, fmt.Errorf("cannot rotate expired API key")
	}

	idBytes := make([]byte, 8)
	if _, err := rand.Read(idBytes); err != nil {
		return nil, unierror.New(unierror.ErrorTypeRuntime, unierror.ErrAPIInternalServer, "Failed to generate API key ID")
	}
	newID := fmt.Sprintf("key_%s", base64.RawURLEncoding.EncodeToString(idBytes))

	keyBytes := make([]byte, 32)
	if _, err := rand.Read(keyBytes); err != nil {
		return nil, unierror.New(unierror.ErrorTypeRuntime, unierror.ErrAPIInternalServer, "Failed to generate API key")
	}

	key := base64.URLEncoding.EncodeToString(keyBytes)
	keyHash, err := hashKeyWithHMACChecked(key)
	if err != nil {
		return nil, unierror.New(unierror.ErrorTypeRuntime, unierror.ErrAPIInternalServer, "%s", err.Error())
	}

	if oldKey.KeyHash != "" {
		delete(m.keyHashIndex, oldKey.KeyHash)
	}
	oldKey.Status = "revoked"
	oldKey.Key = ""

	newKey := &APIKey{
		ID:          newID,
		Key:         key,
		KeyHash:     keyHash,
		Description: oldKey.Description + " (rotated)",
		CreatedAt:   time.Now(),
		ExpiresAt:   oldKey.ExpiresAt,
		Permissions: append([]string(nil), oldKey.Permissions...),
		Status:      "active",
	}

	m.keys[newID] = newKey
	m.keyHashIndex[keyHash] = newID
	m.dirty.Store(true)

	return newKey, nil
}

// GetKeyStats 获取密钥统计信息
func (m *APIKeyManager) GetKeyStats() map[string]int {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	stats := map[string]int{
		"total":   0,
		"active":  0,
		"revoked": 0,
		"expired": 0,
	}

	for _, apiKey := range m.keys {
		stats["total"]++
		switch apiKey.Status {
		case "active":
			stats["active"]++
		case "revoked":
			stats["revoked"]++
		case "expired":
			stats["expired"]++
		}
	}

	return stats
}
