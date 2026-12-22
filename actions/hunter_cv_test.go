package actions

import (
	"testing"

	"go.laravel.com/db"

	"app/app/ai"
	"app/models"
)

func TestApplyHunterCVPatchMergeUpdatesScalarsAndEnrichesExistingItems(t *testing.T) {
	oldEmail := "old@example.com"
	profile := &models.CandidateProfile{
		FullName: "Faiz Nala",
		Headline: "Old Headline",
		Summary:  "Old summary text",
		Location: "Indonesia",
		Contact: &db.JSON[models.ContactInfo]{V: models.ContactInfo{
			Email:    oldEmail,
			Location: "Indonesia",
		}},
		HardSkills: db.NewJSON([]string{"Go"}),
		Skills:     db.NewJSON([]string{"Go"}),
		Experiences: db.NewJSON([]models.WorkExperience{
			{
				ID:         "exp-1",
				Company:    "PayNow",
				Role:       "Go Engineer",
				Period:     "2022 - 2024",
				Highlights: []string{"Built REST API"},
			},
		}),
	}

	linkedIn := "https://linkedin.com/in/faiz"
	mode, summary := applyHunterCVPatch(profile, &ai.HunterCVPatch{
		Mode:     "merge",
		Headline: "Senior Product Lead",
		Location: "Jakarta, Indonesia",
		Contact: &models.ContactInfo{
			LinkedIn: &linkedIn,
		},
		Experiences: []models.WorkExperience{
			{
				Company:    "PayNow",
				Role:       "Go Engineer",
				Period:     "2022 - Present",
				Highlights: []string{"Built REST API", "Cut latency by 35%"},
			},
		},
	})

	if mode != "merge" {
		t.Fatalf("expected merge mode, got %q", mode)
	}
	if profile.Location != "Jakarta, Indonesia" {
		t.Fatalf("expected existing location updated in merge mode, got %q", profile.Location)
	}
	if profile.Headline != "Senior Product Lead" {
		t.Fatalf("expected existing headline updated in merge mode, got %q", profile.Headline)
	}
	if profile.Contact == nil || profile.Contact.V.Email != oldEmail || profile.Contact.V.LinkedIn == nil || *profile.Contact.V.LinkedIn != linkedIn {
		t.Fatalf("expected contact email preserved and linkedin added, got %+v", profile.Contact)
	}
	if len(profile.Experiences.V) != 1 || len(profile.Experiences.V[0].Highlights) != 2 || profile.Experiences.V[0].Period != "2022 - Present" {
		t.Fatalf("expected matching experience enriched without duplicating, got %+v", profile.Experiences.V)
	}
	if len(summary) == 0 {
		t.Fatal("expected non-empty patch summary")
	}
}

func TestFilterAndRankHunterVacanciesMatchesTagsAndRequirements(t *testing.T) {
	descOnly := "Work on internal analytics and Kubernetes cluster observability."
	vacancies := []models.Vacancy{
		{
			ID:           1,
			Title:        "Platform Operations",
			Company:      "CloudNine",
			Tags:         db.NewJSON([]string{"Linux"}),
			Requirements: db.NewJSON([]string{"Terraform"}),
			Description:  &descOnly,
		},
		{
			ID:           2,
			Title:        "Backend Systems Architect",
			Company:      "FinScale",
			Tags:         db.NewJSON([]string{"Golang", "PostgreSQL"}),
			Requirements: db.NewJSON([]string{"Kubernetes", "Distributed Systems"}),
		},
	}

	results := filterAndRankHunterVacancies(vacancies, []string{"kubernetes", "golang"}, 8)
	if len(results) != 2 {
		t.Fatalf("expected both vacancies matched across tags/requirements/description, got %d", len(results))
	}
	if results[0].ID != 2 {
		t.Fatalf("expected tag+requirement match (#2) ranked above description-only (#1), got #%d", results[0].ID)
	}
}

func TestApplyHunterCVPatchDeduplicatesCollidingAIIDs(t *testing.T) {
	profile := &models.CandidateProfile{
		FullName: "Faiz Nala",
		Experiences: db.NewJSON([]models.WorkExperience{
			{ID: "ai-exp-1", Company: "Alpha", Role: "Engineer", Period: "2021 - 2022"},
			{ID: "ai-exp-2", Company: "Beta", Role: "Lead", Period: "2022 - 2023"},
		}),
	}

	applyHunterCVPatch(profile, &ai.HunterCVPatch{
		Mode: "merge",
		Experiences: []models.WorkExperience{
			{ID: "ai-exp-1", Company: "Gamma", Role: "Senior Engineer", Period: "2023 - 2024"},
			{ID: "ai-exp-2", Company: "Delta", Role: "Staff Engineer", Period: "2024 - Present"},
		},
	})

	if len(profile.Experiences.V) != 4 {
		t.Fatalf("expected 4 experiences after merge, got %d", len(profile.Experiences.V))
	}
	seen := make(map[string]bool, 4)
	for _, exp := range profile.Experiences.V {
		if exp.ID == "" {
			t.Fatalf("expected non-empty ID on %+v", exp)
		}
		if seen[exp.ID] {
			t.Fatalf("expected unique experience IDs, found duplicate %q in %+v", exp.ID, profile.Experiences.V)
		}
		seen[exp.ID] = true
	}
}
