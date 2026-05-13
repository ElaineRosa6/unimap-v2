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

	"github.com/unimap-icp-hunter/project/internal/logger"

	unierror "github.com/unimap-icp-hunter/project/internal/error"
)

var hmacSecret = loadHMACSecret()

func loadHMACSecret() []byte {
	secretFile := os.Getenv("UNIMAP_HMAC_SECRET_FILE")
	if secretFile != "" {
		if data, err := os.ReadFile(secretFile); err == nil {
			return data
		}
	}
	keyBytes := make([]byte, 32)
	if _, err := rand.Read(keyBytes); err == nil {
		return keyBytes
	}
	return []byte("default-hmac-secret-change-in-production")
}

func computeHMAC(data []byte) []byte {
	h := hmac.New(sha256.New, hmacSecret)
	h.Write(data)
	return h.Sum(nil)
}

func verifyHMAC(data, expected []byte) bool {
	computed := computeHMAC(data)
	return hmac.Equal(computed, expected)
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
	keys           map[string]*APIKey
	keyHashIndex   map[string]string
	mutex          sync.RWMutex
	storagePath    string
	dirty          atomic.Bool
	flushTicker    *time.Ticker
	stopFlush      chan struct{}
	stopped        atomic.Bool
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
				m.flushToStorage()
			}
		case <-m.stopFlush:
			m.flushToStorage()
			return
		}
	}
}

func (m *APIKeyManager) flushToStorage() {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	if !m.dirty.Load() {
		return
	}

	err := m.saveToStorageLocked()
	if err != nil {
		logger.Errorf("Failed to flush API keys to storage: %v", err)
	} else {
		m.dirty.Store(false)
	}
}

func (m *APIKeyManager) Stop() {
	if m.stopped.CompareAndSwap(false, true) {
		close(m.stopFlush)
	}
}

func (m *APIKeyManager) Sync() {
	m.flushToStorage()
}

func (m *APIKeyManager) GenerateAPIKey(description string, permissions []string, expiresIn time.Duration) (*APIKey, error) {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	idBytes := make([]byte, 8)
	if _, err := rand.Read(idBytes); err != nil {
		return nil, unierror.New(unierror.ErrorTypeRuntime, unierror.ErrAPIInternalServer, "Failed to generate API key ID")
	}
	id := fmt.Sprintf("key_%s", base64.RawURLEncoding.EncodeToString(idBytes))

	keyBytes := make([]byte, 32)
	if _, err := rand.Read(keyBytes); err != nil {
		return nil, unierror.New(unierror.ErrorTypeRuntime, unierror.ErrAPIInternalServer, "Failed to generate API key")
	}

	key := base64.URLEncoding.EncodeToString(keyBytes)
	keyHash := hashKeyWithHMAC(key)

	apiKey := &APIKey{
		ID:          id,
		Key:         key,
		KeyHash:     keyHash,
		Description: description,
		CreatedAt:   time.Now(),
		ExpiresAt:   zeroOrExpiry(expiresIn),
		Permissions: permissions,
		Status:      "active",
	}

	m.keys[id] = apiKey
	m.keyHashIndex[keyHash] = id
	m.dirty.Store(true)

	return apiKey, nil
}

func (m *APIKeyManager) ValidateAPIKey(key string) (*APIKey, error) {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	keyHash := hashKeyWithHMAC(key)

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

// GetAPIKey 获取API密钥信息
func (m *APIKeyManager) GetAPIKey(id string) *APIKey {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	for _, apiKey := range m.keys {
		if apiKey.ID == id {
			return apiKey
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
	m.mutex.Lock()
	defer m.mutex.Unlock()

	keyHash := hashKeyWithHMAC(key)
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

	if err := os.WriteFile(m.storagePath, data, 0600); err != nil {
		return fmt.Errorf("failed to write API keys file: %w", err)
	}

	return nil
}

func (m *APIKeyManager) saveToStorage() {
	if err := m.saveToStorageLocked(); err != nil {
		logger.Errorf("Failed to save API keys to storage: %v", err)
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
		m.keys[key.ID] = key
		if key.KeyHash != "" {
			m.keyHashIndex[key.KeyHash] = key.ID
		}
	}
}

func hashKeyWithHMAC(key string) string {
	h := sha256.New()
	h.Write([]byte(key))
	rawHash := h.Sum(nil)

	h2 := hmac.New(sha256.New, hmacSecret)
	h2.Write(rawHash)
	return hex.EncodeToString(h2.Sum(nil))
}

func hashKey(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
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
