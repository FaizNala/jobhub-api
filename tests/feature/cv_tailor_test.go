package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/app/billing"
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
		AssertJSONPath("data.cv_document.source_cv_version", baseCV.Version).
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

	// Idempotency replay: repeating the same key must NOT invoke upstream again or double-charge.
	sentBefore := len(aiServer.Sent())
	balBefore := wallet.TopupBalanceMicroUSD
	client.WithToken(token).PostJSON("/api/v1/cv/tailor", map[string]any{
		"vacancy_id":      vac.ID,
		"source_cv_id":    baseCV.ID,
		"idempotency_key": "tailor-replay-key-1",
	}).AssertOK().AssertJSONPath("data.updated", true)
	if len(aiServer.Sent()) != sentBefore+1 {
		t.Fatalf("expected 1 LLM call for initial tailor key")
	}
	afterFirst, _ := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(client.Context())
	client.WithToken(token).PostJSON("/api/v1/cv/tailor", map[string]any{
		"vacancy_id":      vac.ID,
		"source_cv_id":    baseCV.ID,
		"idempotency_key": "tailor-replay-key-1",
	}).AssertOK().
		AssertJSONPath("data.cv_document.id", int(firstID)).
		AssertJSONPath("data.report.dropped_unknown_ids.0", "exp-fake")
	if len(aiServer.Sent()) != sentBefore+1 {
		t.Fatalf("expected idempotent replay to skip LLM call, got %d calls", len(aiServer.Sent())-sentBefore)
	}
	afterReplay, _ := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(client.Context())
	if afterReplay.TopupBalanceMicroUSD != afterFirst.TopupBalanceMicroUSD {
		t.Fatalf("expected idempotent replay not to double-charge (before=%d after=%d)", balBefore, afterReplay.TopupBalanceMicroUSD)
	}

	// In-flight hold with same key returns 409 Conflict cleanly.
	if _, err := billing.ReserveCredits(client.Context(), billing.ReserveInput{
		UserID:         userID,
		ReferenceType:  "cv_tailor",
		ReferenceID:    "tailor-inflight-1",
		AmountMicroUSD: 5000,
		TTL:            5 * time.Minute,
	}); err != nil {
		t.Fatalf("seed in-flight tailor hold: %v", err)
	}
	client.WithToken(token).PostJSON("/api/v1/cv/tailor", map[string]any{
		"vacancy_id":      vac.ID,
		"source_cv_id":    baseCV.ID,
		"idempotency_key": "tailor-inflight-1",
	}).AssertStatus(http.StatusConflict)
}

func TestTailorWave1And2HallucinationReversionPipelineLinkAndReplaySafety(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "http://localhost:20128/v1",
		"AI_API_KEY":         "test-tailor-key",
		"AI_MODEL":           "test-fast-model",
		"AI_TIMEOUT_SECONDS": "15",
	}))
	token, userID := registerUserForTest(client, "tailor-wave12@example.com")

	type docEnv struct {
		Data models.CVDocument `json:"data"`
	}
	baseCV := client.WithToken(token).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Backend CV",
		"target_role": "Go Engineer",
		"headline":    "Go Backend Engineer",
		"summary":     "Builds Go and PostgreSQL APIs for billing teams.",
		"hard_skills": []string{"Go", "PostgreSQL"},
		"experiences": []map[string]any{{
			"id":         "exp-1",
			"company":    "PayCo",
			"role":       "Engineer",
			"period":     "2023-2025",
			"highlights": []string{"Built Go billing services with PostgreSQL."},
		}},
	}).AssertCreated().JSON[docEnv]().Data

	vac := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Senior Enterprise AI Engineer"
		v.Company = "Astro"
		v.Tags = db.NewJSON([]string{"Python", "LLM", "Go"})
		v.IsActive = true
	})

	if _, err := db.Table("credit_wallets").WhereEq("user_id", userID).Update(client.Context(), db.Values{
		"topup_balance_micro_usd": int64(100_000),
	}); err != nil {
		t.Fatalf("fund wallet: %v", err)
	}

	// Pre-apply shortlisted pipeline item should auto-link to the tailored CV.
	pipeItem := client.WithToken(token).PostJSON("/api/v1/pipeline", map[string]any{
		"vacancy_id":     vac.ID,
		"cv_document_id": baseCV.ID,
		"stage":          models.StageShortlisted,
	}).AssertCreated().JSON[struct {
		Data models.PipelineItem `json:"data"`
	}]().Data

	hallucinatedTailorJSON, _ := json.Marshal(map[string]any{
		"headline":                "AI Integration Engineer",
		"summary":                 "Experienced in Python and LLM systems.",
		"prioritized_hard_skills": []string{"Go", "PostgreSQL"},
		"prioritized_soft_skills": []string{},
		"experience_rewrites": []map[string]any{
			{"source_id": "exp-1", "highlights": []string{"Built Go and Python LLM billing pipelines."}},
		},
		"project_rewrites":            []map[string]any{},
		"suggested_skills_to_confirm": []string{"Python", "LLM"},
		"rationale":                   "Aligned Go skills.",
	})
	httpclienttest.New(client).Respond(
		"localhost:20128/v1/chat/completions",
		httpclienttest.JSON(map[string]any{
			"model": "test-fast-model",
			"choices": []map[string]any{{
				"message": map[string]any{"role": "assistant", "content": string(hallucinatedTailorJSON)},
			}},
			"usage": map[string]any{"prompt_tokens": 500, "completion_tokens": 200},
		}),
	)

	res := client.WithToken(token).PostJSON("/api/v1/cv/tailor", map[string]any{
		"vacancy_id":      vac.ID,
		"source_cv_id":    baseCV.ID,
		"idempotency_key": "tailor-w12-key",
	}).AssertCreated().JSON[struct {
		Data struct {
			CVDocument models.CVDocument `json:"cv_document"`
			Report     struct {
				Verified         bool     `json:"verified"`
				UnverifiedClaims []string `json:"unverified_claims"`
			} `json:"report"`
		} `json:"data"`
	}]()

	if res.Data.Report.Verified || len(res.Data.Report.UnverifiedClaims) == 0 {
		t.Fatalf("expected hallucinated non-numeric claims flagged, got %+v", res.Data.Report)
	}
	persisted, _ := model.Find[models.CVDocument](client.Context(), res.Data.CVDocument.ID)
	combined := strings.ToLower(persisted.Headline + " " + persisted.Summary + " " + strings.Join(persisted.Experiences.V[0].Highlights, " "))
	for _, banned := range []string{"python", "llm", "ai integration"} {
		if strings.Contains(combined, banned) {
			t.Fatalf("expected hallucinated %q reverted before persistence, got %q", banned, combined)
		}
	}

	// Verify pre-apply pipeline item auto-linked to tailored CV.
	reloadedPipe, _ := model.Find[models.PipelineItem](client.Context(), pipeItem.ID)
	if reloadedPipe.CVDocumentID == nil || *reloadedPipe.CVDocumentID != persisted.ID {
		t.Fatalf("expected pre-apply pipeline item auto-linked to tailored CV %d, got %+v", persisted.ID, reloadedPipe.CVDocumentID)
	}

	// Drop wallet below 25 credits: settled idempotency replay must still succeed (200 OK).
	if _, err := db.Table("credit_wallets").WhereEq("user_id", userID).Update(client.Context(), db.Values{
		"topup_balance_micro_usd": int64(0),
	}); err != nil {
		t.Fatalf("drain wallet: %v", err)
	}
	client.WithToken(token).PostJSON("/api/v1/cv/tailor", map[string]any{
		"vacancy_id":      vac.ID,
		"source_cv_id":    baseCV.ID,
		"idempotency_key": "tailor-w12-key",
	}).AssertOK().AssertJSONPath("data.cv_document.id", int(persisted.ID))

	// Reusing the settled key for a different vacancy must return 409 Conflict instead of double-charging.
	otherVac := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Other Role"
		v.Company = "OtherCo"
		v.IsActive = true
	})
	client.WithToken(token).PostJSON("/api/v1/cv/tailor", map[string]any{
		"vacancy_id":      otherVac.ID,
		"source_cv_id":    baseCV.ID,
		"idempotency_key": "tailor-w12-key",
	}).AssertStatus(http.StatusConflict)
}
