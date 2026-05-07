package verifier_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/unimap-icp-hunter/project/internal/model"
	"github.com/unimap-icp-hunter/project/internal/verifier"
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
