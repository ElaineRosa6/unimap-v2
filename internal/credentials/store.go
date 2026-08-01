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
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

const fileMagic = "UNIMAPC1"

type Record struct {
	Engine    string                `json:"engine"`
	Method    string                `json:"method"`
	APIKey    string                `json:"api_key,omitempty"`
	Email     string                `json:"email,omitempty"`
	Cookies   []engine.CookieConfig `json:"cookies,omitempty"`
	ExpiresAt time.Time             `json:"expires_at,omitempty"`
	UpdatedAt time.Time             `json:"updated_at"`
}

func (r Record) Expired(now time.Time) bool {
	return !r.ExpiresAt.IsZero() && !now.Before(r.ExpiresAt)
}

type Store struct {
	path    string
	keyPath string
	mu      sync.Mutex
}

func NewStore(path, keyPath string) *Store {
	return &Store{path: path, keyPath: keyPath}
}

func (s *Store) Load() (map[string]Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		backup := s.path + ".bak"
		data, err = os.ReadFile(backup)
		if errors.Is(err, os.ErrNotExist) {
			return make(map[string]Record), nil
		}
		if err == nil {
			_ = os.Rename(backup, s.path)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("read credential store: %w", err)
	}
	key, err := s.loadKey(false)
	if err != nil {
		return nil, err
	}
	plaintext, err := decrypt(key, data)
	if err != nil {
		return nil, fmt.Errorf("decrypt credential store: %w", err)
	}
	var records map[string]Record
	if err := json.Unmarshal(plaintext, &records); err != nil {
		return nil, fmt.Errorf("decode credential store: %w", err)
	}
	if records == nil {
		records = make(map[string]Record)
	}
	return records, nil
}

func (s *Store) Save(records map[string]Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	key, err := s.loadKey(true)
	if err != nil {
		return err
	}
	plaintext, err := json.Marshal(records)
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
	_ = os.Remove(backup)
	return os.Chmod(s.path, 0o600)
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
