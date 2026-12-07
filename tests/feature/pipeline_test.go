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
