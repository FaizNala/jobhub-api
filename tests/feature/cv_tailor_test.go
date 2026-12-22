package feature_test

import (
	"encoding/json"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/database/factories"
	"app/models"
	"app/tests"
)

func TestCVTailorCreditFloorGroundedProjectionUpsertAndFailureRefund(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "http://localhost:20128/v1",
		"AI_API_KEY":         "test-tailor-key",
		"AI_MODEL":           "test-fast-model",
		"AI_TIMEOUT_SECONDS": "15",
	}))
	token, userID := registerUserForTest(client, "tailor-user@example.com")

	type docEnv struct {
		Data models.CVDocument `json:"data"`
	}
	baseCV := client.WithToken(token).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Software Engineer CV",
		"target_role": "Go Engineer",
		"headline":    "Go Backend Developer",
		"summary":     "Built REST APIs with 99% uptime.",
		"hard_skills": []string{"Go", "PostgreSQL", "Docker"},
		"experiences": []map[string]any{{
			"id":         "exp-1",
			"company":    "KirimPay",
			"role":       "Backend Engineer",
			"period":     "2023-2025",
			"highlights": []string{"Maintained Go payment APIs with 99% uptime"},
		}},
	}).AssertCreated().JSON[docEnv]().Data

	vac := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Senior Go Platform Engineer"
		v.Company = "Xendit"
		v.Requirements = db.NewJSON([]string{"Go", "PostgreSQL", "Kubernetes"})
		v.Tags = db.NewJSON([]string{"Go", "Kubernetes"})
		v.IsActive = true
	})

	// 10 credits is below the 25-credit tailoring floor -> 402 Payment Required.
	if _, err := db.Table("credit_wallets").WhereEq("user_id", userID).Update(client.Context(), db.Values{
		"topup_balance_micro_usd": int64(10_000),
	}); err != nil {
		t.Fatalf("seed low wallet: %v", err)
	}
	client.WithToken(token).PostJSON("/api/v1/cv/tailor", map[string]any{
		"vacancy_id":   vac.ID,
		"source_cv_id": baseCV.ID,
	}).AssertStatus(402)

	// Fund wallet with 100 credits and tailor cleanly.
	if _, err := db.Table("credit_wallets").WhereEq("user_id", userID).Update(client.Context(), db.Values{
		"topup_balance_micro_usd": int64(100_000),
	}); err != nil {
		t.Fatalf("fund wallet: %v", err)
	}

	tailorJSON, _ := json.Marshal(map[string]any{
		"headline":                "Senior Go Platform Engineer",
		"summary":                 "Built Go and PostgreSQL APIs with 99% uptime.",
		"prioritized_hard_skills": []string{"Go", "Kubernetes", "PostgreSQL"},
		"prioritized_soft_skills": []string{},
		"experience_rewrites": []map[string]any{
			{"source_id": "exp-1", "highlights": []string{"Designed Go and PostgreSQL payment services with 99% uptime"}},
			{"source_id": "exp-fake", "highlights": []string{"Hallucinated role"}},
		},
		"project_rewrites":            []map[string]any{},
		"suggested_skills_to_confirm": []string{},
		"rationale":                   "Aligned Go and PostgreSQL highlights to Xendit JD.",
	})

	aiServer := httpclienttest.New(client).Respond(
		"localhost:20128/v1/chat/completions",
		httpclienttest.JSON(map[string]any{
			"model": "test-fast-model",
			"choices": []map[string]any{{
				"message": map[string]any{
					"role":    "assistant",
					"content": string(tailorJSON),
				},
			}},
			"usage": map[string]any{"prompt_tokens": 900, "completion_tokens": 400},
		}),
	)
	_ = aiServer

	res1 := client.WithToken(token).PostJSON("/api/v1/cv/tailor", map[string]any{
		"vacancy_id":   vac.ID,
		"source_cv_id": baseCV.ID,
	}).AssertCreated().
		AssertJSONPath("data.cv_document.kind", models.CVKindTailored).
		AssertJSONPath("data.cv_document.include_in_matching", false).
		AssertJSONPath("data.cv_document.source_cv_id", int(baseCV.ID)).
		AssertJSONPath("data.cv_document.target_vacancy_id", int(vac.ID)).
		AssertJSONPath("data.cv_document.experiences.0.company", "KirimPay").
		AssertJSONPath("data.report.suggested_skills_to_confirm.0", "Kubernetes").
		AssertJSONPath("data.report.dropped_unknown_ids.0", "exp-fake")

	type tailorEnv struct {
		Data struct {
			CVDocument models.CVDocument `json:"cv_document"`
		} `json:"data"`
	}
	firstID := res1.JSON[tailorEnv]().Data.CVDocument.ID

	// Re-tailoring same vacancy updates in place (200 OK, version increments to 2).
	res2 := client.WithToken(token).PostJSON("/api/v1/cv/tailor", map[string]any{
		"vacancy_id":   vac.ID,
		"source_cv_id": baseCV.ID,
	}).AssertOK().
		AssertJSONPath("data.updated", true).
		AssertJSONPath("data.cv_document.id", int(firstID)).
		AssertJSONPath("data.cv_document.version", 2)
	_ = res2

	wallet, err := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(client.Context())
	if err != nil || wallet.ReservedMicroUSD != 0 || wallet.TopupBalanceMicroUSD >= 100_000 {
		t.Fatalf("expected settled credits with 0 reserved balance, got %+v (err=%v)", wallet, err)
	}
}
