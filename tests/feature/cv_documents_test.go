package feature_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/actions"
	"app/database/factories"
	"app/models"
	"app/tests"
)

func TestCVDocumentsQuotaConcurrencyRoleCoverageAnd180DegreeFields(t *testing.T) {
	client := tests.New(t)
	token, userID := registerUserForTest(client, "multicv-owner@example.com")

	// Free tier allows 1 base CV and classic_ats only.
	client.WithToken(token).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Software Engineer Pro Template",
		"target_role": "Software Engineer",
		"template_id": models.TemplateCompactTechnical,
	}).AssertForbidden()

	showGitHub := true
	sweRes := client.WithToken(token).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":                    "Software Engineer CV",
		"target_role":              "Software Engineer",
		"template_id":              models.TemplateClassicATS,
		"salary_min_override":      12_000_000,
		"workplace_types_override": []string{"Remote", "Hybrid"},
		"contact_override": map[string]any{
			"show_github": showGitHub,
		},
		"headline":    "Go & Mobile Engineer",
		"hard_skills": []string{"Go", "PostgreSQL", "React Native"},
		"experiences": []map[string]any{{
			"id":         "exp-swe-1",
			"company":    "Acme Tech",
			"role":       "Software Engineer",
			"period":     "2023-2025",
			"highlights": []string{"Built Go microservices"},
		}},
	}).AssertCreated().
		AssertJSONPath("data.is_primary", true).
		AssertJSONPath("data.include_in_matching", true).
		AssertJSONPath("data.version", 1)

	type docEnv struct {
		Data models.CVDocument `json:"data"`
	}
	sweDoc := sweRes.JSON[docEnv]().Data

	// Second base CV blocked on Free tier.
	client.WithToken(token).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Barista CV",
		"target_role": "Barista",
	}).AssertForbidden()

	// Add exploration target role via profile facade; role coverage reports fallback to primary CV.
	client.WithToken(token).PutJSON("/api/v1/cv/profile", map[string]any{
		"full_name": "Faiz Nala",
		"preferences": map[string]any{
			"target_roles": []string{"Software Engineer", "Product Manager"},
		},
	}).AssertOK()

	listFree := client.WithToken(token).GetJSON("/api/v1/cv/documents").
		AssertOK().
		AssertJSONPath("data.active_base_count", 1).
		AssertJSONPath("data.entitlements.max_base_cvs", 1).
		AssertJSONCount("data.role_coverage", 2).
		AssertJSONPath("data.role_coverage.0.source", "cv").
		AssertJSONPath("data.role_coverage.0.is_fallback", false).
		AssertJSONPath("data.role_coverage.1.role", "Product Manager").
		AssertJSONPath("data.role_coverage.1.source", "exploration").
		AssertJSONPath("data.role_coverage.1.is_fallback", true)
	_ = listFree

	// Upgrade to Pro and create 180-degree Barista CV with different workplace/salary/contact visibility.
	promoteUserToPro(t, client, userID, time.Now().UTC().AddDate(0, 1, 0))

	baristaRes := client.WithToken(token).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":                    "Barista CV",
		"target_role":              "Barista",
		"template_id":              models.TemplateEditorialClean,
		"include_in_matching":      true,
		"salary_min_override":      4_000_000,
		"workplace_types_override": []string{"On-Site"},
		"contact_override": map[string]any{
			"show_github":    false,
			"show_portfolio": false,
		},
		"headline":    "Specialty Coffee Barista",
		"hard_skills": []string{"Espresso Calibration", "Latte Art", "V60"},
	}).AssertCreated().
		AssertJSONPath("data.is_primary", false).
		AssertJSONPath("data.include_in_matching", true).
		AssertJSONPath("data.salary_min_override", 4_000_000)

	baristaDoc := baristaRes.JSON[docEnv]().Data

	// Optimistic lock mismatch returns 409.
	client.WithToken(token).PutJSON(fmt.Sprintf("/api/v1/cv/documents/%d", sweDoc.ID), map[string]any{
		"version":  99,
		"headline": "Stale edit",
	}).AssertStatus(409)

	// Cannot delete primary CV.
	client.WithToken(token).DeleteJSON(fmt.Sprintf("/api/v1/cv/documents/%d", sweDoc.ID), nil).AssertUnprocessable()

	// Two-step primary swap promotes Barista CV cleanly.
	client.WithToken(token).PostJSON(fmt.Sprintf("/api/v1/cv/documents/%d/set-primary", baristaDoc.ID), nil).
		AssertOK().
		AssertJSONPath("data.is_primary", true)

	// Pro quota cap allows 5 total active base CVs (2 already exist -> 3 more succeed, 6th is blocked).
	for i := 0; i < 3; i++ {
		client.WithToken(token).PostJSON("/api/v1/cv/documents", map[string]any{
			"title":       fmt.Sprintf("Role CV %d", i+3),
			"target_role": fmt.Sprintf("Role %d", i+3),
		}).AssertCreated()
	}
	client.WithToken(token).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Role CV 6",
		"target_role": "Role 6",
	}).AssertForbidden()

	user, err := model.Find[models.User](client.Context(), userID)
	if err != nil {
		t.Fatalf("load user: %v", err)
	}
	if _, cErr := actions.CreateBaseCVDocument(client.Context(), &user, actions.CreateBaseCVInput{
		Title:      "Role CV 7",
		TargetRole: "Role 7",
	}); !errors.Is(cErr, actions.ErrBaseCVQuotaExceeded) {
		t.Fatalf("expected ErrBaseCVQuotaExceeded at cap 5, got %v", cErr)
	}
}

func TestCVDocumentsDowngradeReadOnlyIDORAndTailoredEntityLock(t *testing.T) {
	client := tests.New(t)
	ownerToken, ownerID := registerUserForTest(client, "downgrade-owner@example.com")
	otherToken, _ := registerUserForTest(client, "other-user@example.com")
	promoteUserToPro(t, client, ownerID, time.Now().UTC().AddDate(0, 1, 0))

	type docEnv struct {
		Data models.CVDocument `json:"data"`
	}
	primary := client.WithToken(ownerToken).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Primary SWE",
		"target_role": "Software Engineer",
		"experiences": []map[string]any{{
			"id":         "exp-1",
			"company":    "Acme",
			"role":       "Engineer",
			"period":     "2023-2025",
			"highlights": []string{"Original bullet"},
		}},
	}).AssertCreated().JSON[docEnv]().Data

	secondary := client.WithToken(ownerToken).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Secondary Barista",
		"target_role": "Barista",
		"template_id": models.TemplateModernExecutive,
	}).AssertCreated().JSON[docEnv]().Data

	// IDOR guard returns 404 for another user.
	client.WithToken(otherToken).GetJSON(fmt.Sprintf("/api/v1/cv/documents/%d", primary.ID)).AssertNotFound()
	client.WithToken(otherToken).PutJSON(fmt.Sprintf("/api/v1/cv/documents/%d", primary.ID), map[string]any{"title": "Hacked"}).AssertNotFound()
	client.WithToken(otherToken).DeleteJSON(fmt.Sprintf("/api/v1/cv/documents/%d", secondary.ID), nil).AssertNotFound()

	// Tailored CV entity-inheritance lock: rewriting existing entity passes, inventing new entity returns 422.
	vac := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Senior Go Engineer"
		v.Company = "TargetCo"
	})
	tailored := models.CVDocument{
		UserID:             ownerID,
		Kind:               models.CVKindTailored,
		Title:              "Tailored for TargetCo",
		TargetRole:         "Senior Go Engineer",
		IsPrimary:          false,
		IncludeInMatching:  false,
		TemplateID:         models.TemplateClassicATS,
		TargetVacancyID:    &vac.ID,
		TargetVacancyTitle: &vac.Title,
		TargetCompany:      &vac.Company,
		SourceCVID:         &primary.ID,
		Version:            1,
		Skills:             db.NewJSON([]string{}),
		HardSkills:         db.NewJSON([]string{}),
		SoftSkills:         db.NewJSON([]string{}),
		Experiences:        primary.Experiences,
		Projects:           db.NewJSON([]models.ProjectItem{}),
		Organizations:      db.NewJSON([]models.OrganizationItem{}),
		Education:          db.NewJSON([]models.EducationItem{}),
		Certifications:     db.NewJSON([]models.CertificationItem{}),
	}
	if err := model.Create(client.Context(), &tailored); err != nil {
		t.Fatalf("seed tailored cv: %v", err)
	}

	client.WithToken(ownerToken).PutJSON(fmt.Sprintf("/api/v1/cv/documents/%d", tailored.ID), map[string]any{
		"experiences": []map[string]any{
			{"id": "exp-1", "company": "Acme", "role": "Engineer", "period": "2023-2025", "highlights": []string{"Rewritten"}},
			{"id": "exp-fake", "company": "Google", "role": "Principal", "period": "2025", "highlights": []string{"Invented"}},
		},
	}).AssertUnprocessable()

	client.WithToken(ownerToken).PutJSON(fmt.Sprintf("/api/v1/cv/documents/%d", tailored.ID), map[string]any{
		"experiences": []map[string]any{
			{"id": "exp-1", "company": "Acme", "role": "Engineer", "period": "2023-2025", "highlights": []string{"Rewritten for TargetCo"}},
		},
	}).AssertOK()

	// Expire Pro subscription -> downgrade to Free: primary editable, secondary read-only (403 on PUT, allowed on DELETE).
	if _, err := db.Table("user_subscriptions").
		WhereEq("user_id", ownerID).
		Update(client.Context(), db.Values{"current_period_end": time.Now().UTC().Add(-time.Hour)}); err != nil {
		t.Fatalf("expire subscription: %v", err)
	}

	client.WithToken(ownerToken).GetJSON("/api/v1/cv/documents").
		AssertOK().
		AssertJSONPath("data.entitlements.effective_plan_slug", "free").
		AssertJSONPath("data.documents.0.is_read_only", false).
		AssertJSONPath("data.documents.1.is_read_only", true)

	client.WithToken(ownerToken).PutJSON(fmt.Sprintf("/api/v1/cv/documents/%d", primary.ID), map[string]any{
		"headline": "Updated while downgraded",
	}).AssertOK()

	client.WithToken(ownerToken).PutJSON(fmt.Sprintf("/api/v1/cv/documents/%d", secondary.ID), map[string]any{
		"headline": "Should fail read-only",
	}).AssertForbidden()

	client.WithToken(ownerToken).DeleteJSON(fmt.Sprintf("/api/v1/cv/documents/%d", secondary.ID), nil).AssertNoContent()
}

func TestWave2SnapshotPhoneFreezeDeleteAndVacancyActive(t *testing.T) {
	client := tests.New(t)
	ownerToken, ownerID := registerUserForTest(client, "wave2-docs@example.com")

	phone := "+628123456789"
	client.WithToken(ownerToken).PutJSON("/api/v1/cv/profile", map[string]any{
		"full_name": "Nala Dev",
		"headline":  "Go Engineer",
		"summary":   "Builds reliable Go services.",
		"contact": map[string]any{
			"email": "wave2-docs@example.com",
			"phone": phone,
		},
	}).AssertOK()

	primary, err := model.Query[models.CVDocument]().WhereEq("user_id", ownerID).WhereEq("is_primary", true).First(client.Context())
	if err != nil {
		t.Fatalf("load primary cv: %v", err)
	}
	// Empty contact_override.phone must not wipe master profile phone in frozen snapshots.
	client.WithToken(ownerToken).PutJSON(fmt.Sprintf("/api/v1/cv/documents/%d", primary.ID), map[string]any{
		"contact_override": map[string]any{"phone": ""},
	}).AssertOK()

	closedVac := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Closed Go Role"
		v.Company = "ClosedCo"
	})
	if _, err := db.Table("vacancies").WhereEq("id", closedVac.ID).Update(client.Context(), db.Values{"is_active": false}); err != nil {
		t.Fatalf("deactivate vacancy: %v", err)
	}
	tailored := models.CVDocument{
		UserID:             ownerID,
		Kind:               models.CVKindTailored,
		Title:              "Tailored Closed",
		TargetRole:         "Closed Go Role",
		TemplateID:         models.TemplateClassicATS,
		TargetVacancyID:    &closedVac.ID,
		TargetVacancyTitle: &closedVac.Title,
		TargetCompany:      &closedVac.Company,
		SourceCVID:         &primary.ID,
		Version:            1,
		Skills:             db.NewJSON([]string{}),
		HardSkills:         db.NewJSON([]string{}),
		SoftSkills:         db.NewJSON([]string{}),
		Experiences:        db.NewJSON([]models.WorkExperience{}),
		Projects:           db.NewJSON([]models.ProjectItem{}),
		Organizations:      db.NewJSON([]models.OrganizationItem{}),
		Education:          db.NewJSON([]models.EducationItem{}),
		Certifications:     db.NewJSON([]models.CertificationItem{}),
	}
	if err := model.Create(client.Context(), &tailored); err != nil {
		t.Fatalf("seed tailored cv: %v", err)
	}

	// ListCVDocuments must expose is_vacancy_active=false on tailored doc targeting inactive vacancy.
	docsRes := client.WithToken(ownerToken).GetJSON("/api/v1/cv/documents").AssertOK().JSON[struct {
		Data struct {
			Documents []models.CVDocument `json:"documents"`
		} `json:"data"`
	}]()
	foundFlag := false
	for _, d := range docsRes.Data.Documents {
		if d.ID == tailored.ID {
			if d.IsVacancyActive == nil || *d.IsVacancyActive {
				t.Fatalf("expected is_vacancy_active=false on tailored doc, got %+v", d.IsVacancyActive)
			}
			foundFlag = true
		}
	}
	if !foundFlag {
		t.Fatalf("tailored doc %d not returned in list", tailored.ID)
	}

	// Apply on active vacancy -> snapshot preserves master phone & freezes cv_document_id (409 on change).
	activeVac := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Active Go Role"
		v.Company = "OpenCo"
		v.IsActive = true
	})
	appliedPipe := client.WithToken(ownerToken).PostJSON("/api/v1/pipeline", map[string]any{
		"vacancy_id":     activeVac.ID,
		"cv_document_id": primary.ID,
		"stage":          models.StageApplied,
	}).AssertCreated().JSON[struct {
		Data models.PipelineItem `json:"data"`
	}]().Data
	if appliedPipe.AppliedCVSnapshotID == nil {
		t.Fatal("expected frozen snapshot on applied pipeline item")
	}
	snap, err := model.Find[models.CVSnapshot](client.Context(), *appliedPipe.AppliedCVSnapshotID)
	if err != nil || snap.Snapshot.V.Contact.Phone == nil || *snap.Snapshot.V.Contact.Phone != phone {
		t.Fatalf("expected snapshot phone preserved as %q, got %+v (err=%v)", phone, snap.Snapshot.V.Contact.Phone, err)
	}

	// Changing cv_document_id on applied item without un-applying must return 409 Conflict.
	client.WithToken(ownerToken).PutJSON(fmt.Sprintf("/api/v1/pipeline/%d/stage", appliedPipe.ID), map[string]any{
		"stage":          models.StageInterviewing,
		"cv_document_id": tailored.ID,
	}).AssertStatus(409)

	// Deleting tailored CV must clear cv_document_id on pre-apply pipeline items.
	prePipe := client.WithToken(ownerToken).PostJSON("/api/v1/pipeline", map[string]any{
		"vacancy_id":     closedVac.ID,
		"cv_document_id": tailored.ID,
		"stage":          models.StageShortlisted,
	}).AssertCreated().JSON[struct {
		Data models.PipelineItem `json:"data"`
	}]().Data
	client.WithToken(ownerToken).DeleteJSON(fmt.Sprintf("/api/v1/cv/documents/%d", tailored.ID), nil).AssertNoContent()
	reloadedPre, _ := model.Find[models.PipelineItem](client.Context(), prePipe.ID)
	if reloadedPre.CVDocumentID != nil {
		t.Fatalf("expected pre-apply pipeline cv_document_id cleared on CV delete, got %+v", reloadedPre.CVDocumentID)
	}
}
