package verifier_test

import (
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/verifier"
	"github.com/stretchr/testify/assert"
)

func TestVerificationCache_SetAndGet(t *testing.T) {
	cache := verifier.NewVerificationCache(1 * time.Hour)

	result := &model.Verification{
		Status:     "open",
		Confidence: 0.95,
	}

	cache.Set("1.2.3.4", 80, result)

	got, found := cache.Get("1.2.3.4", 80)
	assert.True(t, found)
	assert.Equal(t, "open", got.Status)
	assert.Equal(t, 0.95, got.Confidence)
}

func TestVerificationCache_Expiry(t *testing.T) {
	cache := verifier.NewVerificationCache(1 * time.Millisecond)

	result := &model.Verification{Status: "open"}
	cache.Set("1.2.3.4", 80, result)

	time.Sleep(10 * time.Millisecond)

	_, found := cache.Get("1.2.3.4", 80)
	assert.False(t, found)
}

func TestVerificationCache_Delete(t *testing.T) {
	cache := verifier.NewVerificationCache(1 * time.Hour)

	result := &model.Verification{Status: "open"}
	cache.Set("1.2.3.4", 80, result)

	cache.Delete("1.2.3.4", 80)

	_, found := cache.Get("1.2.3.4", 80)
	assert.False(t, found)
}

func TestVerificationCache_Clear(t *testing.T) {
	cache := verifier.NewVerificationCache(1 * time.Hour)

	cache.Set("1.2.3.4", 80, &model.Verification{})
	cache.Set("1.2.3.5", 80, &model.Verification{})

	cache.Clear()

	assert.Equal(t, 0, cache.Size())
}

func TestPortVerifier_DefaultConfig(t *testing.T) {
	v := verifier.NewPortVerifier()

	assert.Equal(t, verifier.StrategyFull, v.Mode)
	assert.Equal(t, 100, v.Concurrency)
}

func TestVerificationCache_DistinctPortsNoKeyCollision(t *testing.T) {
	cache := verifier.NewVerificationCache(1 * time.Hour)

	// Ports in the UTF-16 surrogate range (55296-57343) used to collide:
	// cacheKey encoded the port as string(rune(port)), and surrogate runes
	// are invalid UTF-8, so every one of them became U+FFFD. Different
	// ports then shared a single cache entry (cross-port cache poisoning).
	cache.Set("1.2.3.4", 55296, &model.Verification{Status: "open"})
	cache.Set("1.2.3.4", 55297, &model.Verification{Status: "closed"})

	gotA, foundA := cache.Get("1.2.3.4", 55296)
	gotB, foundB := cache.Get("1.2.3.4", 55297)
	assert.True(t, foundA)
	assert.True(t, foundB)
	assert.Equal(t, "open", gotA.Status)
	assert.Equal(t, "closed", gotB.Status)
	assert.Equal(t, 2, cache.Size())
}
