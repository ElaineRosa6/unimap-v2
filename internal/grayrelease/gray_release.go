package grayrelease

import (
	"fmt"
	"sync"
	"time"
)

// ReleaseStrategy defines the traffic routing strategy.
type ReleaseStrategy string

const (
	StrategyStable      ReleaseStrategy = "stable"
	StrategyCanary      ReleaseStrategy = "canary"
	StrategyBlueGreen   ReleaseStrategy = "blue_green"
	StrategyRollout     ReleaseStrategy = "rollout"
)

// Version represents a deployed version.
type Version struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	StartTime   time.Time `json:"start_time"`
	HealthScore float64   `json:"health_score"`
	RequestCount int64    `json:"request_count"`
	ErrorCount  int64     `json:"error_count"`
	IsStable    bool      `json:"is_stable"`
}

// CanaryConfig holds canary release configuration.
type CanaryConfig struct {
	InitialTrafficPercent int           // 1% to 100
	IncrementPercent      int           // Traffic increment per step
	StepInterval          time.Duration // Time between increments
	MaxTrafficPercent     int           // Maximum traffic before full rollout
	ErrorThreshold        float64       // Max error rate before rollback
}

// Manager handles gray release traffic routing.
type Manager struct {
	mu              sync.RWMutex
	enabled         bool
	strategy        ReleaseStrategy
	stableVersion   *Version
	canaryVersion   *Version
	canaryPercent   int           // 0-100 percent of traffic to canary
	config          *CanaryConfig
	metricsMu       sync.RWMutex
	versionMetrics  map[string]*VersionMetrics
}

// VersionMetrics tracks per-version metrics.
type VersionMetrics struct {
	TotalRequests   int64
	SuccessRequests int64
	ErrorRequests   int64
	AvgLatency      time.Duration
	LastError       string
	LastUpdated     time.Time
}

// NewManager creates a new gray release manager.
func NewManager(config *CanaryConfig) *Manager {
	m := &Manager{
		strategy: StrategyStable,
		versionMetrics: make(map[string]*VersionMetrics),
	}
	if config != nil {
		m.config = config
		m.canaryPercent = config.InitialTrafficPercent
	} else {
		m.config = &CanaryConfig{
			InitialTrafficPercent: 5,
			IncrementPercent:      10,
			StepInterval:          10 * time.Minute,
			MaxTrafficPercent:     100,
			ErrorThreshold:        0.05, // 5%
		}
		m.canaryPercent = 5
	}
	return m
}

// EnableCanary starts canary release with a new version.
// stableID and canaryID are the version identifiers.
func (m *Manager) EnableCanary(stableID, canaryID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.enabled {
		return fmt.Errorf("canary release already enabled")
	}

	m.enabled = true
	m.strategy = StrategyCanary
	m.stableVersion = &Version{
		ID:          stableID,
		Name:        stableID,
		StartTime:   time.Now(),
		HealthScore: 100,
		IsStable:    true,
	}
	m.canaryVersion = &Version{
		ID:          canaryID,
		Name:        canaryID,
		StartTime:   time.Now(),
		HealthScore: 100,
		IsStable:    false,
	}

	// Initialize metrics
	m.versionMetrics[stableID] = &VersionMetrics{LastUpdated: time.Now()}
	m.versionMetrics[canaryID] = &VersionMetrics{LastUpdated: time.Now()}

	return nil
}

// GetCurrentVersion returns the version ID that should handle the request.
// This is the core routing function - it returns the stable or canary version
// based on the configured traffic percentage.
func (m *Manager) GetCurrentVersion(requestID string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if !m.enabled || m.canaryVersion == nil {
		if m.stableVersion != nil {
			return m.stableVersion.ID
		}
		return "stable"
	}

	// Use deterministic routing based on request ID for consistent hashing
	hash := hashCode(requestID) % 100
	if int(hash) < m.canaryPercent {
		return m.canaryVersion.ID
	}
	return m.stableVersion.ID
}

// RecordMetrics records a request outcome for a version.
func (m *Manager) RecordMetrics(versionID string, success bool, latency time.Duration, err error) {
	m.metricsMu.Lock()
	defer m.metricsMu.Unlock()

	metrics, ok := m.versionMetrics[versionID]
	if !ok {
		metrics = &VersionMetrics{LastUpdated: time.Now()}
		m.versionMetrics[versionID] = metrics
	}

	metrics.TotalRequests++
	if success {
		metrics.SuccessRequests++
	} else {
		metrics.ErrorRequests++
		if err != nil {
			metrics.LastError = err.Error()
		}
	}

	// Update average latency
	totalLatency := metrics.AvgLatency*time.Duration(metrics.TotalRequests-1) + latency
	metrics.AvgLatency = totalLatency / time.Duration(metrics.TotalRequests)
	metrics.LastUpdated = time.Now()
}

// GetErrorRate returns the error rate for a version.
func (m *Manager) GetErrorRate(versionID string) float64 {
	m.metricsMu.RLock()
	defer m.metricsMu.RUnlock()

	metrics, ok := m.versionMetrics[versionID]
	if !ok || metrics.TotalRequests == 0 {
		return 0
	}
	return float64(metrics.ErrorRequests) / float64(metrics.TotalRequests)
}

// ShouldRollback checks if canary should be rolled back based on error rate.
func (m *Manager) ShouldRollback() bool {
	m.mu.RLock()
	canaryID := ""
	if m.canaryVersion != nil {
		canaryID = m.canaryVersion.ID
	}
	threshold := m.config.ErrorThreshold
	m.mu.RUnlock()

	if canaryID == "" {
		return false
	}

	return m.GetErrorRate(canaryID) >= threshold
}

// Rollback stops canary release and routes all traffic to stable.
func (m *Manager) Rollback() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.enabled {
		return fmt.Errorf("canary release not enabled")
	}

	m.enabled = false
	m.strategy = StrategyStable
	m.canaryVersion = nil
	m.canaryPercent = 0
	return nil
}

// PromoteCanary promotes canary to stable and routes full traffic to it.
func (m *Manager) PromoteCanary() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.enabled || m.canaryVersion == nil {
		return fmt.Errorf("no canary to promote")
	}

	// Swap versions: canary becomes stable
	oldStable := m.stableVersion
	m.stableVersion = m.canaryVersion
	m.stableVersion.IsStable = true
	m.canaryVersion = oldStable
	if m.canaryVersion != nil {
		m.canaryVersion.IsStable = false
	}

	m.enabled = false
	m.strategy = StrategyStable
	m.canaryPercent = 0
	return nil
}

// IncrementCanaryTraffic increases the canary traffic percentage.
func (m *Manager) IncrementCanaryTraffic() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.enabled {
		return fmt.Errorf("canary release not enabled")
	}

	newPercent := m.canaryPercent + m.config.IncrementPercent
	if newPercent > m.config.MaxTrafficPercent {
		newPercent = m.config.MaxTrafficPercent
	}
	m.canaryPercent = newPercent
	return nil
}

// GetStatus returns the current gray release status.
func (m *Manager) GetStatus() map[string]interface{} {
	m.mu.RLock()
	defer m.mu.RUnlock()

	status := map[string]interface{}{
		"enabled":       m.enabled,
		"strategy":      string(m.strategy),
		"stableVersion": "",
		"canaryVersion": "",
		"canaryPercent": m.canaryPercent,
		"metrics":       make(map[string]interface{}),
	}

	if m.stableVersion != nil {
		status["stableVersion"] = m.stableVersion.ID
	}
	if m.canaryVersion != nil {
		status["canaryVersion"] = m.canaryVersion.ID
	}

	// Add metrics
	m.metricsMu.RLock()
	defer m.metricsMu.RUnlock()
	for id, metrics := range m.versionMetrics {
		status["metrics"].(map[string]interface{})[id] = map[string]interface{}{
			"total_requests":   metrics.TotalRequests,
			"success_requests": metrics.SuccessRequests,
			"error_requests":   metrics.ErrorRequests,
			"avg_latency_ms":   metrics.AvgLatency.Milliseconds(),
			"last_error":       metrics.LastError,
			"last_updated":     metrics.LastUpdated,
		}
	}

	return status
}

// IsCanaryEnabled returns whether canary release is active.
func (m *Manager) IsCanaryEnabled() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.enabled
}

// CanaryPercent returns the current canary traffic percentage.
func (m *Manager) CanaryPercent() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.canaryPercent
}

// hashCode computes a simple hash of a string for deterministic routing.
func hashCode(s string) int {
	h := int(17)
	for _, c := range s {
		h = h*31 + int(c)
	}
	if h < 0 {
		h = -h
	}
	return h
}
