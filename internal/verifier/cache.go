package verifier

import (
	"strconv"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
)

// VerificationCache caches verification results with TTL
type VerificationCache struct {
	cache map[string]*cacheEntry
	mu    sync.RWMutex
	ttl   time.Duration
}

type cacheEntry struct {
	result    *model.Verification
	expiresAt time.Time
}

// NewVerificationCache creates a new verification cache
func NewVerificationCache(ttl time.Duration) *VerificationCache {
	return &VerificationCache{
		cache: make(map[string]*cacheEntry),
		ttl:   ttl,
	}
}

// Get retrieves a cached verification result
func (c *VerificationCache) Get(ip string, port int) (*model.Verification, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	key := cacheKey(ip, port)
	entry, exists := c.cache[key]

	if !exists || time.Now().After(entry.expiresAt) {
		if exists {
			delete(c.cache, key)
		}
		return nil, false
	}

	return entry.result, true
}

// Set stores a verification result in cache
func (c *VerificationCache) Set(ip string, port int, result *model.Verification) {
	c.mu.Lock()
	defer c.mu.Unlock()

	key := cacheKey(ip, port)
	c.cache[key] = &cacheEntry{
		result:    result,
		expiresAt: time.Now().Add(c.ttl),
	}
}

// Delete removes a cached entry
func (c *VerificationCache) Delete(ip string, port int) {
	c.mu.Lock()
	defer c.mu.Unlock()

	key := cacheKey(ip, port)
	delete(c.cache, key)
}

// Clear clears all cached entries
func (c *VerificationCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.cache = make(map[string]*cacheEntry)
}

// Size returns the number of cached entries
func (c *VerificationCache) Size() int {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return len(c.cache)
}

func cacheKey(ip string, port int) string {
	return ip + ":" + strconv.Itoa(port)
}
