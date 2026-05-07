package annotator_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/unimap-icp-hunter/project/internal/annotator"
	"github.com/unimap-icp-hunter/project/internal/model"
)

func TestAnnotationEngine_Annotate(t *testing.T) {
 eng := annotator.NewAnnotationEngine()

	asset := &model.Asset{
		IP:           "1.2.3.4",
		Port:         80,
		Source:       "fofa",
		Sources:      []string{"fofa", "hunter"},
		LastSeen:     time.Now().Add(-5 * 24 * time.Hour),
		VerifiedTime: time.Now(),
		Verification: &model.Verification{
			Status:     "open",
			Confidence: 0.95,
		},
	}

	result := eng.Annotate(asset)

	assert.NotNil(t, result.Annotations)
	assert.False(t, result.Annotations.IsExpired)
	assert.True(t, result.Annotations.CrossVerified)
	assert.Equal(t, "verified", result.Annotations.VerificationStatus)
	assert.Contains(t, result.Annotations.Tags, "fofa")
}

func TestAnnotationEngine_RiskAnnotation(t *testing.T) {
	eng := annotator.NewAnnotationEngine()

	asset := &model.Asset{
		IP:   "1.2.3.4",
		Port: 3306,
		Verification: &model.Verification{
			Status: "open",
		},
	}

 result := eng.Annotate(asset)

	assert.Equal(t, "critical", result.Annotations.RiskLevel)
	assert.Contains(t, result.Annotations.RiskFactors, "exposed_database_service")
}

func TestAnnotationEngine_Freshness(t *testing.T) {
	eng := annotator.NewAnnotationEngine()

	asset := &model.Asset{
		LastSeen:     time.Now().Add(-3 * 24 * time.Hour),
		VerifiedTime: time.Now(),
	}

 result := eng.Annotate(asset)

 assert.True(t, result.Annotations.Freshness >= 0.8)
}
