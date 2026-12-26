package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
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

func TestPipelineGenerateEmailDraftCreditsOwnershipPreservesToAndRefundsOnFailure(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "http://localhost:20129/v1",
		"AI_API_KEY":         "test-draft-key",
		"AI_MODEL":           "test-fast-model",
		"AI_TIMEOUT_SECONDS": "15",
	}))

	ownerToken, ownerID := registerUserForTest(client, "draft-owner@example.com")
	otherToken := issuePipelineToken(client, "draft-other@example.com")

	type docEnv struct {
		Data models.CVDocument `json:"data"`
	}
	baseCV := client.WithToken(ownerToken).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Software Engineer CV",
		"target_role": "Go Engineer",
		"headline":    "Go Backend Developer",
		"hard_skills": []string{"Go", "PostgreSQL"},
	}).AssertCreated().JSON[docEnv]().Data

	vacancy := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Senior Go Engineer"
		v.Company = "Acme Corp"
		v.Tags = db.NewJSON([]string{"Go", "PostgreSQL"})
	})

	type itemEnv struct {
		Data models.PipelineItem `json:"data"`
	}
	item := client.WithToken(ownerToken).PostJSON("/api/v1/pipeline", map[string]any{
		"vacancy_id": vacancy.ID,
		"stage":      models.StageShortlisted,
	}).AssertCreated().JSON[itemEnv]().Data

	// Preserve existing recipient email.
	client.WithToken(ownerToken).PutJSON(fmt.Sprintf("/api/v1/pipeline/%d/draft", item.ID), map[string]any{
		"to": "recruiter@acme.co",
	}).AssertOK()

	// Anti-IDOR check.
	client.WithToken(otherToken).PostJSON(fmt.Sprintf("/api/v1/pipeline/%d/draft/generate", item.ID), map[string]any{
		"cv_document_id": baseCV.ID,
	}).AssertNotFound()

	// Below 5-credit floor -> 402.
	if _, err := db.Table("credit_wallets").WhereEq("user_id", ownerID).Update(client.Context(), db.Values{
		"topup_balance_micro_usd": int64(2_000),
	}); err != nil {
		t.Fatalf("seed low wallet: %v", err)
	}
	client.WithToken(ownerToken).PostJSON(fmt.Sprintf("/api/v1/pipeline/%d/draft/generate", item.ID), map[string]any{
		"cv_document_id": baseCV.ID,
	}).AssertStatus(http.StatusPaymentRequired)

	// Fund wallet with 50 credits.
	if _, err := db.Table("credit_wallets").WhereEq("user_id", ownerID).Update(client.Context(), db.Values{
		"topup_balance_micro_usd": int64(50_000),
	}); err != nil {
		t.Fatalf("fund wallet: %v", err)
	}

	draftJSON, _ := json.Marshal(map[string]any{
		"subject": "Application: Senior Go Engineer at Acme Corp",
		"body":    "Hi Hiring Team, I am interested in the Senior Go Engineer role and bring Go and PostgreSQL experience.",
	})
	aiFake := httpclienttest.New(client).Respond(
		"localhost:20129/v1/chat/completions",
		httpclienttest.JSON(map[string]any{
			"model": "test-fast-model",
			"choices": []map[string]any{{
				"message": map[string]any{
					"role":    "assistant",
					"content": string(draftJSON),
				},
			}},
			"usage": map[string]any{"prompt_tokens": 500, "completion_tokens": 120},
		}),
	)

	res1 := client.WithToken(ownerToken).PostJSON(fmt.Sprintf("/api/v1/pipeline/%d/draft/generate", item.ID), map[string]any{
		"cv_document_id":  baseCV.ID,
		"idempotency_key": "draft-idem-1",
	}).AssertOK().
		AssertJSONPath("data.item.email_draft.to", "recruiter@acme.co").
		AssertJSONPath("data.item.email_draft.subject", "Application: Senior Go Engineer at Acme Corp")

	type draftExecEnv struct {
		Data struct {
			Wallet struct {
				AvailableMicroUSD int64 `json:"available_micro_usd"`
			} `json:"wallet"`
			Item models.PipelineItem `json:"item"`
		} `json:"data"`
	}
	balAfterFirst := res1.JSON[draftExecEnv]().Data.Wallet.AvailableMicroUSD
	if balAfterFirst >= 50_000 {
		t.Fatalf("expected wallet balance to decrease after draft generation, got %d", balAfterFirst)
	}

	// Replaying with same idempotency_key returns existing draft without double charge.
	resReplay := client.WithToken(ownerToken).PostJSON(fmt.Sprintf("/api/v1/pipeline/%d/draft/generate", item.ID), map[string]any{
		"cv_document_id":  baseCV.ID,
		"idempotency_key": "draft-idem-1",
	}).AssertOK()
	if got := resReplay.JSON[draftExecEnv]().Data.Wallet.AvailableMicroUSD; got != balAfterFirst {
		t.Fatalf("expected replay balance %d, got %d", balAfterFirst, got)
	}
	_ = aiFake
}

func TestPipelineGenerateEmailDraftRefundsOnUpstreamFailure(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "http://localhost:20130/v1",
		"AI_API_KEY":         "test-draft-key",
		"AI_MODEL":           "test-fast-model",
		"AI_TIMEOUT_SECONDS": "15",
	}))
	token, userID := registerUserForTest(client, "draft-refund@example.com")
	if _, err := db.Table("credit_wallets").WhereEq("user_id", userID).Update(client.Context(), db.Values{
		"topup_balance_micro_usd": int64(50_000),
	}); err != nil {
		t.Fatalf("fund wallet: %v", err)
	}

	vacancy := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Senior Go Engineer"
		v.Company = "RefundTest Co"
	})
	type itemEnv struct {
		Data models.PipelineItem `json:"data"`
	}
	item := client.WithToken(token).PostJSON("/api/v1/pipeline", map[string]any{
		"vacancy_id": vacancy.ID,
		"stage":      models.StageShortlisted,
	}).AssertCreated().JSON[itemEnv]().Data

	httpclienttest.New(client).Respond(
		"localhost:20130/v1/chat/completions",
		httpclienttest.Status(http.StatusInternalServerError),
	)

	client.WithToken(token).PostJSON(fmt.Sprintf("/api/v1/pipeline/%d/draft/generate", item.ID), map[string]any{
		"idempotency_key": "draft-idem-fail",
	}).AssertStatus(http.StatusBadGateway)

	type walletEnv struct {
		Data struct {
			Wallet struct {
				AvailableMicroUSD int64 `json:"available_micro_usd"`
			} `json:"wallet"`
		} `json:"data"`
	}
	balAfterFail := client.WithToken(token).GetJSON("/api/v1/billing/wallet").AssertOK().JSON[walletEnv]().Data.Wallet.AvailableMicroUSD
	if balAfterFail != 50_000 {
		t.Fatalf("expected refunded balance 50000 after failure, got %d", balAfterFail)
	}
}
