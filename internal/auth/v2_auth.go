package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/unimap-icp-hunter/project/internal/engine"
)

// CookieStore stores encrypted cookies for an engine
type CookieStore struct {
	Engine    string
	Cookies   map[string]string
	ExpiresAt time.Time
	UpdatedAt time.Time
}

// APIKeyConfig stores API key configuration
type APIKeyConfig struct {
	Engine    string
	Key       string
	Email     string // For engines like FOFA that require email
	Balance   float64
	UpdatedAt time.Time
}

// AuthManager handles authentication for all engines
type AuthManager struct {
	cookies map[string]*CookieStore
	apiKeys map[string]*APIKeyConfig
	mu      sync.RWMutex

	encryptionKey []byte
	registry      *engine.EngineRegistry
}

// NewAuthManager creates a new authentication manager
func NewAuthManager(encryptionKey string, registry *engine.EngineRegistry) (*AuthManager, error) {
	if len(encryptionKey) != 32 {
		return nil, fmt.Errorf("encryption key must be exactly 32 bytes for AES-256")
	}

	return &AuthManager{
		cookies:       make(map[string]*CookieStore),
		apiKeys:       make(map[string]*APIKeyConfig),
		encryptionKey: []byte(encryptionKey),
		registry:      registry,
	}, nil
}

// SetAPIKey sets API key for an engine
func (m *AuthManager) SetAPIKey(engineName, key, email string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// 加密 API Key
	encryptedKey, err := encrypt(key, m.encryptionKey)
	if err != nil {
		// 如果加密失败，使用明文存储（降级处理）
		encryptedKey = key
	}

	m.apiKeys[engineName] = &APIKeyConfig{
		Engine:    engineName,
		Key:       encryptedKey,
		Email:     email,
		UpdatedAt: time.Now(),
	}
}

// GetAPIKey retrieves API key for an engine
func (m *AuthManager) GetAPIKey(engineName string) (key, email string, exists bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	config, exists := m.apiKeys[engineName]
	if !exists {
		return "", "", false
	}

	// 解密 API Key
	decryptedKey, err := decrypt(config.Key, m.encryptionKey)
	if err != nil {
		// 如果解密失败，返回原始值（可能是明文存储）
		decryptedKey = config.Key
	}

	return decryptedKey, config.Email, true
}

// SetCookies sets cookies for an engine
func (m *AuthManager) SetCookies(engineName string, cookies map[string]string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	encryptedCookies := make(map[string]string)
	for k, v := range cookies {
		encrypted, err := encrypt(v, m.encryptionKey)
		if err != nil {
			return fmt.Errorf("failed to encrypt cookie %s: %w", k, err)
		}
		encryptedCookies[k] = encrypted
	}

	m.cookies[engineName] = &CookieStore{
		Engine:    engineName,
		Cookies:   encryptedCookies,
		ExpiresAt: time.Now().Add(ttl),
		UpdatedAt: time.Now(),
	}

	return nil
}

// GetCookies retrieves and decrypts cookies for an engine
func (m *AuthManager) GetCookies(engineName string) (map[string]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	store, exists := m.cookies[engineName]
	if !exists {
		return nil, nil
	}

	if time.Now().After(store.ExpiresAt) {
		return nil, fmt.Errorf("cookies for %s have expired", engineName)
	}

	decryptedCookies := make(map[string]string)
	for k, v := range store.Cookies {
		decrypted, err := decrypt(v, m.encryptionKey)
		if err != nil {
			return nil, fmt.Errorf("failed to decrypt cookie %s: %w", k, err)
		}
		decryptedCookies[k] = decrypted
	}

	return decryptedCookies, nil
}

// GetAuthStatus returns authentication status for all engines
func (m *AuthManager) GetAuthStatus(ctx context.Context) map[string]*engine.QuotaStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()

	status := make(map[string]*engine.QuotaStatus)

	adapters := m.registry.ListAdapters()
	for _, engineName := range adapters {
		adapter, err := m.registry.GetAdapter(engineName)
		if err != nil {
			continue
		}

		quotaStatus, err := adapter.GetQuota(ctx)
		if err != nil {
			status[engineName] = &engine.QuotaStatus{
				Engine:        engineName,
				HasAPIKey:     false,
				IsBrowserLogged: false,
			}
			continue
		}

		status[engineName] = quotaStatus
	}

	return status
}

// IsAuthenticated checks if an engine is authenticated
func (m *AuthManager) IsAuthenticated(engineName string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	_, apiKeyExists := m.apiKeys[engineName]
	_, cookieExists := m.cookies[engineName]

	return apiKeyExists || cookieExists
}

// RefreshCookie attempts to refresh expired cookies
func (m *AuthManager) RefreshCookie(ctx context.Context, engineName string) error {
	adapter, err := m.registry.GetAdapter(engineName)
	if err != nil {
		return err
	}

	if !adapter.IsAuthenticated() {
		return engine.ErrAuthenticationFailed
	}

	return adapter.Authenticate(ctx)
}

// encrypt encrypts plaintext using AES-GCM
func encrypt(plaintext string, key []byte) (string, error) {
	block, err := aes.NewCipher(key[:32])
	if err != nil {
		return "", err
	}

	aesGCM, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, aesGCM.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}

	ciphertext := aesGCM.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// decrypt decrypts ciphertext using AES-GCM
func decrypt(ciphertext string, key []byte) (string, error) {
	data, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(key[:32])
	if err != nil {
		return "", err
	}

	aesGCM, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonceSize := aesGCM.NonceSize()
	if len(data) < nonceSize {
		return "", fmt.Errorf("ciphertext too short")
	}

	nonce, ct := data[:nonceSize], data[nonceSize:]
	plaintext, err := aesGCM.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", err
	}

	return string(plaintext), nil
}
