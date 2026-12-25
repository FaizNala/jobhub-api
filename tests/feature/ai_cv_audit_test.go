package feature_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/app/ai"
	"app/app/billing"
	"app/database/factories"
	"app/models"
	"app/services"
	"app/tests"
)

func openRouterAuditResponse(modelName, summary string, score int, costUSD float64) httpclienttest.Answer {
	auditJSON, _ := json.Marshal(models.CVAuditResult{
		OverallScore: score,
		SemanticChecks: map[string]bool{
			"specific_summary":         true,
			"outcome_or_craft_clear":   true,
			"skills_evidenced_in_work": true,
			"concise_ats_phrasing":     true,
			"role_fit_alignment":       true,
		},
		Summary:         summary,
		Strengths:       []string{"Clear backend architecture ownership", "Measurable throughput metrics"},
		Gaps:            []string{"Missing formal incident MTTR numbers"},
		MissingKeywords: []string{"PostgreSQL", "Kubernetes"},
		BulletRewrites: []models.CVAuditRewrite{
			{
				Section:   "Experience",
				Original:  "Built backend APIs for billing.",
				Suggested: "Engineered idempotent Go billing ledger APIs processing 10k+ daily transactions with zero double-charges.",
				Reason:    "Quantifies reliability and financial domain impact.",
			},
		},
	})

	return httpclienttest.JSON(map[string]any{
		"model": modelName,
		"choices": []map[string]any{
			{
				"message": map[string]any{
					"content": string(auditJSON),
				},
			},
		},
		"usage": map[string]any{
			"prompt_tokens":     820,
			"completion_tokens": 240,
			"cost":              costUSD,
			"prompt_tokens_details": map[string]any{
				"cached_tokens": 120,
			},
		},
	})
}

func TestAIAuditRequiresCreditsAndReturns402WhenWalletEmpty(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "https://openrouter.ai/api/v1",
		"AI_API_KEY":         "test-openrouter-key",
		"AI_TIMEOUT_SECONDS": "15",
	}))

	client.GetJSON("/api/v1/cv/audits").AssertUnauthorized()
	client.PostJSON("/api/v1/cv/audit", map[string]any{}).AssertUnauthorized()

	_, token := registerBillingTestUser(client, "ai-empty-wallet@example.com")

	client.WithToken(token).
		GetJSON("/api/v1/cv/audits").
		AssertOK().
		AssertJSONPath("data.meta.tier", models.AITierStandard).
		AssertJSONPath("data.meta.available_credits", 0).
		AssertJSONPath("data.meta.ai_configured", true)

	client.WithToken(token).
		PostJSON("/api/v1/cv/audit", map[string]any{}).
		AssertPaymentRequired()
}

func TestFreeUserRunsStandardAuditAndSettlesActualUsage(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "https://openrouter.ai/api/v1",
		"AI_API_KEY":         "test-openrouter-key",
		"AI_TIMEOUT_SECONDS": "15",
	}))

	aiServer := httpclienttest.New(client).Respond(
		"openrouter.ai/api/v1/chat/completions",
		openRouterAuditResponse(
			"openai/gpt-4o-mini",
			"Strong Go foundations; tighten measurable reliability bullets.",
			81,
			0.0005,
		),
	)

	userID, token := registerBillingTestUser(client, "ai-standard-user@example.com")

	client.WithToken(token).PutJSON("/api/v1/cv/profile", map[string]any{
		"headline":    "Go Backend Engineer",
		"summary":     "Backend engineer designing reliable Go APIs and PostgreSQL services for production teams.",
		"hard_skills": []string{"Go", "PostgreSQL"},
	}).AssertOK()

	wallet, err := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(client.Context())
	if err != nil {
		t.Fatalf("load wallet: %v", err)
	}
	if err := model.Update(client.Context(), &wallet, db.Values{
		"topup_balance_micro_usd": int64(50_000),
	}); err != nil {
		t.Fatalf("seed wallet balance: %v", err)
	}

	firstRes := client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{
		"idempotency_key": "audit-key-1",
	}).AssertCreated()

	firstPayload := firstRes.JSON[struct {
		Data struct {
			Audit  models.CVAudit `json:"audit"`
			Wallet struct {
				AvailableMicroUSD int64 `json:"available_micro_usd"`
				AvailableCredits  int64 `json:"available_credits"`
				ReservedMicroUSD  int64 `json:"reserved_micro_usd"`
			} `json:"wallet"`
		} `json:"data"`
	}]()

	if firstPayload.Data.Audit.Tier != models.AITierStandard {
		t.Fatalf("expected standard tier, got %s", firstPayload.Data.Audit.Tier)
	}
	if firstPayload.Data.Audit.CostMicroUSD != 625 {
		t.Fatalf("expected billed cost 625 microUSD ($0.0005 * 1.25), got %d", firstPayload.Data.Audit.CostMicroUSD)
	}
	if firstPayload.Data.Wallet.AvailableMicroUSD != 49_375 || firstPayload.Data.Wallet.ReservedMicroUSD != 0 {
		t.Fatalf("unexpected wallet after settle: %+v", firstPayload.Data.Wallet)
	}

	aiServer.AssertSent(func(req *httpclienttest.Request) bool {
		body := req.Data()
		if body["model"] != "openai/gpt-4o-mini" {
			return false
		}
		_, hasProvider := body["provider"]
		return hasProvider && req.HasHeader("Authorization", "Bearer test-openrouter-key")
	})

	// Replay with identical idempotency_key returns 200 OK without calling upstream again.
	client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{
		"idempotency_key": "audit-key-1",
	}).AssertOK().AssertJSONPath("data.audit.id", firstPayload.Data.Audit.ID)

	aiServer.AssertSentCount(1)

	// Consecutive calls without idempotency_key store SQL NULL and do not collide.
	client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{}).AssertCreated()
	client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{}).AssertCreated()

	aiServer.AssertSentCount(3)

	listRes := client.WithToken(token).GetJSON("/api/v1/cv/audits").AssertOK()
	listPayload := listRes.JSON[struct {
		Data struct {
			Audits []models.CVAudit `json:"audits"`
		} `json:"data"`
	}]()
	if len(listPayload.Data.Audits) != 3 {
		t.Fatalf("expected 3 saved cv_audits, got %d", len(listPayload.Data.Audits))
	}
}

func TestConcurrentAuditWithSameIdempotencyKeyReturns409WhileInFlight(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "https://openrouter.ai/api/v1",
		"AI_API_KEY":         "test-openrouter-key",
		"AI_TIMEOUT_SECONDS": "15",
	}))
	aiServer := httpclienttest.New(client).Respond(
		"openrouter.ai/api/v1/chat/completions",
		openRouterAuditResponse("openai/gpt-4o-mini", "Should not execute", 70, 0.001),
	)

	userID, token := registerBillingTestUser(client, "ai-conflict@example.com")
	wallet, err := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(client.Context())
	if err != nil {
		t.Fatalf("load wallet: %v", err)
	}
	if err := model.Update(client.Context(), &wallet, db.Values{
		"topup_balance_micro_usd": int64(50_000),
	}); err != nil {
		t.Fatalf("seed wallet: %v", err)
	}

	if _, err := billing.ReserveCredits(client.Context(), billing.ReserveInput{
		UserID:         userID,
		ReferenceType:  "cv_audit",
		ReferenceID:    "inflight-key-1",
		AmountMicroUSD: 2000,
		TTL:            10 * time.Minute,
	}); err != nil {
		t.Fatalf("seed in-flight hold: %v", err)
	}

	res := client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{
		"idempotency_key": "inflight-key-1",
	})
	res.AssertStatus(http.StatusConflict)
	aiServer.AssertSentCount(0)
}

func TestProSubscriberRoutesToDeepModel(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "https://openrouter.ai/api/v1",
		"AI_API_KEY":         "test-openrouter-key",
		"AI_TIMEOUT_SECONDS": "15",
	}))
	aiServer := httpclienttest.New(client).Respond(
		"openrouter.ai/api/v1/chat/completions",
		openRouterAuditResponse(
			"anthropic/claude-3.5-sonnet",
			"Deep executive positioning analysis tailored to Staff Backend Engineer role.",
			88,
			0.012,
		),
	)

	userID, token := registerBillingTestUser(client, "ai-pro-user@example.com")

	proPlan, err := model.Query[models.Plan]().WhereEq("slug", models.PlanSlugPro).First(client.Context())
	if err != nil {
		t.Fatalf("load pro plan: %v", err)
	}
	sub, err := model.Query[models.UserSubscription]().WhereEq("user_id", userID).First(client.Context())
	if err != nil {
		t.Fatalf("load user subscription: %v", err)
	}
	if err := model.Update(client.Context(), &sub, db.Values{
		"plan_id": proPlan.ID,
		"status":  models.SubscriptionStatusActive,
	}); err != nil {
		t.Fatalf("upgrade subscription to pro: %v", err)
	}

	wallet, err := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(client.Context())
	if err != nil {
		t.Fatalf("load wallet: %v", err)
	}
	if err := model.Update(client.Context(), &wallet, db.Values{
		"monthly_allowance_micro_usd": int64(5_000_000),
	}); err != nil {
		t.Fatalf("seed pro monthly allowance: %v", err)
	}
	client.WithToken(token).PutJSON("/api/v1/cv/profile", map[string]any{
		"headline":    "Staff Backend Engineer",
		"summary":     "Builds distributed Go services and PostgreSQL ledgers for production fintech systems.",
		"hard_skills": []string{"Go", "PostgreSQL", "Distributed Systems"},
		"experiences": []map[string]any{{
			"id":         "exp-pro-1",
			"company":    "Fintech Core",
			"role":       "Staff Backend Engineer",
			"period":     "2022 - Present",
			"highlights": []string{"Owned core distributed ledger architecture in Go and PostgreSQL."},
		}},
	}).AssertOK()

	desc := "Own core distributed ledger architecture in Go and PostgreSQL."
	vacancy := models.Vacancy{
		Title:          "Staff Backend Engineer",
		Company:        "Fintech Core",
		CompanyInitial: "F",
		Location:       "Remote",
		WorkplaceType:  models.WorkplaceRemote,
		EmploymentType: models.EmploymentFullTime,
		Salary:         "$190k",
		Category:       "Engineering",
		Tags:           db.NewJSON([]string{"Go", "PostgreSQL"}),
		CardVariant:    "dark",
		Requirements:   db.NewJSON([]string{"Go", "PostgreSQL", "Distributed Systems"}),
		Description:    &desc,
		SourceProvider: "manual",
		IsActive:       true,
	}
	if err := model.Create(client.Context(), &vacancy); err != nil {
		t.Fatalf("create target vacancy: %v", err)
	}

	res := client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{
		"vacancy_id":      vacancy.ID,
		"idempotency_key": "pro-audit-1",
	}).AssertCreated()

	res.AssertJSONPath("data.audit.tier", models.AITierDeep).
		AssertJSONPath("data.audit.model_used", "anthropic/claude-3.5-sonnet").
		AssertJSONPath("data.audit.vacancy_id", vacancy.ID)

	aiServer.AssertSent(func(req *httpclienttest.Request) bool {
		body := req.Data()
		return body["model"] == "anthropic/claude-3.5-sonnet"
	})
}

func TestUpstreamFailureMalformedJSONAndMissingKeyRefundOrFailCleanly(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "https://openrouter.ai/api/v1",
		"AI_API_KEY":         "test-openrouter-key",
		"AI_TIMEOUT_SECONDS": "15",
	}))

	aiServer := httpclienttest.New(client).Respond(
		"openrouter.ai/api/v1/chat/completions",
		httpclienttest.NewSequence(
			httpclienttest.Status(500),
			httpclienttest.JSON(map[string]any{
				"model": "openai/gpt-4o-mini",
				"choices": []map[string]any{
					{"message": map[string]any{"content": "{not valid json"}},
				},
			}),
			httpclienttest.JSON(map[string]any{
				"model": "openai/gpt-4o-mini",
				"choices": []map[string]any{
					{"message": map[string]any{"content": "{still not valid json"}},
				},
			}),
		),
	)

	userID, token := registerBillingTestUser(client, "ai-refund-checks@example.com")
	wallet, err := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(client.Context())
	if err != nil {
		t.Fatalf("load wallet: %v", err)
	}
	if err := model.Update(client.Context(), &wallet, db.Values{
		"topup_balance_micro_usd": int64(50_000),
	}); err != nil {
		t.Fatalf("seed wallet: %v", err)
	}
	client.WithToken(token).PutJSON("/api/v1/cv/profile", map[string]any{
		"headline":    "Go Backend Engineer",
		"summary":     "Builds reliable Go APIs and PostgreSQL services for production teams.",
		"hard_skills": []string{"Go", "PostgreSQL"},
		"experiences": []map[string]any{{
			"id":         "exp-refund-1",
			"company":    "CorePay",
			"role":       "Backend Engineer",
			"period":     "2023 - Present",
			"highlights": []string{"Built billing APIs in Go with PostgreSQL persistence."},
		}},
	}).AssertOK()

	// 1. Upstream HTTP 500 -> 502 Bad Gateway + 100% refund
	client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{
		"idempotency_key": "fail-500",
	}).AssertStatus(http.StatusBadGateway)

	// 2. Malformed JSON output -> retried once, then 502 Bad Gateway + 100% refund
	client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{
		"idempotency_key": "fail-json",
	}).AssertStatus(http.StatusBadGateway)

	aiServer.AssertSentCount(3)

	reloadedWallet, err := model.Find[models.CreditWallet](client.Context(), wallet.ID)
	if err != nil {
		t.Fatalf("reload wallet: %v", err)
	}
	if reloadedWallet.TopupBalanceMicroUSD != 50_000 || reloadedWallet.ReservedMicroUSD != 0 {
		t.Fatalf("expected 100%% refunded wallet (50000 avail, 0 reserved), got %+v", reloadedWallet)
	}

	auditsCount, err := model.Query[models.CVAudit]().WhereEq("user_id", userID).Count(client.Context())
	if err != nil {
		t.Fatalf("count audits: %v", err)
	}
	if auditsCount != 0 {
		t.Fatalf("expected 0 saved cv_audits after failed runs, got %d", auditsCount)
	}

	// 3. Empty AI_API_KEY -> 503 Service Unavailable before any credit hold is created.
	unconfiguredClient := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL": "https://openrouter.ai/api/v1",
		"AI_API_KEY":  "",
	}))
	noKeyUserID, noKeyToken := registerBillingTestUser(unconfiguredClient, "ai-unconfigured@example.com")
	noKeyWallet, err := model.Query[models.CreditWallet]().WhereEq("user_id", noKeyUserID).First(unconfiguredClient.Context())
	if err != nil {
		t.Fatalf("load unconfigured user wallet: %v", err)
	}
	if err := model.Update(unconfiguredClient.Context(), &noKeyWallet, db.Values{
		"topup_balance_micro_usd": int64(50_000),
	}); err != nil {
		t.Fatalf("seed unconfigured user wallet: %v", err)
	}

	unconfiguredClient.WithToken(noKeyToken).
		PostJSON("/api/v1/cv/audit", map[string]any{}).
		AssertStatus(http.StatusServiceUnavailable)

	holdsCount, err := model.Query[models.CreditHold]().WhereEq("user_id", noKeyUserID).Count(unconfiguredClient.Context())
	if err != nil {
		t.Fatalf("count holds: %v", err)
	}
	if holdsCount != 0 {
		t.Fatalf("expected zero holds when AI_API_KEY is missing, got %d", holdsCount)
	}
}

func TestEnvAIModelOverridesDBAndFallsBackWhenResponseFormatRejected(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "http://localhost:20128/v1",
		"AI_API_KEY":         "9router-test-key",
		"AI_MODEL":           "combo-fast",
		"AI_DEEP_MODEL":      "combo-pro",
		"AI_TIMEOUT_SECONDS": "15",
	}))

	aiServer := httpclienttest.New(client).Respond(
		"localhost:20128/v1/chat/completions",
		httpclienttest.NewSequence(
			httpclienttest.JSON(map[string]any{
				"error": map[string]any{"message": "response_format unsupported by backend model"},
			}).WithStatus(http.StatusBadRequest),
			openRouterAuditResponse(
				"combo-fast",
				"Strong distributed Go profile with clear latency ownership.",
				88,
				0,
			),
		),
	)

	userID, token := registerBillingTestUser(client, "ai-9router-audit@example.com")
	wallet, err := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(client.Context())
	if err != nil {
		t.Fatalf("load wallet: %v", err)
	}
	if err := model.Update(client.Context(), &wallet, db.Values{
		"topup_balance_micro_usd": int64(50_000),
	}); err != nil {
		t.Fatalf("seed wallet: %v", err)
	}

	client.WithToken(token).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Software Engineer",
		"target_role": "Backend Engineer",
		"headline":    "Senior Go Backend Engineer",
		"summary":     "Backend engineer designing resilient Go APIs, PostgreSQL billing systems, and observable microservices.",
		"hard_skills": []string{"Go", "PostgreSQL", "Docker", "Kubernetes"},
		"soft_skills": []string{"Ownership", "Mentoring"},
		"experiences": []map[string]any{{
			"id":         "exp-9r-1",
			"company":    "FinCore",
			"role":       "Senior Backend Engineer",
			"period":     "2022 - Present",
			"highlights": []string{"Cut p95 API latency by 40% across 10k daily requests."},
		}},
	}).AssertCreated()

	auditRes := client.WithToken(token).
		PostJSON("/api/v1/cv/audit", map[string]any{
			"idempotency_key": "9router-audit-1",
		}).
		AssertCreated().
		AssertJSONPath("data.audit.model_used", "combo-fast").
		AssertJSONPath("data.audit.result.rubric_version", "cv_audit_v1")
	auditPayload := auditRes.JSON[struct {
		Data struct {
			Audit struct {
				Result models.CVAuditResult `json:"result"`
			} `json:"audit"`
		} `json:"data"`
	}]()
	if auditPayload.Data.Audit.Result.DeterministicScore == nil || auditPayload.Data.Audit.Result.SemanticScore == nil {
		t.Fatalf("expected deterministic_score and semantic_score populated, got %+v", auditPayload.Data.Audit.Result)
	}
	if auditPayload.Data.Audit.Result.OverallScore <= 0 || auditPayload.Data.Audit.Result.OverallScore > 100 {
		t.Fatalf("unexpected hybrid overall_score: %d", auditPayload.Data.Audit.Result.OverallScore)
	}

	aiServer.AssertSentCount(2)
	sent := aiServer.Sent()
	firstBody := string(sent[0].Body)
	retryBody := string(sent[1].Body)

	if !strings.Contains(firstBody, `"model":"combo-fast"`) || !strings.Contains(firstBody, `"response_format"`) {
		t.Fatalf("expected initial request with combo-fast and response_format, got %s", firstBody)
	}
	if strings.Contains(firstBody, `"models":[`) || strings.Contains(firstBody, `"require_parameters"`) {
		t.Fatalf("expected OpenRouter-only fields omitted for 9Router URL, got %s", firstBody)
	}
	if !strings.Contains(retryBody, `"model":"combo-fast"`) || strings.Contains(retryBody, `"response_format"`) {
		t.Fatalf("expected retry request without response_format, got %s", retryBody)
	}
}

func TestAuditScopingApply0CreditAndHunterContinuity(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "https://openrouter.ai/api/v1",
		"AI_API_KEY":         "test-openrouter-key",
		"AI_TIMEOUT_SECONDS": "15",
	}))
	ctx := client.Context()

	userID, token := registerBillingTestUser(client, "audit-continuity@example.com")
	proPlan, err := model.Query[models.Plan]().WhereEq("slug", models.PlanSlugPro).First(ctx)
	if err != nil {
		t.Fatalf("load pro plan: %v", err)
	}
	sub, _ := model.Query[models.UserSubscription]().WhereEq("user_id", userID).First(ctx)
	_ = model.Update(ctx, &sub, db.Values{"plan_id": proPlan.ID, "status": models.SubscriptionStatusActive})

	wallet, _ := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(ctx)
	_ = model.Update(ctx, &wallet, db.Values{"topup_balance_micro_usd": int64(200_000)})

	// Seed primary CV and a secondary Role CV.
	primaryRes := client.WithToken(token).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Software Engineer CV",
		"target_role": "Software Engineer",
		"headline":    "Backend Go Engineer",
		"summary":     "Builds distributed Go APIs.",
		"experiences": []map[string]any{
			{
				"id":         "exp-primary-1",
				"company":    "CorePay",
				"role":       "Backend Engineer",
				"period":     "2024 - Present",
				"highlights": []string{"Built billing APIs in Go."},
			},
		},
	}).AssertCreated().JSON[struct {
		Data models.CVDocument `json:"data"`
	}]()
	secondaryRes := client.WithToken(token).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Barista CV",
		"target_role": "Barista",
		"headline":    "Specialty Coffee Barista",
		"summary":     "Handles espresso calibration and guest service.",
		"hard_skills": []string{"Espresso"},
		"experiences": []map[string]any{
			{
				"id":         "exp-barista-1",
				"company":    "Kopi Pagi",
				"role":       "Barista",
				"period":     "2025 - Present",
				"highlights": []string{"Made coffee for customers."},
			},
		},
	}).AssertCreated().JSON[struct {
		Data models.CVDocument `json:"data"`
	}]()

	bulletIdx := 0
	auditJSON, _ := json.Marshal(models.CVAuditResult{
		OverallScore:    72,
		Summary:         "Add sharper operational phrasing.",
		Strengths:       []string{"Relevant cafe experience"},
		Gaps:            []string{"Missing latte art phrasing"},
		MissingKeywords: []string{"Latte Art"},
		BulletRewrites: []models.CVAuditRewrite{
			{
				Section:     "Experience",
				TargetType:  "experience",
				SourceID:    "exp-barista-1",
				BulletIndex: &bulletIdx,
				Original:    "Made coffee for customers.",
				Suggested:   "Prepared espresso drinks consistently and maintained dial-in quality for customers.",
				Reason:      "Stronger action verb and scope without inventing metrics.",
			},
			{
				Section:     "Experience",
				TargetType:  "experience",
				SourceID:    "exp-barista-1",
				BulletIndex: &bulletIdx,
				Original:    "Made coffee for customers.",
				Suggested:   "Prepared espresso drinks consistently and served 120 guests daily.",
				Reason:      "Stronger action verb and scope.",
			},
		},
	})
	httpclienttest.New(client).Respond(
		"openrouter.ai/api/v1/chat/completions",
		httpclienttest.JSON(map[string]any{
			"model": "openai/gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": string(auditJSON)}},
			},
			"usage": map[string]any{"prompt_tokens": 300, "completion_tokens": 120, "cost": 0.0002},
		}),
	)

	auditExec := client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{
		"cv_document_id":  secondaryRes.Data.ID,
		"idempotency_key": "audit-barista-1",
	}).AssertCreated().JSON[struct {
		Data struct {
			Audit struct {
				ID      int64                `json:"id"`
				CVTitle *string              `json:"cv_title"`
				IsStale bool                 `json:"is_stale"`
				Result  models.CVAuditResult `json:"result"`
			} `json:"audit"`
			Wallet struct {
				AvailableMicroUSD int64 `json:"available_micro_usd"`
			} `json:"wallet"`
		} `json:"data"`
	}]()

	auditID := auditExec.Data.Audit.ID
	if auditExec.Data.Audit.CVTitle == nil || *auditExec.Data.Audit.CVTitle != "Barista CV" {
		t.Fatalf("expected cv_title snapshot Barista CV, got %v", auditExec.Data.Audit.CVTitle)
	}
	if len(auditExec.Data.Audit.Result.BulletRewrites) != 2 || len(auditExec.Data.Audit.Result.BulletRewrites[1].UnverifiedClaims) == 0 {
		t.Fatalf("expected invented 120 metric flagged as unverified on rewrite[1], got %+v", auditExec.Data.Audit.Result.BulletRewrites)
	}

	// Filtering by primary CV must NOT return the Barista audit.
	primaryList := client.WithToken(token).GetJSON("/api/v1/cv/audits?cv_document_id=" + strconv.FormatInt(primaryRes.Data.ID, 10)).AssertOK().JSON[struct {
		Data struct {
			Audits []models.CVAudit `json:"audits"`
		} `json:"data"`
	}]()
	if len(primaryList.Data.Audits) != 0 {
		t.Fatalf("expected 0 audits for primary CV, got %d", len(primaryList.Data.Audits))
	}

	// Unverified rewrite[1] must be refused even when explicitly targeted.
	client.WithToken(token).PostJSON("/api/v1/cv/audits/"+strconv.FormatInt(auditID, 10)+"/apply", map[string]any{
		"rewrite_indices":  []int{1},
		"expected_version": 1,
	}).AssertOK().
		AssertJSONPath("data.applied_rewrites", []any{}).
		AssertJSONPath("data.skipped_rewrites.0.reason", "unverified_claim").
		AssertJSONPath("data.version", 1)

	// Apply verified rewrite[0] + keyword at 0 credit cost, replacing bullet in place (no duplicate).
	balBefore := auditExec.Data.Wallet.AvailableMicroUSD
	applyRes := client.WithToken(token).PostJSON("/api/v1/cv/audits/"+strconv.FormatInt(auditID, 10)+"/apply", map[string]any{
		"rewrite_indices":  []int{0},
		"add_keywords":     []string{"Latte Art"},
		"expected_version": 1,
	}).AssertOK().JSON[struct {
		Data struct {
			CVDocument      models.CVDocument `json:"cv_document"`
			AppliedRewrites []int             `json:"applied_rewrites"`
			AddedKeywords   []string          `json:"added_keywords"`
		} `json:"data"`
	}]()
	if len(applyRes.Data.AppliedRewrites) != 1 || len(applyRes.Data.AddedKeywords) != 1 {
		t.Fatalf("unexpected apply result: %+v", applyRes.Data)
	}
	if len(applyRes.Data.CVDocument.Experiences.V[0].Highlights) != 1 {
		t.Fatalf("expected in-place bullet replacement (len 1), got %+v", applyRes.Data.CVDocument.Experiences.V[0].Highlights)
	}

	reloadedWallet, _ := model.Find[models.CreditWallet](ctx, wallet.ID)
	if reloadedWallet.TopupBalanceMicroUSD != balBefore {
		t.Fatalf("expected 0-credit apply, wallet changed from %d to %d", balBefore, reloadedWallet.TopupBalanceMicroUSD)
	}

	// Stale expected_version returns 409 Conflict.
	client.WithToken(token).PostJSON("/api/v1/cv/audits/"+strconv.FormatInt(auditID, 10)+"/apply", map[string]any{
		"rewrite_indices":  []int{0},
		"expected_version": 1,
	}).AssertStatus(http.StatusConflict)

	// GET /v1/cv/audits/{audit} reports smart staleness (is_stale=false) right after applying its own fixes.
	client.WithToken(token).GetJSON("/api/v1/cv/audits/"+strconv.FormatInt(auditID, 10)).
		AssertOK().
		AssertJSONPath("data.is_stale", false).
		AssertJSONPath("data.applied_cv_version", 2).
		AssertJSONPath("data.current_cv_version", 2).
		AssertJSONPath("data.applied_indices.0", 0)

	// A subsequent manual edit bumps version past applied_cv_version and flips is_stale=true.
	client.WithToken(token).PutJSON("/api/v1/cv/documents/"+strconv.FormatInt(secondaryRes.Data.ID, 10), map[string]any{
		"summary": "Handles espresso calibration, latte art, and guest service across busy morning shifts.",
	}).AssertOK()
	client.WithToken(token).GetJSON("/api/v1/cv/audits/"+strconv.FormatInt(auditID, 10)).
		AssertOK().
		AssertJSONPath("data.is_stale", true).
		AssertJSONPath("data.current_cv_version", 3)

	// Creating a Hunter session focused on this audit seeds an audit-aware welcome message.
	sessRes := client.WithToken(token).PostJSON("/api/v1/hunter/sessions", map[string]any{
		"focus_context": map[string]any{"audit_id": auditID},
	}).AssertCreated().JSON[struct {
		Data models.HunterSession `json:"data"`
	}]()
	if sessRes.Data.FocusContext == nil || sessRes.Data.FocusContext.V.AuditID != auditID {
		t.Fatalf("expected audit_id preserved in session focus_context, got %+v", sessRes.Data.FocusContext)
	}
	msgsRes := client.WithToken(token).GetJSON("/api/v1/hunter/sessions/" + strconv.FormatInt(sessRes.Data.ID, 10) + "/messages").AssertOK().JSON[struct {
		Data []models.HunterMessage `json:"data"`
	}]()
	wantScoreTag := strconv.Itoa(auditExec.Data.Audit.Result.OverallScore) + "/100"
	if len(msgsRes.Data) == 0 || !strings.Contains(msgsRes.Data[0].Content, wantScoreTag) {
		t.Fatalf("expected audit-aware welcome message mentioning score %s, got %+v", wantScoreTag, msgsRes.Data)
	}
}

func TestAuditWave1EmptyCVInactiveVacancyAndUnownedSkillRewriteBlocked(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "https://openrouter.ai/api/v1",
		"AI_API_KEY":         "test-openrouter-key",
		"AI_TIMEOUT_SECONDS": "15",
	}))
	userID, token := registerBillingTestUser(client, "audit-wave1@example.com")
	if _, err := db.Table("credit_wallets").WhereEq("user_id", userID).Update(client.Context(), db.Values{
		"topup_balance_micro_usd": int64(50_000),
	}); err != nil {
		t.Fatalf("seed wallet: %v", err)
	}

	// Funded user with empty CV gets 422 before reserving credits.
	client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{}).AssertStatus(http.StatusUnprocessableEntity)

	// Populate CV and test inactive vacancy -> 404.
	client.WithToken(token).PutJSON("/api/v1/cv/profile", map[string]any{
		"headline":    "Go Backend Engineer",
		"summary":     "Builds reliable Go and PostgreSQL services for internal platforms.",
		"hard_skills": []string{"Go", "PostgreSQL"},
		"experiences": []map[string]any{{
			"id":         "exp-1",
			"company":    "CorePay",
			"role":       "Engineer",
			"period":     "2023-2025",
			"highlights": []string{"Built Go billing APIs with PostgreSQL persistence."},
		}},
	}).AssertOK()

	inactiveVac := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Closed AI Role"
		v.Company = "OldCo"
	})
	if _, err := db.Table("vacancies").WhereEq("id", inactiveVac.ID).Update(client.Context(), db.Values{"is_active": false}); err != nil {
		t.Fatalf("deactivate vacancy: %v", err)
	}
	client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{
		"vacancy_id": inactiveVac.ID,
	}).AssertNotFound()

	activeVac := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Senior AI Engineer"
		v.Company = "Astro"
		v.Tags = db.NewJSON([]string{"Python", "LLM"})
		v.IsActive = true
	})

	hallucinatedAuditJSON, _ := json.Marshal(map[string]any{
		"overall_score": 88,
		"summary":       "Strong Go backend engineer with AI gaps.",
		"strengths":     []string{"Go APIs"},
		"gaps":          []string{"No Python", "No LLM", "No AWS"},
		"missing_keywords": []string{
			"Python",
			"LLM",
		},
		"semantic_checks": map[string]any{
			"specific_summary":         true,
			"outcome_or_craft_clear":   true,
			"skills_evidenced_in_work": true,
			"concise_ats_phrasing":     true,
			"role_fit_alignment":       false,
		},
		"bullet_rewrites": []map[string]any{{
			"section":      "Experience",
			"target_type":  "experience",
			"source_id":    "exp-1",
			"bullet_index": 0,
			"original":     "Built Go billing APIs with PostgreSQL persistence.",
			"suggested":    "Built Go and Python LLM billing APIs with PostgreSQL persistence.",
			"reason":       "Add missing stack keywords.",
		}},
	})

	httpclienttest.New(client).Respond(
		"openrouter.ai/api/v1/chat/completions",
		httpclienttest.JSON(map[string]any{
			"model": "openai/gpt-4o-mini",
			"choices": []map[string]any{{
				"message": map[string]any{"role": "assistant", "content": string(hallucinatedAuditJSON)},
			}},
			"usage": map[string]any{"prompt_tokens": 500, "completion_tokens": 250},
		}),
	)

	auditRes := client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{
		"vacancy_id": activeVac.ID,
	}).AssertCreated().JSON[struct {
		Data struct {
			Audit models.CVAudit `json:"audit"`
		} `json:"data"`
	}]()

	audit := auditRes.Data.Audit
	if audit.Result.V.OverallScore > 55 {
		t.Fatalf("expected misaligned role_fit audit capped <=55, got %d", audit.Result.V.OverallScore)
	}
	if len(audit.Result.V.BulletRewrites) != 1 {
		t.Fatalf("expected 1 rewrite returned, got %+v", audit.Result.V.BulletRewrites)
	}
	rw := audit.Result.V.BulletRewrites[0]
	if rw.Verified == nil || *rw.Verified || len(rw.UnverifiedClaims) == 0 {
		t.Fatalf("expected Python/LLM rewrite flagged unverified, got %+v", rw)
	}

	// Applying the flagged rewrite must skip it with reason unverified_claim.
	applyRes := client.WithToken(token).PostJSON("/api/v1/cv/audits/"+strconv.FormatInt(audit.ID, 10)+"/apply", map[string]any{
		"rewrite_indices": []int{0},
	}).AssertOK().JSON[struct {
		Data struct {
			AppliedRewrites []int `json:"applied_rewrites"`
			SkippedRewrites []struct {
				Index  int    `json:"index"`
				Reason string `json:"reason"`
			} `json:"skipped_rewrites"`
		} `json:"data"`
	}]()
	if len(applyRes.Data.AppliedRewrites) != 0 || len(applyRes.Data.SkippedRewrites) != 1 || applyRes.Data.SkippedRewrites[0].Reason != "unverified_claim" {
		t.Fatalf("expected flagged rewrite skipped as unverified_claim, got %+v", applyRes.Data)
	}
}

func TestCompleteAuditJSONRetriesWithHigherMaxTokensOnLengthTruncation(t *testing.T) {
	client := tests.New(t)
	var seenMaxTokens []int
	callNum := 0
	httpclienttest.New(client).Respond(
		"mock.ai/v1/chat/completions",
		httpclienttest.AnswerFunc(func(req *httpclienttest.Request) httpclienttest.Answer {
			callNum++
			if mt, ok := req.Data()["max_tokens"].(float64); ok {
				seenMaxTokens = append(seenMaxTokens, int(mt))
			}
			if callNum == 1 {
				return httpclienttest.JSON(map[string]any{
					"model": "test-reasoner",
					"choices": []map[string]any{{
						"finish_reason": "length",
						"message":       map[string]any{"content": `{"overall_score":60,"summary":"Trunc`},
					}},
					"usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 4096},
				})
			}
			return httpclienttest.JSON(map[string]any{
				"model": "test-reasoner",
				"choices": []map[string]any{{
					"finish_reason": "stop",
					"message":       map[string]any{"content": `{"overall_score":62,"summary":"Concise grounded audit.","strengths":[],"gaps":[],"missing_keywords":[],"bullet_rewrites":[]}`},
				}},
				"usage": map[string]any{"prompt_tokens": 110, "completion_tokens": 320},
			})
		}),
	)

	res, err := ai.CompleteAuditJSON(
		client.Context(),
		services.AIConfig{APIKey: "test-key", BaseURL: "https://mock.ai/v1"},
		models.AIModelConfig{ModelID: "test-reasoner", MaxOutputTokens: 1500},
		"sys",
		"usr",
	)
	if err != nil {
		t.Fatalf("expected retry to succeed, got %v", err)
	}
	if len(seenMaxTokens) != 2 || seenMaxTokens[0] != 4096 || seenMaxTokens[1] != 8192 {
		t.Fatalf("expected max_tokens [4096 8192], got %v", seenMaxTokens)
	}
	if res.Audit.OverallScore != 62 {
		t.Fatalf("expected score 62, got %d", res.Audit.OverallScore)
	}
}

func TestTailoredCVAuditAutoLocksVacancyAndSanitizesKeywords(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "https://openrouter.ai/api/v1",
		"AI_API_KEY":         "test-openrouter-key",
		"AI_TIMEOUT_SECONDS": "15",
	}))
	userID, token := registerBillingTestUser(client, "tailored-audit-lock@example.com")
	if _, err := db.Table("credit_wallets").WhereEq("user_id", userID).Update(client.Context(), db.Values{
		"topup_balance_micro_usd": int64(50_000),
	}); err != nil {
		t.Fatalf("seed wallet: %v", err)
	}

	targetVac := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Senior AI Engineer"
		v.Company = "Astro"
		v.Tags = db.NewJSON([]string{"Python", "Kubernetes"})
		v.IsActive = true
	})
	otherVac := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Staff Infra Engineer"
		v.Company = "OtherCo"
		v.IsActive = true
	})

	tailoredDoc := models.CVDocument{
		UserID:             userID,
		Kind:               models.CVKindTailored,
		Title:              "Senior AI Engineer @ Astro",
		TargetVacancyID:    &targetVac.ID,
		TargetVacancyTitle: &targetVac.Title,
		TargetCompany:      &targetVac.Company,
		Headline:           "Go Backend Engineer",
		Summary:            "Builds production Go services with PostgreSQL.",
		HardSkills:         db.NewJSON([]string{"Go", "PostgreSQL"}),
		Experiences: db.NewJSON([]models.WorkExperience{{
			ID:         "exp-1",
			Company:    "CorePay",
			Role:       "Backend Engineer",
			Period:     "2023-2025",
			Highlights: []string{"Built Go APIs handling 1K req/s."},
		}}),
		Version: 1,
	}
	if err := model.Create(client.Context(), &tailoredDoc); err != nil {
		t.Fatalf("create tailored doc: %v", err)
	}

	// Auditing a tailored CV against a different vacancy must return 422.
	client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{
		"cv_document_id": tailoredDoc.ID,
		"vacancy_id":     otherVac.ID,
	}).AssertStatus(http.StatusUnprocessableEntity)

	rawAuditJSON, _ := json.Marshal(map[string]any{
		"overall_score": 70,
		"summary":       "Good Go foundation with AI gaps.",
		"strengths":     []string{"Go APIs"},
		"gaps":          []string{"No Python"},
		"missing_keywords": []string{
			"5+ years of backend engineering experience",
			"Structured outputs and human-escalation/fallback patterns",
			"Cloud deployment proof (AWS or GCP region/service)",
			"Kubernetes",
			"Python",
		},
		"semantic_checks": map[string]any{
			"specific_summary":         true,
			"outcome_or_craft_clear":   true,
			"skills_evidenced_in_work": true,
			"concise_ats_phrasing":     true,
			"role_fit_alignment":       false,
		},
		"bullet_rewrites": []any{},
	})
	httpclienttest.New(client).Respond(
		"openrouter.ai/api/v1/chat/completions",
		httpclienttest.JSON(map[string]any{
			"model": "openai/gpt-4o-mini",
			"choices": []map[string]any{{
				"message": map[string]any{"role": "assistant", "content": string(rawAuditJSON)},
			}},
			"usage": map[string]any{"prompt_tokens": 300, "completion_tokens": 120},
		}),
	)

	// Auditing with vacancy_id omitted auto-locks to targetVac.ID and strips prose keywords.
	res := client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{
		"cv_document_id": tailoredDoc.ID,
	}).AssertCreated().JSON[struct {
		Data struct {
			Audit struct {
				VacancyID *int64               `json:"vacancy_id"`
				Result    models.CVAuditResult `json:"result"`
			} `json:"audit"`
		} `json:"data"`
	}]()

	if res.Data.Audit.VacancyID == nil || *res.Data.Audit.VacancyID != targetVac.ID {
		t.Fatalf("expected auto-locked vacancy_id=%d, got %v", targetVac.ID, res.Data.Audit.VacancyID)
	}
	kws := res.Data.Audit.Result.MissingKeywords
	if len(kws) != 2 || kws[0] != "Kubernetes" || kws[1] != "Python" {
		t.Fatalf("expected prose keywords stripped leaving [Kubernetes Python], got %#v", kws)
	}
}
