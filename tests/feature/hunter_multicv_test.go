package feature_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/database/factories"
	"app/models"
	"app/tests"
)

func TestHunterDualFocusTypedHandlesUpdateCVDocumentAndTailorTool(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "http://localhost:20128/v1",
		"AI_API_KEY":         "test-hunter-multicv",
		"AI_MODEL":           "test-fast-model",
		"AI_TIMEOUT_SECONDS": "15",
	}))
	token, userID := registerUserForTest(client, "hunter-multicv@example.com")
	promoteUserToPro(t, client, userID, time.Now().UTC().AddDate(0, 1, 0))
	if _, err := db.Table("credit_wallets").WhereEq("user_id", userID).Update(client.Context(), db.Values{
		"topup_balance_micro_usd": int64(250_000),
	}); err != nil {
		t.Fatalf("fund wallet: %v", err)
	}

	type docEnv struct {
		Data models.CVDocument `json:"data"`
	}
	primaryCV := client.WithToken(token).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Software Engineer CV",
		"target_role": "Software Engineer",
		"headline":    "Go Backend Engineer",
		"hard_skills": []string{"Go", "PostgreSQL"},
		"experiences": []map[string]any{{
			"id":         "exp-swe-1",
			"company":    "AcmeTech",
			"role":       "Go Developer",
			"period":     "2023-2025",
			"highlights": []string{"Built Go APIs"},
		}},
	}).AssertCreated().JSON[docEnv]().Data

	baristaCV := client.WithToken(token).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Barista CV",
		"target_role": "Barista",
		"headline":    "Espresso Barista",
		"hard_skills": []string{"Latte Art"},
	}).AssertCreated().JSON[docEnv]().Data

	vac := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Senior Go Engineer"
		v.Company = "Flip"
		v.Requirements = db.NewJSON([]string{"Go", "PostgreSQL", "Kafka"})
		v.IsActive = true
	})

	type pipeEnv struct {
		Data models.PipelineItem `json:"data"`
	}
	pipe := client.WithToken(token).PostJSON("/api/v1/pipeline", map[string]any{
		"vacancy_id":     vac.ID,
		"cv_document_id": primaryCV.ID,
		"stage":          models.StageShortlisted,
	}).AssertCreated().JSON[pipeEnv]().Data

	type sessionEnv struct {
		Data models.HunterSession `json:"data"`
	}
	session := client.WithToken(token).PostJSON("/api/v1/hunter/sessions", map[string]any{
		"title": "Dual Focus Test",
		"focus_context": map[string]any{
			"cv_document_id":   baristaCV.ID,
			"pipeline_item_id": pipe.ID,
		},
	}).AssertCreated().
		AssertJSONPath("data.focus_context.kind", "dual").
		AssertJSONPath("data.focus_context.cv_document_id", int(baristaCV.ID)).
		AssertJSONPath("data.focus_context.pipeline_item_id", int(pipe.ID)).
		JSON[sessionEnv]().Data

	updateArgs, _ := json.Marshal(map[string]any{
		"cv_handle":   fmt.Sprintf("cv_%d", baristaCV.ID),
		"headline":    "Specialty Coffee Barista",
		"hard_skills": []string{"V60", "Espresso Calibration"},
	})
	tailorArgs, _ := json.Marshal(map[string]any{
		"vacancy_handle":   fmt.Sprintf("vac_%d", vac.ID),
		"source_cv_handle": fmt.Sprintf("cv_%d", primaryCV.ID),
	})
	tailorOutput, _ := json.Marshal(map[string]any{
		"headline":                "Senior Go Engineer",
		"summary":                 "Experienced Go and PostgreSQL engineer.",
		"prioritized_hard_skills": []string{"Go", "PostgreSQL", "Kafka"},
		"prioritized_soft_skills": []string{},
		"experience_rewrites": []map[string]any{{
			"source_id":  "exp-swe-1",
			"highlights": []string{"Built resilient Go and PostgreSQL APIs"},
		}},
		"project_rewrites":            []map[string]any{},
		"suggested_skills_to_confirm": []string{},
		"rationale":                   "Targeted Flip backend requirements.",
	})

	aiServer := httpclienttest.New(client).Respond(
		"localhost:20128/v1/chat/completions",
		httpclienttest.NewSequence(
			httpclienttest.JSON(map[string]any{
				"model": "test-fast-model",
				"choices": []map[string]any{{
					"finish_reason": "tool_calls",
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{
							{
								"id":   "tc-1",
								"type": "function",
								"function": map[string]any{
									"name":      "update_cv_document",
									"arguments": string(updateArgs),
								},
							},
							{
								"id":   "tc-2",
								"type": "function",
								"function": map[string]any{
									"name":      "tailor_cv_for_vacancy",
									"arguments": string(tailorArgs),
								},
							},
						},
					},
				}},
				"usage": map[string]any{"prompt_tokens": 500, "completion_tokens": 120},
			}),
			// Second call is CompleteTailorJSON inside tailor_cv_for_vacancy.
			httpclienttest.JSON(map[string]any{
				"model": "test-fast-model",
				"choices": []map[string]any{{
					"message": map[string]any{
						"role":    "assistant",
						"content": string(tailorOutput),
					},
				}},
				"usage": map[string]any{"prompt_tokens": 600, "completion_tokens": 200},
			}),
			httpclienttest.JSON(map[string]any{
				"model": "test-fast-model",
				"choices": []map[string]any{{
					"message": map[string]any{
						"role":    "assistant",
						"content": "Updated your Barista CV and created a tailored Go CV for Flip.",
					},
				}},
				"usage": map[string]any{"prompt_tokens": 700, "completion_tokens": 40},
			}),
		),
	)

	client.WithToken(token).PostJSON("/api/v1/hunter/prompt", map[string]any{
		"session_id": session.ID,
		"prompt":     "Update Barista CV headline and tailor my Go CV for Flip",
	}).AssertCreated()

	aiServer.AssertSent(func(req *httpclienttest.Request) bool {
		body := string(req.Body)
		return strings.Contains(body, "<cv_library>") &&
			strings.Contains(body, fmt.Sprintf("cv_%d", baristaCV.ID)) &&
			strings.Contains(body, fmt.Sprintf("pipe_%d", pipe.ID)) &&
			strings.Contains(body, "<focused_cv")
	})

	// Primary CV must remain untouched; Barista CV updated; Tailored CV created.
	reloadedPrimary, _ := model.Find[models.CVDocument](client.Context(), primaryCV.ID)
	reloadedBarista, _ := model.Find[models.CVDocument](client.Context(), baristaCV.ID)
	if reloadedPrimary.Headline != "Go Backend Engineer" {
		t.Fatalf("expected primary CV untouched, got %q", reloadedPrimary.Headline)
	}
	if reloadedBarista.Headline != "Specialty Coffee Barista" || len(reloadedBarista.HardSkills.V) < 3 {
		t.Fatalf("expected Barista CV updated via typed handle, got %+v", reloadedBarista)
	}

	tailored, err := model.Query[models.CVDocument]().
		WhereEq("user_id", userID).
		WhereEq("kind", models.CVKindTailored).
		WhereEq("target_vacancy_id", vac.ID).
		First(client.Context())
	if err != nil || tailored.SourceCVID == nil || *tailored.SourceCVID != primaryCV.ID {
		t.Fatalf("expected tailored CV created from primary CV, got %+v (err=%v)", tailored, err)
	}

	wallet, _ := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(client.Context())
	if wallet.ReservedMicroUSD != 0 || wallet.TopupBalanceMicroUSD >= 250_000 {
		t.Fatalf("expected single settled hold with 0 reserved balance, got %+v", wallet)
	}
}
