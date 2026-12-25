package cveval

import (
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/models"
)

func strPtr(s string) *string { return &s }

func buildEvalProfile(fullName, email string) *models.CandidateProfile {
	contact := db.NewJSON(models.ContactInfo{Email: email, Location: "Jakarta"})
	return &models.CandidateProfile{
		FullName: fullName,
		Location: "Jakarta",
		Contact:  &contact,
	}
}

func TestGoldenCVEvaluationSuite(t *testing.T) {
	fixtures := []struct {
		name         string
		profile      *models.CandidateProfile
		doc          *models.CVDocument
		atsScore     int
		hasVacancy   bool
		wantMinScore int
		wantMaxScore int
		wantIssue    string
		forbidIssue  string
	}{
		{
			name:    "01_tech_en_strong_general",
			profile: buildEvalProfile("Alex Vance", "alex@example.com"),
			doc: &models.CVDocument{
				Headline:   "Senior Backend Engineer",
				Summary:    "Backend engineer with production ownership of Go APIs, PostgreSQL billing systems, and observability stacks.",
				HardSkills: db.NewJSON([]string{"Go", "PostgreSQL", "Docker", "Kubernetes"}),
				SoftSkills: db.NewJSON([]string{"Mentoring", "Ownership"}),
				Experiences: db.NewJSON([]models.WorkExperience{
					{ID: "e1", Company: "CorePay", Role: "Senior Backend Engineer", Highlights: []string{"Cut p95 API latency by 40% across 10K daily requests.", "Led PostgreSQL schema migrations supporting 500+ enterprise records."}},
					{ID: "e2", Company: "CloudOps", Role: "Backend Engineer", Highlights: []string{"Built Go microservices sustaining 99.9% uptime.", "Automated CI/CD deployment checks across 4 services."}},
				}),
				Education: db.NewJSON([]models.EducationItem{{ID: "ed1", School: "ITB", Degree: "B.Sc.", Year: "2020"}}),
				Projects:  db.NewJSON([]models.ProjectItem{{ID: "p1", Name: "TraceKit", Highlights: []string{"Instrumented OpenTelemetry tracing across Go HTTP handlers."}}}),
			},
			wantMinScore: 80,
			wantMaxScore: 95,
			forbidIssue:  "placeholder_leak",
		},
		{
			name:       "02_tech_en_strong_vacancy",
			profile:    buildEvalProfile("Alex Vance", "alex@example.com"),
			atsScore:   92,
			hasVacancy: true,
			doc: &models.CVDocument{
				Headline:   "Senior Go Engineer",
				Summary:    "Backend engineer building scalable Go services, PostgreSQL ledgers, and Kubernetes deployments.",
				HardSkills: db.NewJSON([]string{"Go", "PostgreSQL", "Docker", "Kubernetes"}),
				SoftSkills: db.NewJSON([]string{"Ownership", "Communication"}),
				Experiences: db.NewJSON([]models.WorkExperience{
					{ID: "e1", Company: "CorePay", Role: "Senior Backend Engineer", Highlights: []string{"Reduced p95 latency by 35% on Go checkout APIs.", "Handled 10K+ daily requests with 99.9% uptime."}},
				}),
				Education: db.NewJSON([]models.EducationItem{{ID: "ed1", School: "ITB", Degree: "B.Sc.", Year: "2020"}}),
				Projects:  db.NewJSON([]models.ProjectItem{{ID: "p1", Name: "Ledger", Highlights: []string{"Implemented idempotent payment settlement jobs."}}}),
			},
			wantMinScore: 88,
			wantMaxScore: 100,
		},
		{
			name:    "03_tech_id_en_code_switch",
			profile: buildEvalProfile("Faiz Nala", "faiz@example.com"),
			doc: &models.CVDocument{
				Headline:   "Fullstack Developer | Golang & Next.js",
				Summary:    "Mengembangkan sistem ERP internal dengan Golang (Fiber), Clean Architecture, PostgreSQL, dan Next.js untuk kebutuhan operasional perusahaan.",
				HardSkills: db.NewJSON([]string{"Golang", "PostgreSQL", "Next.js", "Docker"}),
				SoftSkills: db.NewJSON([]string{"Kolaborasi", "Problem Solving"}),
				Experiences: db.NewJSON([]models.WorkExperience{
					{ID: "e1", Company: "PT Jalan Kerja", Role: "Fullstack Developer", Highlights: []string{"Membangun RESTful API dengan RBAC untuk 500+ enterprise records.", "Mengelola transaksi operasional bernilai Rp 500jt dengan audit log."}},
				}),
				Education: db.NewJSON([]models.EducationItem{{ID: "ed1", School: "Polinema", Degree: "D4", Year: "2026"}}),
				Projects:  db.NewJSON([]models.ProjectItem{{ID: "p1", Name: "Fleet Manager", Highlights: []string{"Melayani 10K validasi jadwal per hari."}}}),
			},
			wantMinScore: 78,
			wantMaxScore: 95,
			forbidIssue:  "placeholder_leak",
		},
		{
			name:    "04_barista_id_en",
			profile: buildEvalProfile("Raka Pratama", "raka@example.com"),
			doc: &models.CVDocument{
				Headline:   "Specialty Coffee Barista",
				Summary:    "Barista berpengalaman menangani espresso dial-in, latte art, food safety, dan pelayanan pelanggan di coffee bar bervolume tinggi.",
				HardSkills: db.NewJSON([]string{"Espresso", "Latte Art", "POS", "Food Safety"}),
				SoftSkills: db.NewJSON([]string{"Customer Service", "Teamwork"}),
				Experiences: db.NewJSON([]models.WorkExperience{
					{ID: "b1", Company: "Kopi Pagi", Role: "Barista", Highlights: []string{"Menyiapkan 150 cups/day dengan standar ekstraksi konsisten.", "Menjaga kebersihan coffee bar sesuai SOP harian."}},
				}),
				Education:      db.NewJSON([]models.EducationItem{{ID: "ed1", School: "SMK Pariwisata", Degree: "Diploma", Year: "2020"}}),
				Certifications: db.NewJSON([]models.CertificationItem{{ID: "c1", Name: "SCA Barista Skills", Issuer: "SCA", IssueDate: "2023"}}),
			},
			wantMinScore: 78,
			wantMaxScore: 95,
			forbidIssue:  "placeholder_leak",
		},
		{
			name:    "05_nurse_igd_id_en",
			profile: buildEvalProfile("Siti Rahma", "siti@example.com"),
			doc: &models.CVDocument{
				Headline:   "Registered Nurse (STR Aktif) | IGD",
				Summary:    "Perawat IGD berpengalaman dalam triage pasien, monitoring vital signs, dokumentasi EMR, dan handover shift sesuai SOP rumah sakit.",
				HardSkills: db.NewJSON([]string{"Triage", "EMR", "Vital Signs", "BLS"}),
				SoftSkills: db.NewJSON([]string{"Empati", "Koordinasi"}),
				Experiences: db.NewJSON([]models.WorkExperience{
					{ID: "n1", Company: "RS Harapan", Role: "Perawat IGD", Highlights: []string{"Menangani rata-rata 30 pasien/shift dengan dokumentasi EMR akurat.", "Menjalankan protokol triage dan handover shift antar tim."}},
				}),
				Education:      db.NewJSON([]models.EducationItem{{ID: "ed1", School: "Poltekkes", Degree: "D3 Keperawatan", Year: "2021"}}),
				Certifications: db.NewJSON([]models.CertificationItem{{ID: "c1", Name: "BTCLS", Issuer: "HIPGABI", IssueDate: "2024"}}),
			},
			wantMinScore: 85,
			wantMaxScore: 100,
			forbidIssue:  "placeholder_leak",
		},
		{
			name:    "06_sales_executive_id_en",
			profile: buildEvalProfile("Dina Kusuma", "dina@example.com"),
			doc: &models.CVDocument{
				Headline:   "B2B Account Executive",
				Summary:    "Mengelola pipeline penjualan B2B, negosiasi kontrak tahunan, dan retensi akun korporat di wilayah Jabodetabek.",
				HardSkills: db.NewJSON([]string{"CRM", "Negotiation", "Pipeline Management", "B2B Sales"}),
				SoftSkills: db.NewJSON([]string{"Communication", "Resilience"}),
				Experiences: db.NewJSON([]models.WorkExperience{
					{ID: "s1", Company: "PT Niaga", Role: "Account Executive", Highlights: []string{"Mengelola 40 akun klien aktif dan menjaga kepatuhan SLA kontrak."}},
				}),
				Education: db.NewJSON([]models.EducationItem{{ID: "ed1", School: "UI", Degree: "S1 Manajemen", Year: "2019"}}),
			},
			wantMinScore: 65,
			wantMaxScore: 90,
		},
		{
			name:    "07_uiux_designer_en",
			profile: buildEvalProfile("Nadia Tan", "nadia@example.com"),
			doc: &models.CVDocument{
				Headline:   "Product Designer | Design Systems",
				Summary:    "UI/UX Designer focused on accessible design systems (WCAG 2.1), mobile prototyping in Figma, and qualitative usability research.",
				HardSkills: db.NewJSON([]string{"Figma", "Design Systems", "Prototyping", "Usability Testing"}),
				SoftSkills: db.NewJSON([]string{"Collaboration", "Storytelling"}),
				Experiences: db.NewJSON([]models.WorkExperience{
					{ID: "d1", Company: "Karya Studio", Role: "UI/UX Designer", Highlights: []string{"Maintained component library for web and mobile teams using Figma.", "Conducted weekly usability testing sessions with customers."}},
				}),
				Education: db.NewJSON([]models.EducationItem{{ID: "ed1", School: "ITS", Degree: "S1 DKV", Year: "2021"}}),
				Projects:  db.NewJSON([]models.ProjectItem{{ID: "p1", Name: "Accessibility Kit", Highlights: []string{"Audited contrast and keyboard focus across OS X and X (Twitter) embeds."}}}),
			},
			wantMinScore: 80,
			wantMaxScore: 100,
			forbidIssue:  "placeholder_leak",
		},
		{
			name:    "08_ops_admin_id",
			profile: buildEvalProfile("Budi Santoso", "budi@example.com"),
			doc: &models.CVDocument{
				Headline:   "Operations & Admin Staff",
				Summary:    "Staf operasional teliti untuk pengelolaan stock opname, arsip vendor, jadwal pengiriman, dan laporan kas harian.",
				HardSkills: db.NewJSON([]string{"Excel", "Stock Opname", "SOP", "ERP"}),
				SoftSkills: db.NewJSON([]string{"Ketelitian", "Disiplin"}),
				Experiences: db.NewJSON([]models.WorkExperience{
					{ID: "o1", Company: "CV Makmur", Role: "Admin Operasional", Highlights: []string{"Memproses 200 tiket pesanan mingguan dan rekonsiliasi stok gudang."}},
				}),
				Education: db.NewJSON([]models.EducationItem{{ID: "ed1", School: "SMK Bisnis", Degree: "SMK", Year: "2018"}}),
			},
			wantMinScore: 75,
			wantMaxScore: 100,
		},
		{
			name:    "09_fresh_grad_id",
			profile: buildEvalProfile("Tia Putri", "tia@example.com"),
			doc: &models.CVDocument{
				Headline:   "Fresh Graduate Sistem Informasi",
				Summary:    "Lulusan baru Sistem Informasi yang berfokus pada pengembangan web modern, analisis basis data, dan kolaborasi tim.",
				HardSkills: db.NewJSON([]string{"JavaScript", "React", "SQL", "Git"}),
				SoftSkills: db.NewJSON([]string{"Belajar Cepat", "Teamwork"}),
				Education:  db.NewJSON([]models.EducationItem{{ID: "ed1", School: "UB", Degree: "S1", Year: "2026"}}),
				Projects:   db.NewJSON([]models.ProjectItem{{ID: "p1", Name: "Skripsi Tracker", Highlights: []string{"Membangun aplikasi pelacakan bimbingan mahasiswa dengan React dan MySQL."}}}),
			},
			wantMinScore: 65,
			wantMaxScore: 90,
			forbidIssue:  "missing_experience",
		},
		{
			name:         "10_empty_cv",
			profile:      buildEvalProfile("", ""),
			doc:          &models.CVDocument{},
			wantMinScore: 0,
			wantMaxScore: 10,
			wantIssue:    "missing_headline",
		},
		{
			name:    "11_zero_bullet_experience",
			profile: buildEvalProfile("Adi", "adi@example.com"),
			doc: &models.CVDocument{
				Headline:    "Software Engineer",
				Summary:     "Software engineer with experience building backend services across startup teams.",
				HardSkills:  db.NewJSON([]string{"Go", "SQL", "Docker", "Git"}),
				SoftSkills:  db.NewJSON([]string{"Teamwork", "Ownership"}),
				Experiences: db.NewJSON([]models.WorkExperience{{ID: "e1", Company: "Alpha", Role: "Engineer"}}),
			},
			wantMinScore: 28,
			wantMaxScore: 55,
			wantIssue:    "empty_experience_bullets",
		},
		{
			name:    "12_short_summary",
			profile: buildEvalProfile("Adi", "adi@example.com"),
			doc: &models.CVDocument{
				Headline:    "Software Engineer",
				Summary:     "Backend dev.",
				HardSkills:  db.NewJSON([]string{"Go", "SQL"}),
				Experiences: db.NewJSON([]models.WorkExperience{{ID: "e1", Company: "Alpha", Role: "Dev", Highlights: []string{"Built APIs."}}}),
			},
			wantMinScore: 30,
			wantMaxScore: 70,
			wantIssue:    "short_summary",
		},
		{
			name:    "13_en_placeholder_bracket_x",
			profile: buildEvalProfile("Adi", "adi@example.com"),
			doc: &models.CVDocument{
				Headline:    "Backend Engineer",
				Summary:     "Experienced backend engineer building APIs across production teams.",
				HardSkills:  db.NewJSON([]string{"Go"}),
				Experiences: db.NewJSON([]models.WorkExperience{{ID: "e1", Company: "Alpha", Role: "Dev", Highlights: []string{"Reduced manual work by [X]% pending measurement."}}}),
			},
			wantMinScore: 15,
			wantMaxScore: 65,
			wantIssue:    "placeholder_leak",
		},
		{
			name:    "14_en_placeholder_tbd_supply",
			profile: buildEvalProfile("Adi", "adi@example.com"),
			doc: &models.CVDocument{
				Headline:    "Backend Engineer",
				Summary:     "Experienced backend engineer building APIs across production teams.",
				HardSkills:  db.NewJSON([]string{"Go"}),
				Experiences: db.NewJSON([]models.WorkExperience{{ID: "e1", Company: "Alpha", Role: "Dev", Highlights: []string{"Cut costs TBD, supply verified figure later."}}}),
			},
			wantMinScore: 15,
			wantMaxScore: 65,
			wantIssue:    "placeholder_leak",
		},
		{
			name:    "15_en_placeholder_trailing_ellipsis",
			profile: buildEvalProfile("Adi", "adi@example.com"),
			doc: &models.CVDocument{
				Headline:    "Backend Engineer",
				Summary:     "Experienced backend engineer building APIs across production teams.",
				HardSkills:  db.NewJSON([]string{"Go"}),
				Experiences: db.NewJSON([]models.WorkExperience{{ID: "e1", Company: "Alpha", Role: "Dev", Highlights: []string{"Automated SOP document workflows across enterprise records..."}}}),
			},
			wantMinScore: 15,
			wantMaxScore: 65,
			wantIssue:    "placeholder_leak",
		},
		{
			name:    "16_id_placeholder_isi_angka",
			profile: buildEvalProfile("Adi", "adi@example.com"),
			doc: &models.CVDocument{
				Headline:    "Software Engineer",
				Summary:     "Membangun layanan backend untuk tim operasional perusahaan.",
				HardSkills:  db.NewJSON([]string{"Go"}),
				Experiences: db.NewJSON([]models.WorkExperience{{ID: "e1", Company: "Alpha", Role: "Dev", Highlights: []string{"Meningkatkan kecepatan proses sebesar [isi angka] (belum terukur)."}}}),
			},
			wantMinScore: 15,
			wantMaxScore: 65,
			wantIssue:    "placeholder_leak",
		},
		{
			name:    "17_id_placeholder_akan_dilengkapi",
			profile: buildEvalProfile("Adi", "adi@example.com"),
			doc: &models.CVDocument{
				Headline:    "Software Engineer",
				Summary:     "Membangun layanan backend untuk tim operasional perusahaan.",
				HardSkills:  db.NewJSON([]string{"Go"}),
				Experiences: db.NewJSON([]models.WorkExperience{{ID: "e1", Company: "Alpha", Role: "Dev", Highlights: []string{"Jumlah pengguna masih dalam pengukuran dan tambahkan metrik akan dilengkapi."}}}),
			},
			wantMinScore: 15,
			wantMaxScore: 65,
			wantIssue:    "placeholder_leak",
		},
		{
			name:    "18_intra_experience_duplicate",
			profile: buildEvalProfile("Adi", "adi@example.com"),
			doc: &models.CVDocument{
				Headline:   "Software Engineer",
				Summary:    "Membangun layanan backend untuk tim operasional perusahaan.",
				HardSkills: db.NewJSON([]string{"Go"}),
				Experiences: db.NewJSON([]models.WorkExperience{{
					ID:      "e1",
					Company: "Alpha",
					Role:    "Dev",
					Highlights: []string{
						"Engineered internal ERP workflow automation using Golang Fiber and Clean Architecture",
						"Engineered internal ERP workflow automation using Golang Fiber and Clean Architecture",
					},
				}}),
			},
			wantMinScore: 15,
			wantMaxScore: 65,
			wantIssue:    "duplicate_bullet",
		},
		{
			name:    "19_cross_employer_similar_not_duplicate",
			profile: buildEvalProfile("Raka", "raka@example.com"),
			doc: &models.CVDocument{
				Headline:   "Barista",
				Summary:    "Experienced barista specializing in espresso dialing, latte art, and daily cafe service.",
				HardSkills: db.NewJSON([]string{"Espresso", "POS", "Latte Art", "Food Safety"}),
				SoftSkills: db.NewJSON([]string{"Teamwork", "Customer Service"}),
				Experiences: db.NewJSON([]models.WorkExperience{
					{ID: "b1", Company: "Cafe Satu", Role: "Barista", Highlights: []string{"Prepared espresso drinks and calibrated coffee grinders during busy morning shifts."}},
					{ID: "b2", Company: "Cafe Dua", Role: "Barista", Highlights: []string{"Prepared espresso drinks and calibrated coffee grinders across evening cafe shifts."}},
				}),
			},
			wantMinScore: 55,
			wantMaxScore: 85,
			forbidIssue:  "duplicate_bullet",
		},
		{
			name:    "20_extreme_length_bullet_and_summary",
			profile: buildEvalProfile("Adi", "adi@example.com"),
			doc: &models.CVDocument{
				Headline:   "Software Engineer",
				Summary:    strings.Repeat("Reliable backend engineer delivering APIs and services. ", 20),
				HardSkills: db.NewJSON([]string{"Go"}),
				Experiences: db.NewJSON([]models.WorkExperience{{
					ID:         "e1",
					Company:    "Alpha",
					Role:       "Dev",
					Highlights: []string{strings.Repeat("Implemented microservices and database optimizations for internal platforms ", 6)},
				}}),
			},
			wantMinScore: 20,
			wantMaxScore: 70,
			wantIssue:    "extreme_length",
		},
	}

	if len(fixtures) != 20 {
		t.Fatalf("expected 20 golden fixtures, got %d", len(fixtures))
	}

	for _, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) {
			diag := AnalyzeCV(tc.profile, tc.doc, tc.atsScore, tc.hasVacancy)
			if diag.DeterministicScore < tc.wantMinScore || diag.DeterministicScore > tc.wantMaxScore {
				t.Fatalf("score %d outside [%d, %d] (issues=%+v)", diag.DeterministicScore, tc.wantMinScore, tc.wantMaxScore, diag.Issues)
			}
			codes := make([]string, 0, len(diag.Issues))
			for _, iss := range diag.Issues {
				codes = append(codes, iss.Code)
			}
			if tc.wantIssue != "" && !slices.Contains(codes, tc.wantIssue) {
				t.Fatalf("expected issue %q, got %v", tc.wantIssue, codes)
			}
			if tc.forbidIssue != "" && slices.Contains(codes, tc.forbidIssue) {
				t.Fatalf("did not expect issue %q, got %v", tc.forbidIssue, codes)
			}
		})
	}
}

func TestEvaluationMonotonicityAndRankInvariants(t *testing.T) {
	profile := buildEvalProfile("Nala", "nala@example.com")

	empty := AnalyzeCV(buildEvalProfile("", ""), &models.CVDocument{}, 0, false).DeterministicScore
	weak := AnalyzeCV(profile, &models.CVDocument{
		Headline:    "Backend Dev",
		Summary:     "Builds APIs [isi angka] pending measurement.",
		HardSkills:  db.NewJSON([]string{"Go"}),
		Experiences: db.NewJSON([]models.WorkExperience{{ID: "e1", Company: "A", Role: "Dev", Highlights: []string{"Did work [X]% TBD."}}}),
	}, 0, false).DeterministicScore
	medium := AnalyzeCV(profile, &models.CVDocument{
		Headline:    "Backend Engineer",
		Summary:     "Backend engineer building RESTful APIs in Go and PostgreSQL for internal teams.",
		HardSkills:  db.NewJSON([]string{"Go", "PostgreSQL", "Docker", "Git"}),
		SoftSkills:  db.NewJSON([]string{"Ownership", "Teamwork"}),
		Experiences: db.NewJSON([]models.WorkExperience{{ID: "e1", Company: "A", Role: "Dev", Highlights: []string{"Built Go APIs with PostgreSQL."}}}),
	}, 0, false).DeterministicScore
	strong := AnalyzeCV(profile, &models.CVDocument{
		Headline:   "Senior Backend Engineer",
		Summary:    "Backend engineer building resilient Go APIs, PostgreSQL billing systems, and observable microservices.",
		HardSkills: db.NewJSON([]string{"Go", "PostgreSQL", "Docker", "Kubernetes"}),
		SoftSkills: db.NewJSON([]string{"Ownership", "Mentoring"}),
		Experiences: db.NewJSON([]models.WorkExperience{
			{ID: "e1", Company: "A", Role: "Senior Dev", Highlights: []string{"Cut p95 latency by 40% across 10K daily requests."}},
		}),
		Education: db.NewJSON([]models.EducationItem{{ID: "ed1", School: "ITB", Degree: "B.Sc.", Year: "2020"}}),
		Projects:  db.NewJSON([]models.ProjectItem{{ID: "p1", Name: "Trace", Highlights: []string{"Built tracing middleware handling 500+ enterprise records."}}}),
	}, 0, false).DeterministicScore

	if !(strong > medium && medium > weak && weak > empty) {
		t.Fatalf("expected strict rank order Strong(%d) > Medium(%d) > Weak(%d) > Empty(%d)", strong, medium, weak, empty)
	}

	// Removing placeholder or duplicate bullet never lowers deterministic score.
	dupDoc := &models.CVDocument{
		Headline:   "Engineer",
		Summary:    "Experienced backend engineer designing Go APIs and PostgreSQL systems.",
		HardSkills: db.NewJSON([]string{"Go", "PostgreSQL"}),
		Experiences: db.NewJSON([]models.WorkExperience{{
			ID: "e1", Company: "A", Role: "Dev",
			Highlights: []string{
				"Built Go billing API with PostgreSQL persistence.",
				"Built Go billing API with PostgreSQL persistence.",
			},
		}}),
	}
	dedupedDoc := *dupDoc
	dedupedDoc.Experiences = db.NewJSON([]models.WorkExperience{{
		ID: "e1", Company: "A", Role: "Dev",
		Highlights: []string{"Built Go billing API with PostgreSQL persistence."},
	}})
	if AnalyzeCV(profile, &dedupedDoc, 0, false).DeterministicScore < AnalyzeCV(profile, dupDoc, 0, false).DeterministicScore {
		t.Fatal("deduplicating a bullet lowered DeterministicScore")
	}

	// Increasing ATS match score never lowers vacancy_match deterministic score.
	lowATS := AnalyzeCV(profile, &dedupedDoc, 30, true).DeterministicScore
	highATS := AnalyzeCV(profile, &dedupedDoc, 85, true).DeterministicScore
	if highATS < lowATS {
		t.Fatalf("higher ATS score lowered DeterministicScore (%d -> %d)", lowATS, highATS)
	}

	// Enabling more semantic_checks never lowers ComputeHybridScore.
	s0, _, _ := ComputeHybridScore("vacancy_match", 70, 70, map[string]bool{
		"specific_summary": false, "outcome_or_craft_clear": false, "skills_evidenced_in_work": false, "concise_ats_phrasing": false, "role_fit_alignment": false,
	})
	s1, _, _ := ComputeHybridScore("vacancy_match", 70, 70, map[string]bool{
		"specific_summary": true, "outcome_or_craft_clear": true, "skills_evidenced_in_work": false, "concise_ats_phrasing": false, "role_fit_alignment": false,
	})
	s2, _, _ := ComputeHybridScore("vacancy_match", 70, 70, map[string]bool{
		"specific_summary": true, "outcome_or_craft_clear": true, "skills_evidenced_in_work": true, "concise_ats_phrasing": true, "role_fit_alignment": true,
	})
	if !(s2 >= s1 && s1 >= s0) {
		t.Fatalf("semantic monotonicity violated: s0=%d s1=%d s2=%d", s0, s1, s2)
	}
}

func TestGoldenNumericGroundingAndRewriteMatrix(t *testing.T) {
	equivalences := []struct {
		name      string
		baseline  string
		candidate string
		wantEmpty bool
	}{
		{"10k_vs_comma", "Handled 10K requests.", "Handled 10,000 requests.", true},
		{"10k_vs_id_dot", "Handled 10K requests.", "Melayani 10.000 permintaan.", true},
		{"10k_vs_rb_ribu", "Handled 10 rb requests.", "Handled 10 ribu requests.", true},
		{"decimal_comma_pct", "Achieved 99,9% uptime.", "Achieved 99.9% uptime.", true},
		{"rp_vs_idr", "Managed Rp. 500.000 budget.", "Managed IDR 500,000 budget.", true},
		{"drop_plus_allowed", "Served 500+ enterprise records.", "Served 500 enterprise records.", true},
		{"invent_plus_flagged", "Served 500 enterprise records.", "Served 500+ enterprise records.", false},
		{"rp_miliar_vs_en_million", "Oversaw Rp 2 M budget.", "Served 2M users.", false},
		{"single_digit_engineers", "Built Go APIs.", "Managed 8 engineers.", false},
		{"single_digit_teams", "Built Go APIs.", "Led 5 teams.", false},
		{"single_digit_outlets", "Operated POS.", "Supported 3 outlets.", false},
		{"tech_version_whitelist", "Used OAuth, Java, Go, PostgreSQL.", "Used OAuth 2.0, Java 21, Go 1.22, PostgreSQL 16, HTTP/2, S1, D3, 3M.", true},
		{"compliance_iso_flagged", "Built Go APIs.", "Delivered ISO 27001 compliant platform with 24/7 uptime.", false},
		{"currency_mismatch_flagged", "Managed Rp 500 budget.", "Managed $500 budget.", false},
		{"en_decimal_1_500_vs_1_5", "Cut latency by 1.5 seconds.", "Cut latency by 1.500 seconds.", true},
	}

	for _, tc := range equivalences {
		t.Run(tc.name, func(t *testing.T) {
			got := FindUnverifiedClaims(tc.baseline, tc.candidate)
			if tc.wantEmpty && len(got) != 0 {
				t.Fatalf("expected no unverified claims, got %v", got)
			}
			if !tc.wantEmpty && len(got) == 0 {
				t.Fatalf("expected unverified claim flagged for %q vs %q", tc.baseline, tc.candidate)
			}
		})
	}

	bIdx := 0
	doc := &models.CVDocument{
		Headline: "Backend Engineer",
		Summary:  "Builds Go APIs.",
		Experiences: db.NewJSON([]models.WorkExperience{
			{ID: "exp-1", Company: "CorePay", Role: "Engineer", Highlights: []string{"Built Go billing APIs for clients."}},
		}),
		Projects: db.NewJSON([]models.ProjectItem{
			{ID: "proj-1", Name: "Lab", Overview: strPtr("Benchmark app."), Highlights: []string{"Reduced latency by 70%."}},
		}),
	}
	kept, dropped := FinalizeAuditRewrites(nil, doc, []string{"Go"}, nil, []models.CVAuditRewrite{
		{Section: "Experience", TargetType: "experience", SourceID: "exp-1", BulletIndex: &bIdx, Original: "Built Go billing APIs...", Suggested: "Engineered Go billing APIs for enterprise clients."},
		{Section: "Experience", TargetType: "experience", SourceID: "exp-1", BulletIndex: &bIdx, Original: "Built Go billing APIs for clients.", Suggested: "Built Go billing APIs for clients."},
		{Section: "Experience", TargetType: "experience", SourceID: "exp-1", BulletIndex: &bIdx, Original: "Built Go billing APIs for clients.", Suggested: "Engineered billing APIs reducing latency by 70%."},
		{Section: "Experience", TargetType: "experience", SourceID: "exp-1", BulletIndex: &bIdx, Original: "Built Go billing APIs for clients.", Suggested: "Engineered Go billing APIs reducing latency by 70%."},
	})

	if len(kept) != 2 {
		t.Fatalf("expected 2 kept rewrites (1 verified + 1 cross-entity flagged), got %+v (dropped=%v)", kept, dropped)
	}
	if kept[0].Original != "Built Go billing APIs for clients." || kept[0].Verified == nil || !*kept[0].Verified {
		t.Fatalf("expected canonicalized verified rewrite[0], got %+v", kept[0])
	}
	if kept[1].Verified == nil || *kept[1].Verified || len(kept[1].UnverifiedClaims) == 0 {
		t.Fatalf("expected cross-entity 70%% metric flagged unverified, got %+v", kept[1])
	}
	if !slices.ContainsFunc(dropped, func(s string) bool { return strings.Contains(s, "noop_rewrite") }) {
		t.Fatalf("expected noop_rewrite dropped, got %v", dropped)
	}
	if !slices.ContainsFunc(dropped, func(s string) bool { return strings.Contains(s, "dropped_keyword:Go") }) {
		t.Fatalf("expected dropped_keyword:Go dropped, got %v", dropped)
	}
}
