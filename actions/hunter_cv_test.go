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

func TestApplyHunterCVPatchPreventsIDAndENBulletAndEntryDuplication(t *testing.T) {
	profile := &models.CandidateProfile{
		FullName: "Faiz Nala",
		Experiences: db.NewJSON([]models.WorkExperience{
			{
				ID:         "exp-1",
				Company:    "Freelance",
				Role:       "Freelance Software Developer",
				Period:     "Apr 2026 - Present",
				Highlights: []string{"Merancang sistem pemesanan tiket", "Mengimplementasikan booking engine"},
			},
			{
				ID:         "exp-2",
				Company:    "PT Ada Ide Langsung Jalan",
				Role:       "Fullstack Developer Intern",
				Period:     "Jul 2025 - Dec 2025",
				Highlights: []string{"Membangun ERP internal", "Mengintegrasikan PostgreSQL dan Neo4j"},
			},
		}),
		Projects: db.NewJSON([]models.ProjectItem{
			{
				ID:         "proj-1",
				Name:       "BloomUp - Interactive E-Learning Platform",
				Period:     "Nov 2025 - Jun 2026",
				Highlights: []string{"Membangun platform Hono.js"},
			},
		}),
		Education: db.NewJSON([]models.EducationItem{
			{
				ID:         "edu-1",
				School:     "Politeknik Negeri Malang",
				Degree:     "S.Tr. Sistem Informasi Bisnis",
				Year:       "2022-2026",
				Highlights: []string{"Fokus: Rekayasa Perangkat Lunak"},
			},
		}),
		Certifications: db.NewJSON([]models.CertificationItem{
			{ID: "cert-1", Name: "TOEIC", Issuer: "TOEIC", IssueDate: "2026"},
		}),
	}

	applyHunterCVPatch(profile, &ai.HunterCVPatch{
		Mode: "merge",
		Experiences: []models.WorkExperience{
			{
				Company:    "Freelance",
				Role:       "Senior Fullstack Developer",
				Period:     "Apr 2026 - Present",
				Highlights: []string{"Designed ticket booking system", "Implemented booking engine"},
			},
			{
				ID:         "exp-2",
				Company:    "PT Ada Ide Langsung Jalan",
				Role:       "Fullstack Developer Intern",
				Period:     "Jul 2025 - Dec 2025",
				Highlights: []string{"Built internal ERP", "Integrated PostgreSQL and Neo4j"},
			},
		},
		Projects: []models.ProjectItem{
			{
				Name:       "BloomUp - Adaptive E-Learning Platform",
				Period:     "Nov 2025 - Jun 2026",
				Highlights: []string{"Built Hono.js platform"},
			},
		},
		Education: []models.EducationItem{
			{
				School:     "Politeknik Negeri Malang (State Polytechnic of Malang)",
				Degree:     "Associate Degree in Business Information Systems",
				Year:       "2022-2026",
				Highlights: []string{"Focus: Software Engineering"},
			},
		},
		Certifications: []models.CertificationItem{
			{Name: "TOEIC (English Proficiency)", Issuer: "ETS", IssueDate: "2026"},
		},
	})

	if len(profile.Experiences.V) != 2 {
		t.Fatalf("expected 2 deduplicated experiences, got %d: %+v", len(profile.Experiences.V), profile.Experiences.V)
	}
	if profile.Experiences.V[0].Role != "Senior Fullstack Developer" {
		t.Fatalf("expected role updated in place, got %q", profile.Experiences.V[0].Role)
	}
	if len(profile.Experiences.V[0].Highlights) != 2 || profile.Experiences.V[0].Highlights[0] != "Designed ticket booking system" {
		t.Fatalf("expected translated bullets to replace ID bullets, got %+v", profile.Experiences.V[0].Highlights)
	}
	if len(profile.Projects.V) != 1 || profile.Projects.V[0].Name != "BloomUp - Adaptive E-Learning Platform" || len(profile.Projects.V[0].Highlights) != 1 {
		t.Fatalf("expected project merged and translated cleanly, got %+v", profile.Projects.V)
	}
	if len(profile.Education.V) != 1 || len(profile.Education.V[0].Highlights) != 1 {
		t.Fatalf("expected education merged and translated cleanly, got %+v", profile.Education.V)
	}
	if len(profile.Certifications.V) != 1 || profile.Certifications.V[0].Issuer != "ETS" {
		t.Fatalf("expected certification merged cleanly, got %+v", profile.Certifications.V)
	}
}

func TestApplyHunterCVPatchHighlightsModesAndAmbiguityGuard(t *testing.T) {
	profile := &models.CandidateProfile{
		Experiences: db.NewJSON([]models.WorkExperience{
			{
				ID:         "exp-1",
				Company:    "Acme",
				Role:       "Engineer",
				Period:     "2022 - 2023",
				Highlights: []string{"Old 1", "Old 2", "Old 3"},
			},
			{
				ID:         "exp-2",
				Company:    "Acme",
				Role:       "Senior Engineer",
				Period:     "2024 - Present",
				Highlights: []string{"Lead 1", "Lead 2"},
			},
		}),
	}

	// Single incoming bullet without highlights_mode appends instead of wiping existing 3.
	applyHunterCVPatch(profile, &ai.HunterCVPatch{
		Mode: "merge",
		Experiences: []models.WorkExperience{
			{ID: "exp-1", Company: "Acme", Role: "Engineer", Period: "2022 - 2023", Highlights: []string{"Added 4"}},
		},
	})
	if len(profile.Experiences.V[0].Highlights) != 4 {
		t.Fatalf("expected single bullet appended to 4, got %+v", profile.Experiences.V[0].Highlights)
	}

	// Explicit highlights_mode="replace" replaces even when fewer bullets are provided.
	applyHunterCVPatch(profile, &ai.HunterCVPatch{
		Mode:           "merge",
		HighlightsMode: "replace",
		Experiences: []models.WorkExperience{
			{ID: "exp-1", Company: "Acme", Role: "Engineer", Period: "2022 - 2023", Highlights: []string{"Clean 1"}},
		},
	})
	if len(profile.Experiences.V[0].Highlights) != 1 || profile.Experiences.V[0].Highlights[0] != "Clean 1" {
		t.Fatalf("expected explicit replace to set 1 bullet, got %+v", profile.Experiences.V[0].Highlights)
	}

	// Distinct period at the same company must NOT merge into either existing Acme entry.
	applyHunterCVPatch(profile, &ai.HunterCVPatch{
		Mode: "merge",
		Experiences: []models.WorkExperience{
			{Company: "Acme", Role: "Intern", Period: "2021 - 2022", Highlights: []string{"Intern task"}},
		},
	})
	if len(profile.Experiences.V) != 3 {
		t.Fatalf("expected 3 distinct experiences for different periods at same company, got %+v", profile.Experiences.V)
	}

	// Replace mode deduplicates repeated items and bullets.
	applyHunterCVPatch(profile, &ai.HunterCVPatch{
		Mode: "replace",
		Experiences: []models.WorkExperience{
			{Company: "Beta", Role: "Dev", Period: "2025", Highlights: []string{"Shipped X", "shipped x"}},
			{Company: "Beta", Role: "Dev", Period: "2025", Highlights: []string{"Duplicate"}},
		},
	})
	if len(profile.Experiences.V) != 1 || len(profile.Experiences.V[0].Highlights) != 1 {
		t.Fatalf("expected replace mode to dedupe entries and bullets, got %+v", profile.Experiences.V)
	}

	unverified := ai.FindUnverifiedNumericClaims("Built Go APIs in 2025", "Built Go APIs achieving 95% coverage and $15k MRR")
	if len(unverified) == 0 {
		t.Fatalf("expected unverified numeric claims to be flagged")
	}
}
