package feature_test

import (
	"fmt"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/database/factories"
	"app/models"
	"app/tests"
)

func TestUsersCanManagePipelineStagesNotesAndAreIsolatedByOwnership(t *testing.T) {
	client := tests.New(t)
	vacancy := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Senior Go Engineer"
		v.Tags = db.NewJSON([]string{"Go", "PostgreSQL"})
	})

	client.GetJSON("/api/v1/pipeline").AssertUnauthorized()

	ownerToken := issuePipelineToken(client, "pipe-owner@example.com")
	otherToken := issuePipelineToken(client, "pipe-other@example.com")

	createdRes := client.WithToken(ownerToken).PostJSON("/api/v1/pipeline", map[string]any{
		"vacancy_id": vacancy.ID,
		"stage":      models.StageShortlisted,
		"notes":      []string{"Saved from Explore"},
	}).AssertCreated().
		AssertJSONPath("data.stage", models.StageShortlisted).
		AssertJSONPath("data.vacancy.title", "Senior Go Engineer")

	type envelope struct {
		Data models.PipelineItem `json:"data"`
	}
	item := createdRes.JSON[envelope]().Data

	// Posting same vacancy again updates the existing row instead of creating a duplicate.
	client.WithToken(ownerToken).PostJSON("/api/v1/pipeline", map[string]any{
		"vacancy_id": vacancy.ID,
		"stage":      models.StageApplied,
	}).AssertOK().AssertJSONPath("data.stage", models.StageApplied)
	client.AssertDatabaseCount("pipeline_items", 1)

	// Transition stage and append note.
	client.WithToken(ownerToken).PutJSON(fmt.Sprintf("/api/v1/pipeline/%d/stage", item.ID), map[string]any{
		"stage": models.StageInterviewing,
	}).AssertOK().AssertJSONPath("data.stage", models.StageInterviewing)

	client.WithToken(ownerToken).PutJSON(fmt.Sprintf("/api/v1/pipeline/%d/stage", item.ID), map[string]any{
		"stage": "invalid-stage",
	}).AssertUnprocessable().AssertInvalid("stage")

	client.WithToken(ownerToken).PostJSON(fmt.Sprintf("/api/v1/pipeline/%d/notes", item.ID), map[string]any{
		"note": "Completed architecture screen",
	}).AssertOK().AssertJSONCount("data.notes", 2)

	// Save and clear email draft, and block non-owner writes.
	client.WithToken(ownerToken).PutJSON(fmt.Sprintf("/api/v1/pipeline/%d/draft", item.ID), map[string]any{
		"to":      "hr@acme.co",
		"subject": "Follow-up: Senior Go Engineer",
		"body":    "Hi team, looking forward to next steps.",
	}).AssertOK().
		AssertJSONPath("data.email_draft.to", "hr@acme.co").
		AssertJSONPath("data.email_draft.subject", "Follow-up: Senior Go Engineer")

	client.WithToken(otherToken).PutJSON(fmt.Sprintf("/api/v1/pipeline/%d/draft", item.ID), map[string]any{
		"subject": "Hijack draft",
	}).AssertNotFound()

	client.WithToken(ownerToken).PutJSON(fmt.Sprintf("/api/v1/pipeline/%d/draft", item.ID), map[string]any{
		"to":      "",
		"subject": "",
		"body":    "",
	}).AssertOK()

	reloaded := client.WithToken(ownerToken).GetJSON(fmt.Sprintf("/api/v1/pipeline/%d", item.ID)).
		AssertOK().
		JSON[envelope]().Data
	if reloaded.EmailDraft != nil {
		t.Fatalf("expected cleared email_draft to be nil, got %+v", reloaded.EmailDraft)
	}

	client.WithToken(ownerToken).GetJSON("/api/v1/pipeline?stage=interviewing").
		AssertOK().
		AssertJSONCount("data", 1)

	// Another user must receive 404 (anti-IDOR) on every item operation.
	client.WithToken(otherToken).GetJSON(fmt.Sprintf("/api/v1/pipeline/%d", item.ID)).AssertNotFound()
	client.WithToken(otherToken).PutJSON(fmt.Sprintf("/api/v1/pipeline/%d/stage", item.ID), map[string]any{
		"stage": models.StageRejected,
	}).AssertNotFound()
	client.WithToken(otherToken).PostJSON(fmt.Sprintf("/api/v1/pipeline/%d/notes", item.ID), map[string]any{
		"note": "Hijack attempt",
	}).AssertNotFound()
	client.WithToken(otherToken).DeleteJSON(fmt.Sprintf("/api/v1/pipeline/%d", item.ID), nil).AssertNotFound()

	client.WithToken(ownerToken).DeleteJSON(fmt.Sprintf("/api/v1/pipeline/%d", item.ID), nil).AssertNoContent()
	client.AssertDatabaseMissing("pipeline_items", db.Values{"id": item.ID})
}

func TestPipelineRefreshesATSScoreDynamicallyAfterCVProfileUpdate(t *testing.T) {
	client := tests.New(t)
	vacancy := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Senior Backend Go Engineer"
		v.Tags = db.NewJSON([]string{"Go", "PostgreSQL"})
		v.Requirements = db.NewJSON([]string{"5+ years experience building distributed Go APIs and PostgreSQL"})
	})

	token := issuePipelineToken(client, "pipe-score-refresh@example.com")

	// Save vacancy immediately after registration (empty CV profile -> low baseline).
	createdRes := client.WithToken(token).PostJSON("/api/v1/pipeline", map[string]any{
		"vacancy_id": vacancy.ID,
		"stage":      models.StageShortlisted,
	}).AssertCreated()

	type listEnvelope struct {
		Data []models.PipelineItem `json:"data"`
	}
	type itemEnvelope struct {
		Data models.PipelineItem `json:"data"`
	}
	initialScore := createdRes.JSON[itemEnvelope]().Data.ATSScore
	if initialScore == nil {
		t.Fatal("expected initial ats_score present")
	}

	// Update candidate profile with matching skills, headline, summary, and target role.
	client.WithToken(token).PutJSON("/api/v1/cv/profile", map[string]any{
		"headline":    "Senior Go Engineer",
		"summary":     "Over 6 years designing distributed Go services, PostgreSQL transaction engines, and cloud observability.",
		"hard_skills": []string{"Go", "PostgreSQL"},
		"preferences": map[string]any{
			"target_roles": []string{"Backend Go Engineer"},
		},
		"experiences": []map[string]any{
			{
				"id":         "exp-1",
				"company":    "PayNow",
				"role":       "Go Engineer",
				"period":     "2022 - Present",
				"highlights": []string{"Cut checkout p95 latency by 35%"},
			},
		},
	}).AssertOK()

	listRes := client.WithToken(token).GetJSON("/api/v1/pipeline").AssertOK()
	items := listRes.JSON[listEnvelope]().Data
	if len(items) != 1 || items[0].ATSScore == nil {
		t.Fatalf("expected 1 pipeline item with refreshed ats_score, got %+v", items)
	}
	if *items[0].ATSScore <= *initialScore || *items[0].ATSScore < 90 {
		t.Fatalf("expected live ats_score to increase cleanly above initial %d, got %d", *initialScore, *items[0].ATSScore)
	}
}

func issuePipelineToken(client *laraveltest.Client, email string) string {
	res := client.PostJSON("/api/v1/auth/register", map[string]any{
		"email":    email,
		"password": "valid-password-1",
	}).AssertCreated()

	type envelope struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	return res.JSON[envelope]().Data.Token
}
