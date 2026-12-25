package actions

import (
	"testing"

	"app/models"
)

func TestApplySingleAuditRewriteMatchesEllipsisTruncatedOriginal(t *testing.T) {
	fullBullet := "Designed and built the internal ERP system Jalan Kerja with Golang (Fiber) using Clean Architecture, automating SOP and document workflows across 500+ enterprise records; quantified workload reduction pending measurement\u2014supply verified figure to complete"
	truncated := "Designed and built the internal ERP system Jalan Kerja with Golang (Fiber) using Clean Architecture, automating SOP and document workflows across 500+ enterprise records; quantified workload reduction pending measurement\u2014supply verified fig..."
	replacement := "Designed and built the internal ERP system Jalan Kerja with Golang (Fiber) using Clean Architecture."

	headline := "Software Engineer"
	summary := "Backend engineer"
	idx := 0
	exps := []models.WorkExperience{
		{
			ID:         "ai-exp-2",
			Company:    "PT Ada Ide Langsung Jalan",
			Role:       "Fullstack Developer Intern",
			Highlights: []string{fullBullet},
		},
	}

	kind, ok := applySingleAuditRewrite(models.CVAuditRewrite{
		TargetType:  "experience",
		SourceID:    "ai-exp-2",
		BulletIndex: &idx,
		Original:    truncated,
		Suggested:   replacement,
	}, &headline, &summary, exps, nil)

	if !ok || kind != "experience" {
		t.Fatalf("expected truncated original to match experience bullet, got ok=%v kind=%q", ok, kind)
	}
	if exps[0].Highlights[0] != replacement {
		t.Fatalf("expected bullet replaced, got %q", exps[0].Highlights[0])
	}
}
