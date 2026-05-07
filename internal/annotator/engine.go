package annotator

import (
	"github.com/unimap-icp-hunter/project/internal/model"
)

// AnnotationEngine performs multi-dimensional asset annotation
type AnnotationEngine struct {
	TimeAnnotator        *TimeAnnotator
	ConfidenceAnnotator  *ConfidenceAnnotator
	RiskAnnotator        *RiskAnnotator
	CorrelationAnnotator *CorrelationAnnotator
}

// NewAnnotationEngine creates a new annotation engine
func NewAnnotationEngine() *AnnotationEngine {
	return &AnnotationEngine{
		TimeAnnotator:        NewTimeAnnotator(),
		ConfidenceAnnotator:  NewConfidenceAnnotator(),
		RiskAnnotator:        NewRiskAnnotator(),
		CorrelationAnnotator: NewCorrelationAnnotator(),
	}
}

// Annotate performs all annotations on an asset
func (e *AnnotationEngine) Annotate(asset *model.Asset) *model.Asset {
	if asset == nil {
		return asset
	}

	asset.Annotations = &model.Annotation{}

	e.TimeAnnotator.Annotate(asset)
	e.ConfidenceAnnotator.Annotate(asset)
	e.RiskAnnotator.Annotate(asset)
	e.CorrelationAnnotator.Annotate(asset)

	return asset
}

// AnnotateBatch annotates multiple assets
func (e *AnnotationEngine) AnnotateBatch(assets []*model.Asset) []*model.Asset {
	for _, asset := range assets {
		e.Annotate(asset)
	}
	return assets
}

// TimeAnnotator handles time-related annotations
type TimeAnnotator struct {
	MaxFreshnessDays int
}

// NewTimeAnnotator creates a new time annotator
func NewTimeAnnotator() *TimeAnnotator {
	return &TimeAnnotator{
		MaxFreshnessDays: 30,
	}
}

// Annotate adds time-related annotations
func (t *TimeAnnotator) Annotate(asset *model.Asset) {
	if asset.Annotations == nil {
		return
	}

	if !asset.LastSeen.IsZero() && !asset.VerifiedTime.IsZero() {
		gap := asset.VerifiedTime.Sub(asset.LastSeen)
		asset.TimeGapDays = int(gap.Hours() / 24)
		asset.Annotations.IsExpired = asset.TimeGapDays > t.MaxFreshnessDays

		if asset.TimeGapDays == 0 {
			asset.Annotations.Freshness = 1.0
		} else if asset.TimeGapDays <= 7 {
			asset.Annotations.Freshness = 0.8
		} else if asset.TimeGapDays <= 30 {
			asset.Annotations.Freshness = 0.5
		} else {
			asset.Annotations.Freshness = 0.2
		}
	}
}

// ConfidenceAnnotator handles confidence score annotations
type ConfidenceAnnotator struct {
}

// NewConfidenceAnnotator creates a new confidence annotator
func NewConfidenceAnnotator() *ConfidenceAnnotator {
	return &ConfidenceAnnotator{}
}

// Annotate adds confidence annotations
func (c *ConfidenceAnnotator) Annotate(asset *model.Asset) {
	if asset.Annotations == nil || asset.Verification == nil {
		return
	}

	asset.Annotations.CrossVerified = len(asset.Sources) > 1

	if asset.Verification.Status == "open" {
		asset.Annotations.VerificationStatus = "verified"

		baseConfidence := asset.Verification.Confidence
		if asset.Annotations.CrossVerified {
			baseConfidence = min(baseConfidence+0.05, 1.0)
		}

		asset.Annotations.VerificationConfidence = baseConfidence
	} else if asset.Verification.Status == "closed" {
		asset.Annotations.VerificationStatus = "dead"
		asset.Annotations.VerificationConfidence = 0.9
	} else {
		asset.Annotations.VerificationStatus = "unknown"
		asset.Annotations.VerificationConfidence = 0.5
	}
}

// RiskAnnotator handles risk level annotations
type RiskAnnotator struct {
	RiskRules []RiskRule
}

// RiskRule defines a risk assessment rule
type RiskRule struct {
	Name        string
	Condition   func(asset *model.Asset) bool
	RiskLevel   string
	RiskFactor  string
}

// NewRiskAnnotator creates a new risk annotator
func NewRiskAnnotator() *RiskAnnotator {
	return &RiskAnnotator{
		RiskRules: DefaultRiskRules(),
	}
}

// DefaultRiskRules returns standard risk rules
func DefaultRiskRules() []RiskRule {
	return []RiskRule{
		{
			Name:      "exposed_database",
			RiskLevel: "critical",
			Condition: func(a *model.Asset) bool {
				return (a.Port == 3306 || a.Port == 5432 || a.Port == 6379 || a.Port == 27017) &&
					a.Verification != nil && a.Verification.Status == "open"
			},
			RiskFactor: "exposed_database_service",
		},
		{
			Name:      "exposed_ssh",
			RiskLevel: "high",
			Condition: func(a *model.Asset) bool {
				return a.Port == 22 && a.Verification != nil && a.Verification.Status == "open"
			},
			RiskFactor: "exposed_ssh_service",
		},
		{
			Name:      "exposed_http",
			RiskLevel: "medium",
			Condition: func(a *model.Asset) bool {
				return (a.Port == 80 || a.Port == 443 || a.Port == 8080) &&
					a.Verification != nil && a.Verification.Status == "open"
			},
			RiskFactor: "exposed_http_service",
		},
		{
			Name:      "outdated_service",
			RiskLevel: "medium",
			Condition: func(a *model.Asset) bool {
				return a.Verification != nil && a.TimeGapDays > 30
			},
			RiskFactor: "outdated_service_version",
		},
	}
}

// Annotate adds risk annotations
func (r *RiskAnnotator) Annotate(asset *model.Asset) {
	if asset.Annotations == nil {
		return
	}

	riskFactors := make([]string, 0)
	highestRisk := "low"

	for _, rule := range r.RiskRules {
		if rule.Condition(asset) {
			riskFactors = append(riskFactors, rule.RiskFactor)

			if riskLevelGreater(rule.RiskLevel, highestRisk) {
				highestRisk = rule.RiskLevel
			}
		}
	}

	asset.Annotations.RiskLevel = highestRisk
	asset.Annotations.RiskFactors = riskFactors
}

// CorrelationAnnotator handles asset correlation annotations
type CorrelationAnnotator struct {
}

// NewCorrelationAnnotator creates a new correlation annotator
func NewCorrelationAnnotator() *CorrelationAnnotator {
	return &CorrelationAnnotator{}
}

// Annotate adds correlation annotations
func (c *CorrelationAnnotator) Annotate(asset *model.Asset) {
	if asset.Annotations == nil {
		return
	}

	tags := make([]string, 0)

	if asset.Verification != nil {
		if asset.Verification.Service != "" {
			tags = append(tags, asset.Verification.Service)
		}
	}

	if asset.Protocol != "" {
		tags = append(tags, asset.Protocol)
	}

	if asset.Source != "" {
		tags = append(tags, asset.Source)
	}

	if asset.Annotations.Geo != nil && asset.Annotations.Geo.Country != "" {
		tags = append(tags, asset.Annotations.Geo.Country)
	}

	asset.Annotations.Tags = tags
}

func min(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func riskLevelGreater(level1, level2 string) bool {
	levels := map[string]int{
		"low":      0,
		"medium":   1,
		"high":     2,
		"critical": 3,
	}

	return levels[level1] > levels[level2]
}
