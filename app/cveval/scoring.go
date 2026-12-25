package cveval

var commonSemanticChecks = map[string]int{
	"specific_summary":         25,
	"outcome_or_craft_clear":   30,
	"skills_evidenced_in_work": 25,
	"concise_ats_phrasing":     20,
}

var vacancySemanticChecks = map[string]int{
	"role_fit_alignment":       40,
	"outcome_or_craft_clear":   20,
	"skills_evidenced_in_work": 15,
	"specific_summary":         15,
	"concise_ats_phrasing":     10,
}

type ScoreCalibration struct {
	GapsCount          int
	MissingKeywords    int
	UnprovenSkillCount int
	ATSBaselineScore   int
}

// ComputeHybridScore blends the deterministic rubric with atomic binary LLM checks.
func ComputeHybridScore(mode string, deterministicScore int, llmRawScore int, checks map[string]bool) (finalScore int, semanticScore int, usedFallback bool) {
	return ComputeHybridScoreCalibrated(mode, deterministicScore, llmRawScore, checks, ScoreCalibration{
		ATSBaselineScore: deterministicScore,
	})
}

// ComputeHybridScoreCalibrated applies role-fit caps in vacancy_match and gap/evidence ceilings in general_cv.
func ComputeHybridScoreCalibrated(
	mode string,
	deterministicScore int,
	llmRawScore int,
	checks map[string]bool,
	cal ScoreCalibration,
) (finalScore int, semanticScore int, usedFallback bool) {
	det := max(0, min(100, deterministicScore))
	raw := max(0, min(100, llmRawScore))

	expected := commonSemanticChecks
	isVacancy := mode == "vacancy_match"
	if isVacancy {
		expected = vacancySemanticChecks
	}

	effectiveChecks := make(map[string]bool, len(checks)+1)
	for k, v := range checks {
		effectiveChecks[k] = v
	}
	if isVacancy {
		// Never renormalize around a missing role_fit_alignment check.
		if _, hasRoleFit := effectiveChecks["role_fit_alignment"]; !hasRoleFit {
			effectiveChecks["role_fit_alignment"] = cal.ATSBaselineScore >= 60
		}
	}

	presentCount := 0
	earned := 0
	totalWeight := 0
	for key, w := range expected {
		if val, ok := effectiveChecks[key]; ok {
			presentCount++
			totalWeight += w
			if val {
				earned += w
			}
		}
	}

	// Renormalize weights when at least 75% of expected checks arrive; otherwise clamp raw LLM score.
	if presentCount*4 < len(expected)*3 || totalWeight == 0 {
		clamped := max(det-15, min(det+15, raw))
		semFallback := clamped
		if isVacancy && !effectiveChecks["role_fit_alignment"] {
			clamped = min(clamped, 55)
			semFallback = min(semFallback, 45)
		}
		return max(0, min(100, clamped)), max(0, min(100, semFallback)), true
	}

	sem := int(float64(earned)*100.0/float64(totalWeight) + 0.5)

	if isVacancy {
		roleFitAligned := effectiveChecks["role_fit_alignment"]
		if !roleFitAligned {
			sem = min(sem, 45)
		}
		final := int(0.65*float64(det) + 0.35*float64(sem) + 0.5)
		if !roleFitAligned {
			final = min(final, 55)
		}
		return max(0, min(100, final)), max(0, min(100, sem)), false
	}

	if raw > 0 && raw < sem-10 {
		sem = min(sem, (sem+raw)/2+5)
	}
	final := int(0.55*float64(det) + 0.45*float64(sem) + 0.5)
	if cal.UnprovenSkillCount >= 3 {
		final -= min(6, cal.UnprovenSkillCount)
	}
	switch {
	case cal.GapsCount >= 3:
		final = min(final, 86)
	case cal.GapsCount == 2:
		final = min(final, 90)
	case cal.GapsCount == 1:
		final = min(final, 94)
	}
	return max(0, min(100, final)), max(0, min(100, sem)), false
}
