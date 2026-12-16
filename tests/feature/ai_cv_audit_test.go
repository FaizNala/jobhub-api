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
	"app/models"
	"app/tests"
)

func openRouterAuditResponse(modelName, summary string, score int, costUSD float64) httpclienttest.Answer {
	auditJSON, _ := json.Marshal(models.CVAuditResult{
		OverallScore:    score,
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

	// 1. Upstream HTTP 500 -> 502 Bad Gateway + 100% refund
	client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{
		"idempotency_key": "fail-500",
	}).AssertStatus(http.StatusBadGateway)

	// 2. Malformed JSON output -> 502 Bad Gateway + 100% refund
	client.WithToken(token).PostJSON("/api/v1/cv/audit", map[string]any{
		"idempotency_key": "fail-json",
	}).AssertStatus(http.StatusBadGateway)

	aiServer.AssertSentCount(2)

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

	client.WithToken(token).
		PostJSON("/api/v1/cv/audit", map[string]any{
			"idempotency_key": "9router-audit-1",
		}).
		AssertCreated().
		AssertJSONPath("data.audit.model_used", "combo-fast").
		AssertJSONPath("data.audit.result.overall_score", 88)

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
