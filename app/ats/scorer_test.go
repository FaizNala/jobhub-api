package ats

import "testing"

func TestScoreMatchComputesKeywordsAndBoundedScore(t *testing.T) {
	result := ScoreMatch(
		CandidateSnapshot{
			Headline:            "Senior Go & React Native Engineer",
			Summary:             "Built scalable backend APIs in Go and PostgreSQL plus mobile apps in TypeScript and Expo.",
			Skills:              []string{"TypeScript", "React Native"},
			HardSkills:          []string{"Go", "PostgreSQL"},
			ExperienceHighlight: []string{"Cut API p95 latency by 40%"},
		},
		VacancySnapshot{
			Company:      "Uber",
			Title:        "Senior Mobile Engineer",
			Tags:         []string{"React Native", "TypeScript", "GraphQL"},
			Requirements: []string{"PostgreSQL"},
		},
	)

	if result.Score < 70 || result.Score > 100 {
		t.Fatalf("expected bounded score between 70 and 100, got %d", result.Score)
	}
	if len(result.MatchedKeywords) != 3 {
		t.Fatalf("expected 3 matched keywords, got %v", result.MatchedKeywords)
	}
	if len(result.MissingKeywords) != 1 || result.MissingKeywords[0] != "GraphQL" {
		t.Fatalf("expected MissingKeywords=[GraphQL], got %v", result.MissingKeywords)
	}
	if len(result.Suggestions) == 0 {
		t.Fatal("expected at least one actionable suggestion")
	}
}

func TestScoreMatchHandlesMultiWordRequirementsAndTargetRoles(t *testing.T) {
	result := ScoreMatch(
		CandidateSnapshot{
			HardSkills:  []string{"Product Strategy", "SQL"},
			TargetRoles: []string{"Product & Project Management"},
		},
		VacancySnapshot{
			Title:        "Technical Product Manager",
			Requirements: []string{"3+ years experience driving Product Strategy and roadmap"},
			Tags:         []string{"GraphQL"},
		},
	)

	if len(result.MatchedKeywords) != 1 || result.MatchedKeywords[0] != "3+ years experience driving Product Strategy and roadmap" {
		t.Fatalf("expected multi-word requirement matched via token/skill, got %v", result.MatchedKeywords)
	}
	if len(result.MissingKeywords) != 1 || result.MissingKeywords[0] != "GraphQL" {
		t.Fatalf("expected GraphQL to stay missing, got %v", result.MissingKeywords)
	}
	if result.Score <= 0 {
		t.Fatalf("expected positive ATS score, got %d", result.Score)
	}
}
