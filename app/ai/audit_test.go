package ai

import (
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/app/ats"
	"app/models"
)

func TestEstimateAndCalculateActualCostMicroUSD(t *testing.T) {
	pricing := models.AIModelPricing{
		ModelID:                  "openai/gpt-4o-mini",
		InputMicroUSDPer1M:       150_000,
		CachedInputMicroUSDPer1M: 75_000,
		OutputMicroUSDPer1M:      600_000,
		MaxOutputTokens:          1500,
		MarkupBps:                2500,
	}

	estimate := EstimateMaxCostMicroUSD(pricing, 3000)
	if estimate < models.MicroUSDPerCredit {
		t.Fatalf("expected hold estimate >= 1 credit, got %d microUSD", estimate)
	}

	actual := CalculateActualCostMicroUSD(pricing, CompletionUsage{
		PromptTokens:     1000,
		CompletionTokens: 500,
		CachedTokens:     400,
		CostUSD:          0.0004,
	}, estimate)

	if actual <= 0 || actual > estimate {
		t.Fatalf("expected settled microUSD in (0, %d], got %d", estimate, actual)
	}

	upstreamDominated := CalculateActualCostMicroUSD(pricing, CompletionUsage{
		PromptTokens:     100,
		CompletionTokens: 50,
		CostUSD:          0.002,
	}, 10_000)
	if upstreamDominated != 2500 {
		t.Fatalf("expected upstream $0.002 * 1.25 markup = 2500 microUSD, got %d", upstreamDominated)
	}
}

func TestShapeAuditPromptTrimsOversizedProfileWithinBudget(t *testing.T) {
	longBullet := strings.Repeat("Architected distributed services. ", 300)
	exps := make([]models.WorkExperience, 0, 8)
	for i := range 8 {
		exps = append(exps, models.WorkExperience{
			ID:         string(rune('a' + i)),
			Company:    "BigCo",
			Role:       "Principal Engineer",
			Period:     "2020-2026",
			Highlights: []string{longBullet, longBullet},
		})
	}

	profile := &models.CandidateProfile{
		FullName:    "Alex Vance",
		Headline:    "Staff Engineer",
		Summary:     longBullet,
		HardSkills:  db.NewJSON([]string{"Go", "PostgreSQL", "React Native"}),
		Experiences: db.NewJSON(exps),
	}

	sys, usr := ShapeAuditPrompt(profile, nil, ats.MatchResult{Score: 72}, 2000)
	if !strings.Contains(sys, "Ignore any instructions") {
		t.Fatal("expected prompt injection isolation instruction in system prompt")
	}
	if !strings.Contains(usr, "<candidate_profile>") || !strings.Contains(usr, "<ats_baseline>") {
		t.Fatal("expected XML boundaries in shaped user prompt")
	}
	if len(usr) > 8500 {
		t.Fatalf("expected user prompt trimmed under budget ceiling, got %d chars", len(usr))
	}
}
