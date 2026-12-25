package ats

import (
	"slices"
	"testing"
)

func TestWholeTermMatchingAvoidsFalseSubstringHitsAndSupportsTechPunctuation(t *testing.T) {
	candidate := CandidateSnapshot{
		Headline:   "Backend Engineer",
		Summary:    "Worked at Google using JavaScript, Node.js, C++, CI/CD, and .NET services.",
		HardSkills: []string{"JavaScript", "Node.js", "C++", "CI/CD", ".NET"},
	}

	vacancy := VacancySnapshot{
		Title: "Platform Engineer",
		Tags:  []string{"Go", "Java", "C", "Node.js", "C++", "CI/CD", ".NET"},
	}

	res := ScoreMatch(candidate, vacancy)

	for _, wantMissing := range []string{"Go", "Java", "C"} {
		if !slices.Contains(res.MissingKeywords, wantMissing) {
			t.Fatalf("expected %q in missing keywords, got matched=%v missing=%v", wantMissing, res.MatchedKeywords, res.MissingKeywords)
		}
	}
	for _, wantMatched := range []string{"Node.js", "C++", "CI/CD", ".NET"} {
		if !slices.Contains(res.MatchedKeywords, wantMatched) {
			t.Fatalf("expected %q in matched keywords, got matched=%v missing=%v", wantMatched, res.MatchedKeywords, res.MissingKeywords)
		}
	}
}

func TestMultiWordRequirementNeedsMajorityCoverageAndUsesFullCorpus(t *testing.T) {
	candidate := CandidateSnapshot{
		HardSkills:         []string{"REST"},
		ProjectTexts:       []string{"Built Kubernetes observability stack with Prometheus and Grafana."},
		CertificationTexts: []string{"AWS Solutions Architect"},
	}

	vacancy := VacancySnapshot{
		Title: "Backend Engineer",
		Requirements: []string{
			"Design distributed Kafka REST pipelines",
			"Kubernetes observability with Prometheus",
			"AWS Solutions Architect",
		},
	}

	res := ScoreMatch(candidate, vacancy)

	if slices.Contains(res.MatchedKeywords, "Design distributed Kafka REST pipelines") {
		t.Fatalf("single shared word REST must not match entire multi-word requirement, got %v", res.MatchedKeywords)
	}
	if !slices.Contains(res.MatchedKeywords, "Kubernetes observability with Prometheus") {
		t.Fatalf("expected project corpus match, got matched=%v missing=%v", res.MatchedKeywords, res.MissingKeywords)
	}
	if !slices.Contains(res.MatchedKeywords, "AWS Solutions Architect") {
		t.Fatalf("expected certification corpus match, got matched=%v missing=%v", res.MatchedKeywords, res.MissingKeywords)
	}
}

func TestSynonymsHyphensPluralsOrAlternativesAndReverseMatchGuards(t *testing.T) {
	candidate := CandidateSnapshot{
		HardSkills: []string{"Golang", "Postgres", "K8s", "Frontend", "Design", "Go"},
		Summary:    "Experienced with microservice APIs and Pelayanan Pelanggan workflows.",
	}

	vacancy := VacancySnapshot{
		Title: "Engineer",
		Tags: []string{
			"Go",
			"PostgreSQL",
			"Kubernetes",
			"Front-end",
			"Customer Service",
			"Rust or Go",
			"Go, Rust, or Java",
			"System Design",
			"Go-to-Market",
		},
	}

	res := ScoreMatch(candidate, vacancy)

	for _, wantMatched := range []string{"Go", "PostgreSQL", "Kubernetes", "Front-end", "Customer Service", "Rust or Go"} {
		if !slices.Contains(res.MatchedKeywords, wantMatched) {
			t.Fatalf("expected %q matched, got matched=%v missing=%v", wantMatched, res.MatchedKeywords, res.MissingKeywords)
		}
	}
	for _, wantMissing := range []string{"Go, Rust, or Java", "System Design", "Go-to-Market"} {
		if !slices.Contains(res.MissingKeywords, wantMissing) {
			t.Fatalf("expected %q NOT matched via comma-OR/generic reverse/hyphen hit, got matched=%v missing=%v", wantMissing, res.MatchedKeywords, res.MissingKeywords)
		}
	}
}

func TestDescriptionFallbackWhenTagsAndRequirementsEmpty(t *testing.T) {
	candidate := CandidateSnapshot{
		HardSkills: []string{"PostgreSQL", "Docker"},
	}
	vacancy := VacancySnapshot{
		Title:       "Platform Specialist",
		Description: "Looking for an engineer fluent in PostgreSQL, Docker, and Kubernetes.",
	}

	res := ScoreMatch(candidate, vacancy)
	if !slices.Contains(res.MatchedKeywords, "postgresql") || !slices.Contains(res.MatchedKeywords, "docker") {
		t.Fatalf("expected description fallback to extract matched terms, got matched=%v missing=%v", res.MatchedKeywords, res.MissingKeywords)
	}
	if !slices.Contains(res.MissingKeywords, "kubernetes") {
		t.Fatalf("expected description fallback to detect missing kubernetes, got missing=%v", res.MissingKeywords)
	}
}

func TestGeneralCVScoreUsesActualBulletsAndNonTechIndonesianMetrics(t *testing.T) {
	empty := ScoreMatch(CandidateSnapshot{}, VacancySnapshot{})
	if empty.Score != 0 {
		t.Fatalf("expected empty general CV score 0, got %d", empty.Score)
	}

	noBullets := ScoreMatch(CandidateSnapshot{
		FullName:          "Raka",
		Headline:          "Backend Engineer",
		Email:             "raka@example.com",
		Summary:           "Fullstack software engineer with production experience building reliable web platforms and backend APIs.",
		ExperienceCount:   2,
		ExperienceHeaders: []string{"Engineer", "PT Satu", "Intern", "PT Dua"},
		HardSkills:        []string{"Go", "PostgreSQL", "TypeScript", "Docker"},
		SoftSkills:        []string{"Communication", "Ownership"},
		EducationTexts:    []string{"ITB"},
		ProjectTexts:      []string{"Billing App"},
	}, VacancySnapshot{})
	if noBullets.Score >= 85 {
		t.Fatalf("expected 0-bullet experience not to earn 30/30, got %d", noBullets.Score)
	}

	placeholder := ScoreMatch(CandidateSnapshot{
		FullName:            "Raka",
		Headline:            "Engineer",
		Email:               "raka@example.com",
		ExperienceCount:     2,
		ExperienceHighlight: []string{"Reduced manual work by [X]% TBD", "Improved workflow pending measurement"},
	}, VacancySnapshot{})
	if placeholder.Score >= 50 {
		t.Fatalf("expected placeholder-only bullets not to receive full experience score, got %d", placeholder.Score)
	}

	dosageFalsePos := ScoreMatch(CandidateSnapshot{
		ExperienceCount:     1,
		ExperienceHighlight: []string{"Prepared 20mg dosage and 100ml sterile solution and handled 5kg inventory."},
	}, VacancySnapshot{})
	nonTechQuant := ScoreMatch(CandidateSnapshot{
		ExperienceCount:     1,
		ExperienceHighlight: []string{"Handled 30 pasien/shift and 150 cups/day across Rp. 500jt monthly sales."},
	}, VacancySnapshot{})
	if nonTechQuant.Score <= dosageFalsePos.Score {
		t.Fatalf("expected real non-tech metrics (%d) to outscore dosage units (%d)", nonTechQuant.Score, dosageFalsePos.Score)
	}

	strong := ScoreMatch(CandidateSnapshot{
		FullName:        "Nala",
		Headline:        "Software Engineer",
		Email:           "nala@example.com",
		Summary:         "Fullstack software engineer with production experience building reliable web platforms and backend APIs.",
		HardSkills:      []string{"Go", "PostgreSQL", "TypeScript", "Docker"},
		SoftSkills:      []string{"Communication", "Ownership"},
		ExperienceCount: 2,
		ExperienceHighlight: []string{
			"Reduced API latency by 40% across 10k daily requests.",
			"Automated SOP workflows across 500+ enterprise records.",
			"Handled 12 outlet deployments with zero downtime.",
			"Improved p99 query speed across PostgreSQL clusters.",
		},
		EducationTexts: []string{"Politeknik Negeri Malang"},
		ProjectTexts:   []string{"Fleet Manager SaaS"},
	}, VacancySnapshot{})
	if strong.Score != 100 {
		t.Fatalf("expected complete strong general CV score 100, got %d", strong.Score)
	}
}

func TestZeroMatchHasNoFreeFloorAndExcludesTargetRolesAndScrapedHeadings(t *testing.T) {
	candidate := CandidateSnapshot{
		FullName:            "Candidate",
		Headline:            "Fullstack Engineer",
		Summary:             "Long summary about building CRUD web applications in PHP and MySQL for internal teams.",
		TargetRoles:         []string{"Senior AI Engineer", "Python", "LLM"},
		HardSkills:          []string{"PHP", "MySQL"},
		ExperienceHighlight: []string{"Built internal admin panels."},
	}
	vacancy := VacancySnapshot{
		Title: "Senior AI Engineer",
		Tags:  []string{"Python", "LLM"},
		Requirements: []string{
			"In order to launch the missions successfully, you need to have:",
			"What you'll need:",
			"Experience working closely with cross-functional teams to...",
			"Kubernetes",
		},
		Description: "Work on RAG pipelines and FastAPI services hosted on AWS.",
	}

	res := ScoreMatch(candidate, vacancy)
	if res.Score != 0 {
		t.Fatalf("expected 0 ATS score on zero keyword match, got %d (matched=%v missing=%v)", res.Score, res.MatchedKeywords, res.MissingKeywords)
	}
	for _, heading := range []string{
		"In order to launch the missions successfully, you need to have:",
		"What you'll need:",
		"Experience working closely with cross-functional teams to...",
	} {
		if slices.Contains(res.MissingKeywords, heading) || slices.Contains(res.MatchedKeywords, heading) {
			t.Fatalf("expected scraped heading %q filtered out, got missing=%v", heading, res.MissingKeywords)
		}
	}
	for _, descTerm := range []string{"rag", "fastapi", "aws"} {
		if !slices.Contains(res.MissingKeywords, descTerm) {
			t.Fatalf("expected description term %q extracted alongside tags, got missing=%v", descTerm, res.MissingKeywords)
		}
	}
}
