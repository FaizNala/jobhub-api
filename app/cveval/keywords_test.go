package cveval

import (
	"slices"
	"testing"
)

func TestSanitizeSkillTerms(t *testing.T) {
	raw := []string{
		"5+ years of backend/software engineering experience with senior ownership",
		"Structured outputs and human-escalation/fallback patterns",
		"Cloud deployment proof (AWS or GCP region/service)",
		"LLM evaluation design (factual grounding, conversation context, retries)",
		"- Kubernetes",
		"Java",
		"  kotlin  ",
		"Distributed Systems",
		"Retrieval-Augmented Generation",
		"CI/CD",
		"AWS",
		"PyTorch",
		"kubernetes",
		"3 tahun pengalaman membangun API skala besar.",
		"Strong understanding of microservices",
		"x",
	}

	got := SanitizeSkillTerms(raw, 6)
	want := []string{
		"LLM evaluation design",
		"Kubernetes",
		"Java",
		"kotlin",
		"Distributed Systems",
		"Retrieval-Augmented Generation",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("SanitizeSkillTerms capped got=%#v want=%#v", got, want)
	}

	all := SanitizeSkillTerms(raw, 0)
	if !slices.Contains(all, "CI/CD") || !slices.Contains(all, "AWS") || !slices.Contains(all, "PyTorch") {
		t.Fatalf("expected valid short skills kept, got=%#v", all)
	}
	for _, bad := range []string{
		"5+ years of backend/software engineering experience with senior ownership",
		"Structured outputs and human-escalation/fallback patterns",
		"Cloud deployment proof (AWS or GCP region/service)",
		"Cloud deployment proof",
		"3 tahun pengalaman membangun API skala besar.",
		"Strong understanding of microservices",
		"x",
	} {
		if slices.Contains(all, bad) {
			t.Fatalf("expected prose term rejected: %q in %#v", bad, all)
		}
	}
}
