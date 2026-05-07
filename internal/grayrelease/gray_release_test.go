package grayrelease

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestNewManager_Defaults(t *testing.T) {
	m := NewManager(nil)
	if m.enabled {
		t.Error("expected canary to be disabled by default")
	}
	if m.strategy != StrategyStable {
		t.Errorf("expected stable strategy, got %s", m.strategy)
	}
}

func TestEnableCanary(t *testing.T) {
	m := NewManager(nil)
	err := m.EnableCanary("v1.0.0", "v1.1.0-canary")
	if err != nil {
		t.Fatalf("failed to enable canary: %v", err)
	}
	if !m.enabled {
		t.Fatal("expected canary to be enabled")
	}
	if m.stableVersion == nil || m.stableVersion.ID != "v1.0.0" {
		t.Error("stable version not set correctly")
	}
	if m.canaryVersion == nil || m.canaryVersion.ID != "v1.1.0-canary" {
		t.Error("canary version not set correctly")
	}
}

func TestEnableCanary_DoubleEnable(t *testing.T) {
	m := NewManager(nil)
	err := m.EnableCanary("v1.0.0", "v1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	err = m.EnableCanary("v1.0.0", "v2.0.0")
	if err == nil {
		t.Fatal("expected error when enabling canary twice")
	}
}

func TestGetCurrentVersion_Routing(t *testing.T) {
	m := NewManager(&CanaryConfig{
		InitialTrafficPercent: 50,
	})
	err := m.EnableCanary("stable", "canary")
	if err != nil {
		t.Fatal(err)
	}

	// Test deterministic routing
	stableCount := 0
	canaryCount := 0
	total := 1000
	for i := 0; i < total; i++ {
		version := m.GetCurrentVersion(fmt.Sprintf("req-%d", i))
		if version == "canary" {
			canaryCount++
		} else {
			stableCount++
		}
	}

	// Should be approximately 50/50
	canaryPercent := float64(canaryCount) / float64(total) * 100
	if canaryPercent < 40 || canaryPercent > 60 {
		t.Errorf("canary traffic was %.1f%%, expected ~50%%", canaryPercent)
	}
}

func TestGetCurrentVersion_NoCanary(t *testing.T) {
	m := NewManager(nil)
	m.stableVersion = &Version{ID: "v1.0.0"}

	// Without canary enabled, should always return stable
	for i := 0; i < 10; i++ {
		version := m.GetCurrentVersion(fmt.Sprintf("req-%d", i))
		if version != "v1.0.0" {
			t.Errorf("expected stable version, got %s", version)
		}
	}
}

func TestRecordMetrics(t *testing.T) {
	m := NewManager(nil)
	m.EnableCanary("v1.0.0", "v1.1.0")

	// Record some metrics
	for i := 0; i < 100; i++ {
		m.RecordMetrics("v1.1.0", true, 50*time.Millisecond, nil)
	}
	for i := 0; i < 5; i++ {
		m.RecordMetrics("v1.1.0", false, 100*time.Millisecond, fmt.Errorf("test error"))
	}

	errorRate := m.GetErrorRate("v1.1.0")
	expectedRate := 5.0 / 105.0
	if errorRate < expectedRate-0.01 || errorRate > expectedRate+0.01 {
		t.Errorf("error rate was %.4f, expected ~%.4f", errorRate, expectedRate)
	}
}

func TestShouldRollback(t *testing.T) {
	m := NewManager(&CanaryConfig{
		ErrorThreshold: 0.05, // 5%
	})
	m.EnableCanary("v1.0.0", "v1.1.0")

	// Low error rate - should not rollback
	for i := 0; i < 100; i++ {
		m.RecordMetrics("v1.1.0", true, 50*time.Millisecond, nil)
	}
	if m.ShouldRollback() {
		t.Error("should not rollback with low error rate")
	}

	// High error rate - should rollback
	for i := 0; i < 20; i++ {
		m.RecordMetrics("v1.1.0", false, 100*time.Millisecond, fmt.Errorf("error"))
	}
	if !m.ShouldRollback() {
		t.Error("should rollback with high error rate")
	}
}

func TestRollback(t *testing.T) {
	m := NewManager(nil)
	m.EnableCanary("v1.0.0", "v1.1.0")

	err := m.Rollback()
	if err != nil {
		t.Fatalf("rollback failed: %v", err)
	}
	if m.enabled {
		t.Fatal("canary still enabled after rollback")
	}
	if m.canaryVersion != nil {
		t.Error("canary version should be nil after rollback")
	}
}

func TestRollback_NotEnabled(t *testing.T) {
	m := NewManager(nil)
	err := m.Rollback()
	if err == nil {
		t.Fatal("expected error when rolling back without canary enabled")
	}
}

func TestPromoteCanary(t *testing.T) {
	m := NewManager(nil)
	m.EnableCanary("v1.0.0", "v1.1.0")

	err := m.PromoteCanary()
	if err != nil {
		t.Fatalf("promote failed: %v", err)
	}
	if m.enabled {
		t.Error("canary should be disabled after promotion")
	}
	if m.stableVersion.ID != "v1.1.0" {
		t.Errorf("stable version should be v1.1.0 after promotion, got %s", m.stableVersion.ID)
	}
}

func TestPromoteCanary_NotEnabled(t *testing.T) {
	m := NewManager(nil)
	err := m.PromoteCanary()
	if err == nil {
		t.Fatal("expected error when promoting without canary enabled")
	}
}

func TestIncrementCanaryTraffic(t *testing.T) {
	m := NewManager(&CanaryConfig{
		InitialTrafficPercent: 5,
		IncrementPercent:      10,
		MaxTrafficPercent:     100,
	})
	m.EnableCanary("v1.0.0", "v1.1.0")

	if m.CanaryPercent() != 5 {
		t.Errorf("expected 5%%, got %d%%", m.CanaryPercent())
	}

	err := m.IncrementCanaryTraffic()
	if err != nil {
		t.Fatal(err)
	}
	if m.CanaryPercent() != 15 {
		t.Errorf("expected 15%%, got %d%%", m.CanaryPercent())
	}
}

func TestIncrementCanaryTraffic_Max(t *testing.T) {
	m := NewManager(&CanaryConfig{
		InitialTrafficPercent: 95,
		IncrementPercent:      10,
		MaxTrafficPercent:     100,
	})
	m.EnableCanary("v1.0.0", "v1.1.0")

	err := m.IncrementCanaryTraffic()
	if err != nil {
		t.Fatal(err)
	}
	if m.CanaryPercent() != 100 {
		t.Errorf("expected 100%%, got %d%%", m.CanaryPercent())
	}
}

func TestGetStatus(t *testing.T) {
	m := NewManager(nil)
	m.EnableCanary("v1.0.0", "v1.1.0")

	status := m.GetStatus()
	if status["enabled"] != true {
		t.Error("expected enabled=true")
	}
	if status["stableVersion"] != "v1.0.0" {
		t.Errorf("expected stable v1.0.0, got %v", status["stableVersion"])
	}
	if status["canaryVersion"] != "v1.1.0" {
		t.Errorf("expected canary v1.1.0, got %v", status["canaryVersion"])
	}
}

func TestConcurrentAccess(t *testing.T) {
	m := NewManager(&CanaryConfig{
		InitialTrafficPercent: 50,
	})
	m.EnableCanary("v1.0.0", "v1.1.0")

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(3)
		go func(id int) {
			defer wg.Done()
			_ = m.GetCurrentVersion(fmt.Sprintf("req-%d", id))
		}(i)
		go func(id int) {
			defer wg.Done()
			m.RecordMetrics("v1.1.0", true, 50*time.Millisecond, nil)
		}(i)
		go func() {
			defer wg.Done()
			_ = m.GetErrorRate("v1.1.0")
		}()
	}
	wg.Wait()
}
