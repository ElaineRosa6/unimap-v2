package model

import "time"

// Asset is the unified asset data structure for v2.0
type Asset struct {
	ID            string                 `json:"id"`
	IP            string                 `json:"ip"`
	Port          int                    `json:"port"`
	Protocol      string                 `json:"protocol"`
	Host          string                 `json:"host"`
	URL           string                 `json:"url"`
	Title         string                 `json:"title"`
	Server        string                 `json:"server"`
	Header        string                 `json:"header,omitempty"`
	StatusCode    int                    `json:"status_code"`
	Banner        string                 `json:"banner"`
	Source        string                 `json:"source"`
	Sources       []string               `json:"sources"`
	QueryID       string                 `json:"query_id"`
	DiscoveryTime time.Time              `json:"discovery_time"`
	LastSeen      time.Time              `json:"last_seen"`
	VerifiedTime  time.Time              `json:"verified_time"`
	TimeGapDays   int                    `json:"time_gap_days"`
	Verification  *Verification          `json:"verification,omitempty"`
	Annotations   *Annotation            `json:"annotations,omitempty"`
	Extra         map[string]interface{} `json:"extra,omitempty"`
}

// Verification contains port verification results
type Verification struct {
	Status         string    `json:"status"`
	Confidence     float64   `json:"confidence"`
	CurrentStatus  string    `json:"current_status"`
	OriginalStatus string    `json:"original_status"`
	StatusChanged  bool      `json:"status_changed"`
	ResponseTimeMs int64     `json:"response_time_ms"`
	Service        string    `json:"service"`
	Version        string    `json:"version"`
	Fingerprint    string    `json:"fingerprint"`
	VerifiedAt     time.Time `json:"verified_at"`
	ExpiresAt      time.Time `json:"expires_at"`
}

// GeoInfo contains geographic information
type GeoInfo struct {
	Country  string  `json:"country"`
	Province string  `json:"province"`
	City     string  `json:"city"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
}

// Annotation contains multi-dimensional asset annotations
type Annotation struct {
	IsExpired              bool     `json:"is_expired"`
	RiskLevel              string   `json:"risk_level"`
	RiskFactors            []string `json:"risk_factors"`
	Freshness              float64  `json:"freshness"`
	CrossVerified          bool     `json:"cross_verified"`
	VerificationStatus     string   `json:"verification_status"`
	VerificationConfidence float64  `json:"verification_confidence"`
	Geo                    *GeoInfo `json:"geo,omitempty"`
	Tags                   []string `json:"tags,omitempty"`
}





