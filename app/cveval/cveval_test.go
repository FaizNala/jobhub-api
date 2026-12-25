package cveval

import (
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/models"
)

func TestAnalyzeCVHandlesPlaceholdersDuplicatesAndNonTechCVs(t *testing.T) {
	badDoc := &models.CVDocument{
		Headline:   "Backend Engineer",
		Summary:    "Experienced engineer building APIs [isi angka] and improving workflows.",
		HardSkills: db.NewJSON([]string{"Go"}),
		Experiences: db.NewJSON([]models.WorkExperience{
			{
				ID:      "exp-1",
				Company: "Acme",
				Role:    "Engineer",
				Highlights: []string{
					"Reduced manual processing time by [X]% pending measurement",
					"Built RESTful API using Golang Fiber and Clean Architecture for enterprise records",
					"Built RESTful API using Golang Fiber and Clean Architecture for enterprise records",
				},
			},
		}),
	}

	diag := AnalyzeCV(nil, badDoc, 0, false)
	codes := make([]string, 0, len(diag.Issues))
	for _, iss := range diag.Issues {
		codes = append(codes, iss.Code)
	}
	if !slices.Contains(codes, "placeholder_leak") {
		t.Fatalf("expected placeholder_leak issue, got %v", codes)
	}
	if !slices.Contains(codes, "duplicate_bullet") {
		t.Fatalf("expected duplicate_bullet issue, got %v", codes)
	}

	cleanDoc := *badDoc
	cleanDoc.Summary = "Experienced backend engineer building reliable Go APIs and PostgreSQL systems for internal operations."
	cleanDoc.Experiences = db.NewJSON([]models.WorkExperience{
		{
			ID:      "exp-1",
			Company: "Acme",
			Role:    "Engineer",
			Highlights: []string{
				"Built RESTful API using Golang Fiber and Clean Architecture across 500+ enterprise records.",
				"Designed RBAC workflows and PostgreSQL schema migrations with automated tests.",
			},
		},
	})
	cleanDiag := AnalyzeCV(nil, &cleanDoc, 0, false)
	if cleanDiag.DeterministicScore <= diag.DeterministicScore {
		t.Fatalf("expected fixing placeholders/duplicates to raise deterministic score (%d -> %d)", diag.DeterministicScore, cleanDiag.DeterministicScore)
	}

	// Sequential Barista roles at different cafes with legitimate similar phrasing should not crash or flag mixed ID/EN.
	baristaDoc := &models.CVDocument{
		Headline:   "Specialty Coffee Barista",
		Summary:    "Barista berpengalaman menangani espresso dial-in, latte art, food safety, dan pelayanan pelanggan di coffee bar.",
		HardSkills: db.NewJSON([]string{"Espresso", "Latte Art", "POS", "Food Safety"}),
		SoftSkills: db.NewJSON([]string{"Customer Service", "Teamwork"}),
		Experiences: db.NewJSON([]models.WorkExperience{
			{ID: "b1", Company: "Kopi Satu", Role: "Barista", Highlights: []string{"Prepared espresso drinks and calibrated grinders daily."}},
			{ID: "b2", Company: "Kopi Dua", Role: "Barista", Highlights: []string{"Served 150 cups/day and maintained food safety standards."}},
		}),
	}
	bDiag := AnalyzeCV(nil, baristaDoc, 0, false)
	for _, iss := range bDiag.Issues {
		if iss.Code == "placeholder_leak" || iss.Code == "language_mixing" {
			t.Fatalf("unexpected false-positive issue on Barista ID+EN CV: %+v", iss)
		}
	}
	if HasPlaceholder("UI/UX Designer with 10x focus on OS X and X (Twitter) using [Go, React]") {
		t.Fatal("HasPlaceholder false-positived on valid tech/product terms")
	}
}

func TestCanonicalNumericGroundingAndScopedEntityChecks(t *testing.T) {
	baseline := "Scaled API to 10K daily requests with 99,9% uptime, Rp 2 M budget, 3 tahun pengalaman, OAuth 2.0."
	equivalent := "Served 10,000 daily requests (10 ribu) with 99.9% uptime, Rp 2 miliar budget, 3 years experience, using Java 21 and PostgreSQL 16."
	if got := FindUnverifiedClaims(baseline, equivalent); len(got) != 0 {
		t.Fatalf("expected equivalent formats and whitelisted versions to pass, got %v", got)
	}
	if got := FindUnverifiedClaims("Built APIs in Go.", "Delivered ISO 27001 compliance with 24/7 uptime."); len(got) == 0 {
		t.Fatal("expected fabricated compliance/SLA metrics (ISO 27001, 24/7) to be flagged")
	}
	if got := FindUnverifiedClaims("Built Go APIs in 1.5 seconds.", "1.500 seconds"); len(got) != 0 {
		t.Fatalf("expected 1.500 seconds to match 1.5 seconds in non-ID context, got %v", got)
	}
	if got := FindUnverifiedClaims("Latte art barista.", "V60, S3, EC2, ES6, GPT4."); len(got) != 0 {
		t.Fatalf("expected alphanumeric identifiers V60/S3/EC2/ES6/GPT4 not to be flagged, got %v", got)
	}
	if got := FindUnverifiedClaims("Built Go APIs.", "Achieved p99 latency."); len(got) == 0 {
		t.Fatal("expected fabricated p99 SLA claim to be flagged")
	}

	// Single-digit team count invention must be caught.
	if got := FindUnverifiedClaims("Built APIs in Go.", "Managed 5 backend teams and 8 engineers."); len(got) == 0 {
		t.Fatal("expected single-digit team/engineer inventions to be flagged")
	}

	// Cross-currency magnitude guard: Rp 2 M (miliar = 2e9) must NOT verify English 2M (million = 2e6).
	if got := FindUnverifiedClaims("Managed Rp 2 M project budget.", "Served 2M users."); len(got) == 0 {
		t.Fatal("expected Rp 2 M vs 2M mismatch to be flagged")
	}

	// Cross-entity metric transplant must be caught by BuildEntityCorpus.
	doc := &models.CVDocument{
		Headline: "Software Engineer",
		Summary:  "Backend engineer.",
		Experiences: db.NewJSON([]models.WorkExperience{
			{ID: "exp-1", Company: "Alpha", Role: "Dev", Highlights: []string{"Maintained Go billing APIs."}},
		}),
		Projects: db.NewJSON([]models.ProjectItem{
			{ID: "proj-1", Name: "SideApp", Highlights: []string{"Cut load time by 65%."}},
		}),
	}
	corpus := BuildEntityCorpus(nil, doc, "experience", "exp-1")
	if got := FindUnverifiedClaims(corpus, "Maintained Go billing APIs, cutting load time by 65%."); len(got) == 0 {
		t.Fatal("expected 65% transplanted from proj-1 onto exp-1 to be flagged")
	}
}

func TestFinalizeAuditRewritesCanonicalizesDropsAndFlags(t *testing.T) {
	bIdx := 0
	doc := &models.CVDocument{
		Headline: "Backend Engineer",
		Summary:  "Builds Go APIs.",
		Experiences: db.NewJSON([]models.WorkExperience{
			{ID: "exp-1", Company: "CorePay", Role: "Engineer", Highlights: []string{"Built Go billing APIs for enterprise teams."}},
		}),
	}
	rewrites := []models.CVAuditRewrite{
		{
			Section:     "Experience",
			TargetType:  "experience",
			SourceID:    "exp-1",
			BulletIndex: &bIdx,
			Original:    "Built Go billing APIs...",
			Suggested:   "Engineered Go billing APIs supporting enterprise teams with clean architecture.",
		},
		{
			Section:     "Experience",
			TargetType:  "experience",
			SourceID:    "exp-1",
			BulletIndex: &bIdx,
			Original:    "Built Go billing APIs for enterprise teams.",
			Suggested:   "Improved billing latency by [X]% pending measurement.",
		},
		{
			Section:     "Experience",
			TargetType:  "experience",
			SourceID:    "exp-1",
			BulletIndex: &bIdx,
			Original:    "Built Go billing APIs for enterprise teams.",
			Suggested:   "Engineered billing APIs for enterprise teams.",
		},
		{
			Section:     "Experience",
			TargetType:  "experience",
			SourceID:    "exp-1",
			BulletIndex: &bIdx,
			Original:    "Built Go billing APIs for enterprise teams.",
			Suggested:   "Engineered Go billing APIs cutting latency by 40%.",
		},
	}

	kept, dropped := FinalizeAuditRewrites(nil, doc, []string{"Go"}, []string{"Python", "LLM"}, rewrites)
	if len(kept) != 2 {
		t.Fatalf("expected 2 kept rewrites (1 verified + 1 flagged), got %d (kept=%+v dropped=%v)", len(kept), kept, dropped)
	}
	if kept[0].Original != "Built Go billing APIs for enterprise teams." || kept[0].Verified == nil || !*kept[0].Verified {
		t.Fatalf("expected canonicalized verified rewrite[0], got %+v", kept[0])
	}
	if kept[1].Verified == nil || *kept[1].Verified || len(kept[1].UnverifiedClaims) == 0 {
		t.Fatalf("expected unverified 40%% rewrite[1] kept and flagged, got %+v", kept[1])
	}
	if !slices.ContainsFunc(dropped, func(s string) bool { return strings.Contains(s, "placeholder_in_suggestion") }) {
		t.Fatalf("expected placeholder rewrite dropped, got %v", dropped)
	}
	if !slices.ContainsFunc(dropped, func(s string) bool { return strings.Contains(s, "dropped_keyword:Go") }) {
		t.Fatalf("expected rewrite dropping matched ATS keyword Go dropped, got %v", dropped)
	}

	techKept, _ := FinalizeAuditRewrites(nil, doc, []string{"Go"}, []string{"Python", "LLM"}, []models.CVAuditRewrite{
		{
			Section:     "Experience",
			TargetType:  "experience",
			SourceID:    "exp-1",
			BulletIndex: &bIdx,
			Original:    "Built Go billing APIs for enterprise teams.",
			Suggested:   "Engineered Go and Python LLM billing APIs for enterprise teams.",
		},
	})
	if len(techKept) != 1 || techKept[0].Verified == nil || *techKept[0].Verified {
		t.Fatalf("expected fabricated Python/LLM rewrite to be flagged unverified, got %+v", techKept)
	}
}

func TestComputeHybridScoreAndPartialFailureFallback(t *testing.T) {
	final, sem, fallback := ComputeHybridScore("vacancy_match", 80, 95, map[string]bool{
		"specific_summary":         true,
		"outcome_or_craft_clear":   true,
		"skills_evidenced_in_work": true,
		"concise_ats_phrasing":     false,
		"role_fit_alignment":       true,
	})
	if fallback || sem != 90 || final != 84 {
		t.Fatalf("unexpected hybrid score: final=%d sem=%d fallback=%t", final, sem, fallback)
	}

	// Missing role_fit_alignment must be inferred from baseline rather than renormalized away.
	finalMisaligned, semMisaligned, fallbackMisaligned := ComputeHybridScoreCalibrated("vacancy_match", 35, 90, map[string]bool{
		"specific_summary":         true,
		"outcome_or_craft_clear":   true,
		"skills_evidenced_in_work": true,
		"concise_ats_phrasing":     true,
	}, ScoreCalibration{ATSBaselineScore: 30})
	if fallbackMisaligned || semMisaligned > 45 || finalMisaligned > 55 {
		t.Fatalf("expected misaligned role_fit cap (sem<=45, final<=55), got final=%d sem=%d fallback=%t", finalMisaligned, semMisaligned, fallbackMisaligned)
	}

	// General CV with 3+ gaps cannot hit 99/100.
	finalGapped, _, _ := ComputeHybridScoreCalibrated("general_cv", 98, 95, map[string]bool{
		"specific_summary":         true,
		"outcome_or_craft_clear":   true,
		"skills_evidenced_in_work": true,
		"concise_ats_phrasing":     true,
	}, ScoreCalibration{GapsCount: 4, UnprovenSkillCount: 4})
	if finalGapped > 86 {
		t.Fatalf("expected general_cv with 4 gaps capped <=86, got %d", finalGapped)
	}

	// Fallback clamp to +-15 when fewer than 75% checks present.
	finalFallback, _, fallbackFlag := ComputeHybridScore("general_cv", 70, 99, map[string]bool{
		"specific_summary": true,
	})
	if !fallbackFlag || finalFallback != 85 {
		t.Fatalf("expected fallback clamp to 85, got final=%d fallback=%t", finalFallback, fallbackFlag)
	}
}
