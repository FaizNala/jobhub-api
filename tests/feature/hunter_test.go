package feature_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/app/billing"
	"app/models"
	"app/tests"
)

func seedFundedUser(t *testing.T, client *laraveltest.Client, email string, microUSD int64) (int64, string, models.CreditWallet) {
	t.Helper()
	userID, token := registerBillingTestUser(client, email)
	wallet, err := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(client.Context())
	if err != nil {
		t.Fatalf("load wallet: %v", err)
	}
	if err := model.Update(client.Context(), &wallet, db.Values{
		"topup_balance_micro_usd": microUSD,
	}); err != nil {
		t.Fatalf("seed wallet: %v", err)
	}
	return userID, token, wallet
}

func openRouterIntentResponse(keywords []string, workplace, category, location string, costUSD float64) httpclienttest.Answer {
	raw, _ := json.Marshal(map[string]any{
		"keywords":       keywords,
		"workplace_type": workplace,
		"category":       category,
		"location":       location,
	})
	return httpclienttest.JSON(map[string]any{
		"model": "openai/gpt-4o-mini",
		"choices": []map[string]any{
			{"message": map[string]any{"content": string(raw)}},
		},
		"usage": map[string]any{
			"prompt_tokens":     180,
			"completion_tokens": 30,
			"cost":              costUSD,
		},
	})
}

func openRouterSSEChunksResponse(chunks []string, costUSD float64) httpclienttest.Answer {
	var body strings.Builder
	for _, text := range chunks {
		line, _ := json.Marshal(map[string]any{
			"model": "openai/gpt-4o-mini",
			"choices": []map[string]any{
				{"delta": map[string]any{"content": text}},
			},
		})
		body.WriteString("data: ")
		body.Write(line)
		body.WriteString("\n\n")
	}

	usageLine, _ := json.Marshal(map[string]any{
		"model":   "openai/gpt-4o-mini",
		"choices": []map[string]any{},
		"usage": map[string]any{
			"prompt_tokens":     320,
			"completion_tokens": 24,
			"cost":              costUSD,
		},
	})
	body.WriteString("data: ")
	body.Write(usageLine)
	body.WriteString("\n\ndata: [DONE]\n\n")

	return httpclienttest.Text(body.String()).WithHeader("Content-Type", "text/event-stream")
}

func TestHunterSessionsCRUDAndOwnershipIsolation(t *testing.T) {
	client := tests.New(t)

	client.GetJSON("/api/v1/hunter/sessions").AssertUnauthorized()

	_, tokenA := registerBillingTestUser(client, "hunter-owner@example.com")
	_, tokenB, _ := seedFundedUser(t, client, "hunter-intruder@example.com", 50_000)

	createRes := client.WithToken(tokenA).
		PostJSON("/api/v1/hunter/sessions", map[string]any{}).
		AssertCreated()
	createdPayload := createRes.JSON[struct {
		Data models.HunterSession `json:"data"`
	}]()
	sessionID := createdPayload.Data.ID
	if createdPayload.Data.Title != "New Hunt" {
		t.Fatalf("expected default title New Hunt, got %q", createdPayload.Data.Title)
	}

	msgsRes := client.WithToken(tokenA).
		GetJSON("/api/v1/hunter/sessions/" + itoa64(sessionID) + "/messages").
		AssertOK()
	msgsPayload := msgsRes.JSON[struct {
		Data []models.HunterMessage `json:"data"`
	}]()
	if len(msgsPayload.Data) != 1 || msgsPayload.Data[0].Role != models.HunterRoleAgent {
		t.Fatalf("expected 1 seeded welcome message, got %+v", msgsPayload.Data)
	}

	// Cross-user IDOR isolation returns 404 across read, clear, delete, and stream.
	client.WithToken(tokenB).GetJSON("/api/v1/hunter/sessions/" + itoa64(sessionID) + "/messages").AssertNotFound()
	client.WithToken(tokenB).Delete("/api/v1/hunter/sessions/" + itoa64(sessionID) + "/messages").AssertNotFound()
	client.WithToken(tokenB).Delete("/api/v1/hunter/sessions/" + itoa64(sessionID)).AssertNotFound()
	client.WithToken(tokenB).PostJSON("/api/v1/hunter/sessions/"+itoa64(sessionID)+"/stream", map[string]any{
		"prompt": "Find Go jobs",
	}).AssertNotFound()

	client.WithToken(tokenA).Delete("/api/v1/hunter/sessions/" + itoa64(sessionID) + "/messages").AssertNoContent()
	client.WithToken(tokenA).Delete("/api/v1/hunter/sessions/" + itoa64(sessionID)).AssertNoContent()
}

func TestHunterPromptAndStreamGuardsWalletKeyAndConcurrency(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL": "https://openrouter.ai/api/v1",
		"AI_API_KEY":  "",
	}))
	aiServer := httpclienttest.New(client)

	// 1. Empty wallet -> 402 Payment Required before any route logic opens stream.
	userEmptyID, tokenEmpty := registerBillingTestUser(client, "hunter-empty@example.com")
	emptySessRes := client.WithToken(tokenEmpty).PostJSON("/api/v1/hunter/sessions", map[string]any{}).AssertCreated()
	emptySessID := emptySessRes.JSON[struct {
		Data models.HunterSession `json:"data"`
	}]().Data.ID

	client.WithToken(tokenEmpty).
		PostJSON("/api/v1/hunter/sessions/"+itoa64(emptySessID)+"/stream", map[string]any{"prompt": "Find remote Go roles"}).
		AssertPaymentRequired()
	client.WithToken(tokenEmpty).
		PostJSON("/api/v1/hunter/prompt", map[string]any{"session_id": emptySessID, "prompt": "Find remote Go roles"}).
		AssertPaymentRequired()
	_ = userEmptyID

	// 2. Funded wallet with missing AI_API_KEY -> 503 Service Unavailable and zero credit holds.
	userNoKeyID, tokenNoKey, _ := seedFundedUser(t, client, "hunter-nokey@example.com", 50_000)
	noKeySessID := client.WithToken(tokenNoKey).PostJSON("/api/v1/hunter/sessions", map[string]any{}).AssertCreated().JSON[struct {
		Data models.HunterSession `json:"data"`
	}]().Data.ID

	client.WithToken(tokenNoKey).
		PostJSON("/api/v1/hunter/sessions/"+itoa64(noKeySessID)+"/stream", map[string]any{"prompt": "Find remote Go roles"}).
		AssertStatus(http.StatusServiceUnavailable)

	holdsCount, err := model.Query[models.CreditHold]().WhereEq("user_id", userNoKeyID).Count(client.Context())
	if err != nil {
		t.Fatalf("count holds: %v", err)
	}
	if holdsCount != 0 {
		t.Fatalf("expected 0 holds when AI_API_KEY missing, got %d", holdsCount)
	}

	// 3. Active hunter_prompt hold -> 409 Conflict without touching upstream.
	if _, err := billing.ReserveCredits(client.Context(), billing.ReserveInput{
		UserID:         userNoKeyID,
		ReferenceType:  "hunter_prompt",
		ReferenceID:    "inflight-stream",
		AmountMicroUSD: 2000,
		TTL:            5 * time.Minute,
	}); err != nil {
		t.Fatalf("seed active hold: %v", err)
	}
	client.WithToken(tokenNoKey).
		PostJSON("/api/v1/hunter/sessions/"+itoa64(noKeySessID)+"/stream", map[string]any{"prompt": "Another prompt"}).
		AssertStatus(http.StatusConflict)
	aiServer.AssertNothingSent()
}

func TestHunterSSEStreamDiscoversDBVacanciesAndSettlesCredits(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "https://openrouter.ai/api/v1",
		"AI_API_KEY":         "test-openrouter-key",
		"AI_TIMEOUT_SECONDS": "15",
	}))

	aiServer := httpclienttest.New(client).Respond(
		"openrouter.ai/api/v1/chat/completions",
		httpclienttest.NewSequence(
			openRouterIntentResponse([]string{"Go"}, models.WorkplaceRemote, "tech", "", 0.0001),
			openRouterSSEChunksResponse([]string{"Found 1 strong ", "Remote Go opening at CorePay."}, 0.0003),
			openRouterIntentResponse([]string{"UX"}, models.WorkplaceHybrid, "design", "", 0.0001),
			openRouterSSEChunksResponse([]string{"Found 1 Hybrid design lead role."}, 0.0002),
		),
	)

	goVacancy := models.Vacancy{
		Title:          "Staff Go Backend Engineer",
		Company:        "CorePay",
		CompanyInitial: "C",
		Location:       "Remote",
		WorkplaceType:  models.WorkplaceRemote,
		EmploymentType: models.EmploymentFullTime,
		Salary:         "$185k",
		Category:       "tech",
		Tags:           db.NewJSON([]string{"Go", "PostgreSQL"}),
		CardVariant:    "dark",
		Requirements:   db.NewJSON([]string{"Go", "Distributed Systems"}),
		SourceProvider: "manual",
		IsActive:       true,
	}
	uxVacancy := models.Vacancy{
		Title:          "Lead UX Designer",
		Company:        "StudioNine",
		CompanyInitial: "S",
		Location:       "Jakarta",
		WorkplaceType:  models.WorkplaceHybrid,
		EmploymentType: models.EmploymentFullTime,
		Salary:         "$130k",
		Category:       "design",
		Tags:           db.NewJSON([]string{"Figma", "Design Systems"}),
		CardVariant:    "default",
		Requirements:   db.NewJSON([]string{"Figma"}),
		SourceProvider: "manual",
		IsActive:       true,
	}
	if err := model.Create(client.Context(), &goVacancy); err != nil {
		t.Fatalf("create go vacancy: %v", err)
	}
	if err := model.Create(client.Context(), &uxVacancy); err != nil {
		t.Fatalf("create ux vacancy: %v", err)
	}

	userID, token, wallet := seedFundedUser(t, client, "hunter-stream@example.com", 50_000)

	session := client.WithToken(token).
		PostJSON("/api/v1/hunter/sessions", map[string]any{}).
		AssertCreated().
		JSON[struct {
		Data models.HunterSession `json:"data"`
	}]().Data

	// 1. SSE live stream endpoint
	streamRes := client.WithToken(token).
		PostJSON("/api/v1/hunter/sessions/"+itoa64(session.ID)+"/stream", map[string]any{
			"prompt":          "Find Remote Go roles",
			"idempotency_key": "sse-hunt-1",
		}).
		AssertOK().
		AssertSee("event: step").
		AssertSee("event: jobs").
		AssertSee("Staff Go Backend Engineer").
		AssertSee("event: delta").
		AssertSee("Found 1 strong ").
		AssertSee("event: done")

	streamRes.AssertDontSee("Lead UX Designer")

	reloadedWallet, err := model.Find[models.CreditWallet](client.Context(), wallet.ID)
	if err != nil {
		t.Fatalf("reload wallet: %v", err)
	}
	// Total upstream = $0.0001 + $0.0003 = $0.0004 (400 microUSD) * 1.25 markup = 500 microUSD.
	if reloadedWallet.TopupBalanceMicroUSD != 49_500 || reloadedWallet.ReservedMicroUSD != 0 {
		t.Fatalf("unexpected wallet after SSE settle: %+v", reloadedWallet)
	}

	// Verify persisted session auto-title + messages count (welcome + user + agent = 3).
	updatedSession, err := model.Find[models.HunterSession](client.Context(), session.ID)
	if err != nil {
		t.Fatalf("reload session: %v", err)
	}
	if updatedSession.Title != "Find Remote Go roles" || updatedSession.JobsFoundCount != 1 {
		t.Fatalf("unexpected session metadata after hunt: %+v", updatedSession)
	}

	msgs, err := model.Query[models.HunterMessage]().WhereEq("session_id", session.ID).Get(client.Context())
	if err != nil || len(msgs) != 3 {
		t.Fatalf("expected 3 messages after hunt, got %d (err=%v)", len(msgs), err)
	}

	// 2. JSON fallback endpoint + idempotent replay
	syncRes := client.WithToken(token).
		PostJSON("/api/v1/hunter/prompt", map[string]any{
			"session_id":      session.ID,
			"prompt":          "Look for Hybrid UX roles",
			"idempotency_key": "sync-hunt-1",
		}).AssertCreated()

	syncRes.AssertJSONPath("data.message.role", models.HunterRoleAgent)

	client.WithToken(token).
		PostJSON("/api/v1/hunter/prompt", map[string]any{
			"session_id":      session.ID,
			"prompt":          "Look for Hybrid UX roles",
			"idempotency_key": "sync-hunt-1",
		}).AssertOK()

	aiServer.AssertSentCount(4)
	_ = userID
}

func TestHunterUpstreamFailureRefundsHoldCompletely(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "https://openrouter.ai/api/v1",
		"AI_API_KEY":         "test-openrouter-key",
		"AI_TIMEOUT_SECONDS": "15",
	}))
	aiServer := httpclienttest.New(client).Respond(
		"openrouter.ai/api/v1/chat/completions",
		httpclienttest.NewSequence(
			httpclienttest.Status(500),
			httpclienttest.Status(502),
		),
	)

	_, token, wallet := seedFundedUser(t, client, "hunter-refund@example.com", 50_000)
	sessionID := client.WithToken(token).
		PostJSON("/api/v1/hunter/sessions", map[string]any{}).
		AssertCreated().
		JSON[struct {
		Data models.HunterSession `json:"data"`
	}]().Data.ID

	client.WithToken(token).
		PostJSON("/api/v1/hunter/prompt", map[string]any{
			"session_id": sessionID,
			"prompt":     "Find Staff Engineer jobs",
		}).AssertStatus(http.StatusBadGateway)

	client.WithToken(token).
		PostJSON("/api/v1/hunter/sessions/"+itoa64(sessionID)+"/stream", map[string]any{
			"prompt": "Find Staff Engineer jobs",
		}).AssertOK().AssertSee("event: error")

	aiServer.AssertSentCount(2)

	reloaded, err := model.Find[models.CreditWallet](client.Context(), wallet.ID)
	if err != nil {
		t.Fatalf("reload wallet: %v", err)
	}
	if reloaded.TopupBalanceMicroUSD != 50_000 || reloaded.ReservedMicroUSD != 0 {
		t.Fatalf("expected 100%% refunded wallet (50000 avail, 0 reserved), got %+v", reloaded)
	}
}

func TestHunterPDFUploadUpdatesCVProfileAndSearchesVacancies(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "https://openrouter.ai/api/v1",
		"AI_API_KEY":         "test-openrouter-key",
		"AI_TIMEOUT_SECONDS": "15",
	}))

	aiServer := httpclienttest.New(client).Respond(
		"openrouter.ai/api/v1/chat/completions",
		httpclienttest.NewSequence(
			httpclienttest.JSON(map[string]any{
				"model": "deepseek/deepseek-v3.2",
				"choices": []map[string]any{
					{
						"message": map[string]any{
							"content": "",
							"tool_calls": []map[string]any{
								{
									"id":   "call_cv_1",
									"type": "function",
									"function": map[string]any{
										"name":      "update_cv_profile",
										"arguments": `{"mode":"merge","full_name":"Raka Pratama","headline":"Senior Go Engineer","summary":"Built scalable payment rails.","location":"Jakarta, Indonesia","hard_skills":["Go","PostgreSQL"],"soft_skills":["Mentoring"],"experiences":[{"company":"KirimPay","role":"Senior Go Engineer","period":"2023 - Present","highlights":["Reduced p95 latency by 35%"]}]}`,
									},
								},
								{
									"id":   "call_search_1",
									"type": "function",
									"function": map[string]any{
										"name":      "search_vacancies",
										"arguments": `{"keywords":["Go"],"workplace_type":"Remote","category":"tech","location":"Indonesia"}`,
									},
								},
							},
						},
					},
				},
				"usage": map[string]any{
					"prompt_tokens":     620,
					"completion_tokens": 180,
					"cost":              0.0006,
				},
			}),
			openRouterSSEChunksResponse([]string{"Updated your CV Studio profile and found 1 matching Go role at NusantaraPay."}, 0.0002),
		),
	)

	vacancy := models.Vacancy{
		Title:          "Senior Go Engineer",
		Company:        "NusantaraPay",
		CompanyInitial: "N",
		Location:       "Jakarta, Indonesia",
		WorkplaceType:  models.WorkplaceRemote,
		EmploymentType: models.EmploymentFullTime,
		Salary:         "Rp 28jt - 40jt",
		Category:       "tech",
		Tags:           db.NewJSON([]string{"Go", "PostgreSQL"}),
		CardVariant:    "dark",
		Requirements:   db.NewJSON([]string{"Go"}),
		SourceProvider: "manual",
		IsActive:       true,
	}
	if err := model.Create(client.Context(), &vacancy); err != nil {
		t.Fatalf("create vacancy: %v", err)
	}

	userID, token, wallet := seedFundedUser(t, client, "hunter-pdf@example.com", 50_000)

	// Seed existing preferences & prior experience that merge mode must preserve.
	client.WithToken(token).PutJSON("/api/v1/cv/profile", map[string]any{
		"preferences": map[string]any{
			"target_roles":     []string{"Staff Go Engineer"},
			"min_compensation": "Rp 30jt+ / mo",
			"salary_currency":  "IDR",
			"work_models":      []string{"Remote"},
			"target_locations": []string{"Indonesia"},
		},
		"experiences": []map[string]any{
			{
				"id":         "existing-exp-1",
				"company":    "PrevCorp",
				"role":       "Software Engineer",
				"period":     "2020 - 2023",
				"highlights": []string{"Built REST APIs"},
			},
		},
	}).AssertOK()

	session := client.WithToken(token).
		PostJSON("/api/v1/hunter/sessions", map[string]any{}).
		AssertCreated().
		JSON[struct {
		Data models.HunterSession `json:"data"`
	}]().Data

	// Reject non-PDF attachment cleanly.
	client.WithToken(token).Upload(
		"/api/v1/hunter/sessions/"+itoa64(session.ID)+"/stream",
		url.Values{"prompt": {"Import this CV"}},
		webtest.File{
			Field:   "file",
			Name:    "avatar.png",
			Content: webtest.FakeImage("file", "avatar.png", 32, 32).Content,
		},
	).AssertInvalid("file")

	validPDF := []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n")
	client.WithToken(token).Upload(
		"/api/v1/hunter/sessions/"+itoa64(session.ID)+"/stream",
		url.Values{
			"prompt":          {"Simpan CV ini ke CV Studio dan carikan loker Go"},
			"idempotency_key": {"pdf-hunt-1"},
		},
		webtest.File{
			Field:   "file",
			Name:    "raka-cv.pdf",
			Content: validPDF,
		},
	).AssertOK().
		AssertSee("cv_updated").
		AssertSee("+1 Experiences").
		AssertSee("event: jobs").
		AssertSee("NusantaraPay").
		AssertSee("event: done")

	aiServer.AssertSentCount(2)
	aiServer.AssertSent(func(req *httpclienttest.Request) bool {
		body := string(req.Body)
		return strings.Contains(body, `"file-parser"`) &&
			strings.Contains(body, `"pdf-text"`) &&
			strings.Contains(body, "data:application/pdf;base64,")
	})

	profile, pErr := model.Query[models.CandidateProfile]().WhereEq("user_id", userID).First(client.Context())
	if pErr != nil {
		t.Fatalf("reload candidate profile: %v", pErr)
	}
	primaryCV, cErr := model.Query[models.CVDocument]().WhereEq("user_id", userID).WhereEq("is_primary", true).First(client.Context())
	if cErr != nil {
		t.Fatalf("reload primary cv document: %v", cErr)
	}
	if primaryCV.Headline != "Senior Go Engineer" || len(primaryCV.Experiences.V) != 2 {
		t.Fatalf("expected merged headline and 2 experiences, got headline=%q exps=%d", primaryCV.Headline, len(primaryCV.Experiences.V))
	}
	if profile.Preferences == nil || profile.Preferences.V.SalaryCurrency != "IDR" {
		t.Fatalf("expected existing job preferences preserved, got %+v", profile.Preferences)
	}

	reloadedWallet, wErr := model.Find[models.CreditWallet](client.Context(), wallet.ID)
	if wErr != nil || reloadedWallet.TopupBalanceMicroUSD >= 50_000 || reloadedWallet.ReservedMicroUSD != 0 {
		t.Fatalf("expected settled credits with 0 reserved balance, got %+v (err=%v)", reloadedWallet, wErr)
	}
}

func TestHunterEcosystemMultiStepTrackerUpdatePreferencesAndIDORGuard(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "https://openrouter.ai/api/v1",
		"AI_API_KEY":         "test-openrouter-key",
		"AI_TIMEOUT_SECONDS": "15",
	}))

	vacancy := models.Vacancy{
		Title:          "Backend Go Engineer",
		Company:        "Xendit",
		CompanyInitial: "X",
		Location:       "Jakarta, Indonesia",
		WorkplaceType:  models.WorkplaceHybrid,
		EmploymentType: models.EmploymentFullTime,
		Salary:         "Rp 25jt - 35jt",
		Category:       "tech",
		Tags:           db.NewJSON([]string{"Go", "PostgreSQL"}),
		CardVariant:    "dark",
		Requirements:   db.NewJSON([]string{"Go", "PostgreSQL"}),
		SourceProvider: "manual",
		IsActive:       true,
	}
	if err := model.Create(client.Context(), &vacancy); err != nil {
		t.Fatalf("create vacancy: %v", err)
	}

	userID, token, wallet := seedFundedUser(t, client, "hunter-eco@example.com", 60_000)
	otherID, otherToken := registerBillingTestUser(client, "hunter-victim@example.com")

	// Track vacancy for both users; victim's ID must stay isolated from userID.
	ownerPipe := client.WithToken(token).PostJSON("/api/v1/pipeline", map[string]any{
		"vacancy_id": vacancy.ID,
		"stage":      models.StageApplied,
	}).AssertCreated().JSON[struct {
		Data models.PipelineItem `json:"data"`
	}]().Data

	victimPipe := client.WithToken(otherToken).PostJSON("/api/v1/pipeline", map[string]any{
		"vacancy_id": vacancy.ID,
		"stage":      models.StageShortlisted,
	}).AssertCreated().JSON[struct {
		Data models.PipelineItem `json:"data"`
	}]().Data
	_ = otherID

	aiServer := httpclienttest.New(client).Respond(
		"openrouter.ai/api/v1/chat/completions",
		httpclienttest.NewSequence(
			// Turn 1: Read tracker & full CV profile.
			httpclienttest.JSON(map[string]any{
				"model": "deepseek/deepseek-v3.2",
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": "",
						"tool_calls": []map[string]any{
							{
								"id":   "call_read_tracker",
								"type": "function",
								"function": map[string]any{
									"name":      "list_tracked_jobs",
									"arguments": `{"query":"Xendit"}`,
								},
							},
							{
								"id":   "call_read_cv",
								"type": "function",
								"function": map[string]any{
									"name":      "get_cv_profile",
									"arguments": `{}`,
								},
							},
						},
					},
				}},
				"usage": map[string]any{"prompt_tokens": 300, "completion_tokens": 50, "cost": 0.0002},
			}),
			// Turn 2: Mutate owned tracker item, attempt IDOR on victim's item, and update preferences.
			httpclienttest.JSON(map[string]any{
				"model": "deepseek/deepseek-v3.2",
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": "",
						"tool_calls": []map[string]any{
							{
								"id":   "call_upd_owner",
								"type": "function",
								"function": map[string]any{
									"name": "update_tracker_item",
									"arguments": strings.ReplaceAll(
										`{"pipeline_item_id":__OWNER_ID__,"stage":"interviewing","note":"Interview scheduled Thu 10:00","email_draft":{"to":"talent@xendit.co","subject":"Confirming Interview - Backend Go Engineer","body":"Hi Xendit team, looking forward to Thursday at 10:00."}}`,
										"__OWNER_ID__",
										itoa64(ownerPipe.ID),
									),
								},
							},
							{
								"id":   "call_upd_victim",
								"type": "function",
								"function": map[string]any{
									"name":      "update_tracker_item",
									"arguments": `{"pipeline_item_id":` + itoa64(victimPipe.ID) + `,"stage":"rejected"}`,
								},
							},
							{
								"id":   "call_upd_prefs",
								"type": "function",
								"function": map[string]any{
									"name":      "update_cv_profile",
									"arguments": `{"mode":"merge","preferences":{"target_roles":["Backend Go Engineer"],"work_models":["Remote","Hybrid"],"min_compensation":"Rp 28jt / mo"}}`,
								},
							},
						},
					},
				}},
				"usage": map[string]any{"prompt_tokens": 450, "completion_tokens": 90, "cost": 0.0003},
			}),
			// Turn 3: Stream synthesis.
			openRouterSSEChunksResponse([]string{"Moved Xendit to Interviewing, saved your email draft, and updated your compensation preference."}, 0.0002),
		),
	)

	session := client.WithToken(token).
		PostJSON("/api/v1/hunter/sessions", map[string]any{}).
		AssertCreated().
		JSON[struct {
		Data models.HunterSession `json:"data"`
	}]().Data

	// Pass victimPipe.ID as pipeline_item_id; must NOT inject victim's context.
	client.WithToken(token).PostJSON("/api/v1/hunter/sessions/"+itoa64(session.ID)+"/stream", map[string]any{
		"prompt":           "Update Xendit ke Interviewing, buatkan draft email konfirmasi, dan set target gaji ke 28jt",
		"idempotency_key":  "eco-loop-1",
		"pipeline_item_id": victimPipe.ID,
	}).AssertOK().
		AssertSee("pipeline_updated").
		AssertSee("talent@xendit.co").
		AssertSee(`"mutated":["cv","pipeline"]`).
		AssertSee("event: done")

	aiServer.AssertSentCount(3)
	aiServer.AssertSent(func(req *httpclienttest.Request) bool {
		// Victim's pipeline item context must never be injected into request body.
		return !strings.Contains(string(req.Body), "pipeline_item_id: "+itoa64(victimPipe.ID))
	})

	updatedOwner, err := model.Find[models.PipelineItem](client.Context(), ownerPipe.ID)
	if err != nil || updatedOwner.Stage != models.StageInterviewing || updatedOwner.EmailDraft == nil || updatedOwner.EmailDraft.V.To != "talent@xendit.co" {
		t.Fatalf("expected owner pipeline stage and email draft updated, got %+v (err=%v)", updatedOwner, err)
	}
	untouchedVictim, err := model.Find[models.PipelineItem](client.Context(), victimPipe.ID)
	if err != nil || untouchedVictim.Stage != models.StageShortlisted {
		t.Fatalf("expected victim pipeline item untouched, got %+v (err=%v)", untouchedVictim, err)
	}

	profile, err := model.Query[models.CandidateProfile]().WhereEq("user_id", userID).First(client.Context())
	if err != nil || profile.Preferences == nil || profile.Preferences.V.MinCompensation != "Rp 28jt / mo" {
		t.Fatalf("expected candidate preferences updated, got %+v (err=%v)", profile.Preferences, err)
	}

	reloadedWallet, wErr := model.Find[models.CreditWallet](client.Context(), wallet.ID)
	if wErr != nil || reloadedWallet.TopupBalanceMicroUSD >= 60_000 || reloadedWallet.ReservedMicroUSD != 0 {
		t.Fatalf("expected settled credits across multi-turn loop, got %+v (err=%v)", reloadedWallet, wErr)
	}
}

func TestHunterUsesEnvAIModelForNonOpenRouterGateway(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "http://localhost:20128/v1",
		"AI_API_KEY":         "9router-test-key",
		"AI_MODEL":           "9r-hunter-combo",
		"AI_TIMEOUT_SECONDS": "15",
	}))

	aiServer := httpclienttest.New(client).Respond(
		"localhost:20128/v1/chat/completions",
		httpclienttest.JSON(map[string]any{
			"model": "9r-hunter-combo",
			"choices": []map[string]any{{
				"message": map[string]any{
					"content": "Halo! Kirim posisi atau nama perusahaan yang ingin kamu cari atau update.",
				},
			}},
			"usage": map[string]any{"prompt_tokens": 120, "completion_tokens": 20},
		}),
	)

	_, token, _ := seedFundedUser(t, client, "hunter-9router@example.com", 40_000)
	session := client.WithToken(token).
		PostJSON("/api/v1/hunter/sessions", map[string]any{}).
		AssertCreated().
		JSON[struct {
		Data models.HunterSession `json:"data"`
	}]().Data

	client.WithToken(token).PostJSON("/api/v1/hunter/sessions/"+itoa64(session.ID)+"/stream", map[string]any{
		"prompt":          "Halo Hunter",
		"idempotency_key": "9r-direct-1",
	}).AssertOK().
		AssertSee("Halo! Kirim posisi").
		AssertSee("9r-hunter-combo").
		AssertSee("event: done")

	aiServer.AssertSentCount(1)
	aiServer.AssertSent(func(req *httpclienttest.Request) bool {
		body := string(req.Body)
		return strings.Contains(body, `"model":"9r-hunter-combo"`) &&
			!strings.Contains(body, `"models":[`) &&
			!strings.Contains(body, `"stream_options"`) &&
			!strings.Contains(body, `"file-parser"`)
	})
}

func buildFeatureTestPDF(contentStream string) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, 0, 5)
	writeObj := func(num int, body string) {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", num, body)
	}
	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	writeObj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>")
	writeObj(4, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	writeObj(5, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(contentStream), contentStream))
	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xrefOffset)
	return buf.Bytes()
}

func TestHunter9RouterRealPDFChainedSearchAddRemoveTracker(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "http://localhost:20128/v1",
		"AI_API_KEY":         "9router-test-key",
		"AI_MODEL":           "9r-hunter-combo",
		"AI_TIMEOUT_SECONDS": "15",
	}))

	// Keyword "Golang" lives only in Tags/Requirements (not Title/Company).
	vac := models.Vacancy{
		Title:          "Backend Systems Architect",
		Company:        "FinScale",
		CompanyInitial: "F",
		Location:       "Jakarta, Indonesia",
		WorkplaceType:  models.WorkplaceRemote,
		EmploymentType: models.EmploymentFullTime,
		Salary:         "Rp 35jt",
		Category:       "tech",
		Tags:           db.NewJSON([]string{"Golang", "PostgreSQL"}),
		CardVariant:    "dark",
		Requirements:   db.NewJSON([]string{"Golang", "Microservices"}),
		SourceProvider: "manual",
		IsActive:       true,
	}
	if err := model.Create(client.Context(), &vac); err != nil {
		t.Fatalf("create vacancy: %v", err)
	}

	aiServer := httpclienttest.New(client).Respond(
		"localhost:20128/v1/chat/completions",
		httpclienttest.NewSequence(
			// Turn 1: Extract PDF + search_vacancies (non-read tools!). Loop must NOT break.
			httpclienttest.JSON(map[string]any{
				"model": "9r-hunter-combo",
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": "",
						"tool_calls": []map[string]any{
							{
								"id":   "call_cv_9r",
								"type": "function",
								"function": map[string]any{
									"name":      "update_cv_profile",
									"arguments": `{"mode":"merge","location":"Jakarta, Indonesia","hard_skills":["Golang","PostgreSQL"]}`,
								},
							},
							{
								"id":   "call_search_9r",
								"type": "function",
								"function": map[string]any{
									"name":      "search_vacancies",
									"arguments": `{"keywords":["golang"]}`,
								},
							},
						},
					},
				}},
				"usage": map[string]any{"prompt_tokens": 350, "completion_tokens": 70},
			}),
			// Turn 2: Chain add_to_tracker using vacancy_id discovered in Turn 1!
			httpclienttest.JSON(map[string]any{
				"model": "9r-hunter-combo",
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": "",
						"tool_calls": []map[string]any{
							{
								"id":   "call_track_9r",
								"type": "function",
								"function": map[string]any{
									"name":      "add_to_tracker",
									"arguments": fmt.Sprintf(`{"vacancy_id":%d,"stage":"shortlisted","note":"Matched Golang profile"}`, vac.ID),
								},
							},
						},
					},
				}},
				"usage": map[string]any{"prompt_tokens": 420, "completion_tokens": 30},
			}),
			// Turn 3: Stream final natural response.
			openRouterSSEChunksResponse([]string{"CV sudah diperbarui dan Backend Systems Architect di FinScale sudah masuk Tracker."}, 0),
		),
	)

	userID, token, _ := seedFundedUser(t, client, "hunter-chain@example.com", 50_000)
	session := client.WithToken(token).
		PostJSON("/api/v1/hunter/sessions", map[string]any{}).
		AssertCreated().
		JSON[struct {
		Data models.HunterSession `json:"data"`
	}]().Data

	pdfBytes := buildFeatureTestPDF("BT /F1 12 Tf 72 720 Td (Faiz Nala Golang Architect Jakarta) Tj ET")
	client.WithToken(token).Upload(
		"/api/v1/hunter/sessions/"+itoa64(session.ID)+"/stream",
		url.Values{
			"prompt":          {"Baca CV PDF ini, cari loker Golang, lalu masukkan ke tracker"},
			"idempotency_key": {"9r-chain-pdf-1"},
		},
		webtest.File{
			Field:   "file",
			Name:    "faiz-golang.pdf",
			Content: pdfBytes,
		},
	).AssertOK().
		AssertSee("cv_updated").
		AssertSee("Updated Location").
		AssertSee("event: jobs").
		AssertSee("Backend Systems Architect").
		AssertSee("pipeline_updated").
		AssertSee("event: done")

	aiServer.AssertSentCount(3)
	aiServer.AssertSent(func(req *httpclienttest.Request) bool {
		body := string(req.Body)
		return strings.Contains(body, "<attached_pdf") &&
			strings.Contains(body, "Faiz Nala Golang Architect Jakarta")
	})

	profile, err := model.Query[models.CandidateProfile]().WhereEq("user_id", userID).First(client.Context())
	if err != nil || profile.Location != "Jakarta, Indonesia" {
		t.Fatalf("expected profile location updated to Jakarta, got %+v (err=%v)", profile, err)
	}

	pipeItem, err := model.Query[models.PipelineItem]().
		WhereEq("user_id", userID).
		WhereEq("vacancy_id", vac.ID).
		First(client.Context())
	if err != nil || pipeItem.Stage != models.StageShortlisted || pipeItem.ATSScore == nil || *pipeItem.ATSScore == 0 {
		t.Fatalf("expected pipeline item chained and scored via Hunter, got %+v (err=%v)", pipeItem, err)
	}
}

func TestHunterRecoversPrematureNarrationAndInjectsFocusedTrackedRoleContext(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "http://localhost:20128/v1",
		"AI_API_KEY":         "9router-test-key",
		"AI_MODEL":           "kr/claude-haiku-4.5-agentic",
		"AI_TIMEOUT_SECONDS": "15",
	}))

	userID, token, _ := seedFundedUser(t, client, "hunter-recovery@example.com", 50_000)

	desc := "Lead fintech payment APIs and Go microservices."
	vac := models.Vacancy{
		Title:          "Backend Payment Lead",
		Company:        "KirimPay",
		CompanyInitial: "K",
		Location:       "Jakarta, Indonesia",
		WorkplaceType:  models.WorkplaceHybrid,
		EmploymentType: models.EmploymentFullTime,
		Salary:         "Rp 30jt",
		Category:       "tech",
		Tags:           db.NewJSON([]string{"Golang", "Fintech"}),
		CardVariant:    "dark",
		Requirements:   db.NewJSON([]string{"Golang", "PostgreSQL", "Payments"}),
		Description:    &desc,
		SourceProvider: "manual",
		IsActive:       true,
	}
	if err := model.Create(client.Context(), &vac); err != nil {
		t.Fatalf("create vacancy: %v", err)
	}

	// Track the job first so pipeline_item_id resolves during Ask AI handoff.
	pipeResp := client.WithToken(token).
		PostJSON("/api/v1/pipeline", map[string]any{
			"vacancy_id": vac.ID,
			"stage":      models.StageShortlisted,
		}).
		AssertCreated().
		JSON[struct {
		Data models.PipelineItem `json:"data"`
	}]().Data

	// Simulate narrate-and-stop on turn 1, automatic recovery tool call on turn 2, and final prose on turn 3.
	aiServer := httpclienttest.New(client).Respond(
		"localhost:20128/v1/chat/completions",
		httpclienttest.NewSequence(
			httpclienttest.JSON(map[string]any{
				"model": "kr/claude-haiku-4.5-agentic",
				"choices": []map[string]any{{
					"finish_reason": "stop",
					"message": map[string]any{
						"content": "Baik, saya akan memperbarui CV Anda. Mari saya ambil profil lengkapmu terlebih dahulu untuk melihat semua detail.",
					},
				}},
				"usage": map[string]any{"prompt_tokens": 300, "completion_tokens": 25},
			}),
			httpclienttest.JSON(map[string]any{
				"model": "kr/claude-haiku-4.5-agentic",
				"choices": []map[string]any{{
					"finish_reason": "tool_calls",
					"message": map[string]any{
						"content": "",
						"tool_calls": []map[string]any{
							{
								"id":   "call_cv_translate",
								"type": "function",
								"function": map[string]any{
									"name":      "update_cv_profile",
									"arguments": `{"mode":"merge","headline":"Senior Go Backend Engineer"}`,
								},
							},
						},
					},
				}},
				"usage": map[string]any{"prompt_tokens": 380, "completion_tokens": 40},
			}),
			openRouterSSEChunksResponse([]string{"CV Anda sudah diperbarui ke bahasa Inggris profesional dan siap untuk Backend Payment Lead @ KirimPay."}, 0),
		),
	)

	session := client.WithToken(token).
		PostJSON("/api/v1/hunter/sessions", map[string]any{}).
		AssertCreated().
		JSON[struct {
		Data models.HunterSession `json:"data"`
	}]().Data

	client.WithToken(token).
		PostJSON("/api/v1/hunter/sessions/"+itoa64(session.ID)+"/stream", map[string]any{
			"prompt":           "Update CV saya ke bahasa Inggris untuk role ini",
			"pipeline_item_id": pipeResp.ID,
			"idempotency_key":  "recover-narrate-1",
		}).
		AssertOK().
		AssertSee("cv_updated").
		AssertSee("Senior Go Backend Engineer").
		AssertSee("event: done")

	aiServer.AssertSentCount(3)
	aiServer.AssertSent(func(req *httpclienttest.Request) bool {
		return strings.Contains(string(req.Body), `"tool_choice":"required"`)
	})
	aiServer.AssertSent(func(req *httpclienttest.Request) bool {
		body := string(req.Body)
		return strings.Contains(body, `pipeline_item_id: `) &&
			strings.Contains(body, "Backend Payment Lead") &&
			strings.Contains(body, "KirimPay") &&
			strings.Contains(body, "<tracked_jobs>")
	})

	primaryCV, err := model.Query[models.CVDocument]().WhereEq("user_id", userID).WhereEq("is_primary", true).First(client.Context())
	if err != nil || primaryCV.Headline != "Senior Go Backend Engineer" {
		t.Fatalf("expected CV updated after narration recovery, got %+v (err=%v)", primaryCV, err)
	}

	msgs, err := model.Query[models.HunterMessage]().
		WhereEq("session_id", session.ID).
		WhereEq("role", models.HunterRoleUser).
		Get(client.Context())
	if err != nil || len(msgs) != 1 || msgs[0].Content != "Update CV saya ke bahasa Inggris untuk role ini" {
		t.Fatalf("expected clean user message content without bracket prefix, got %+v (err=%v)", msgs, err)
	}
	if msgs[0].ContextMeta == nil || msgs[0].ContextMeta.V.Focus == nil || msgs[0].ContextMeta.V.Focus.PipelineItemID != pipeResp.ID {
		t.Fatalf("expected structured focus persisted in ContextMeta, got %+v", msgs[0].ContextMeta)
	}

	reloadedSession, err := model.Find[models.HunterSession](client.Context(), session.ID)
	if err != nil || reloadedSession.FocusContext == nil || reloadedSession.FocusContext.V.PipelineItemID != pipeResp.ID {
		t.Fatalf("expected session focus_context persisted in DB, got %+v (err=%v)", reloadedSession.FocusContext, err)
	}
}

func TestHunterSessionFocusPersistenceInheritancePatchAndIDOR(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "http://localhost:20128/v1",
		"AI_API_KEY":         "9router-test-key",
		"AI_MODEL":           "9r-hunter-combo",
		"AI_TIMEOUT_SECONDS": "15",
	}))

	_, tokenOwner, _ := seedFundedUser(t, client, "focus-owner@example.com", 50_000)
	_, tokenOther, _ := seedFundedUser(t, client, "focus-other@example.com", 50_000)

	vac := models.Vacancy{
		Title:          "Staff Backend Engineer",
		Company:        "PayGrid",
		CompanyInitial: "P",
		Location:       "Jakarta",
		WorkplaceType:  models.WorkplaceHybrid,
		EmploymentType: models.EmploymentFullTime,
		Salary:         "Rp 40jt",
		Category:       "tech",
		CardVariant:    "dark",
		SourceProvider: "manual",
		IsActive:       true,
	}
	if err := model.Create(client.Context(), &vac); err != nil {
		t.Fatalf("create vacancy: %v", err)
	}

	otherPipe := client.WithToken(tokenOther).
		PostJSON("/api/v1/pipeline", map[string]any{"vacancy_id": vac.ID, "stage": models.StageShortlisted}).
		AssertCreated().
		JSON[struct {
		Data models.PipelineItem `json:"data"`
	}]().Data

	// Creating session with another user's pipeline_item_id must silently strip unowned focus_context (IDOR safe).
	idorSess := client.WithToken(tokenOwner).
		PostJSON("/api/v1/hunter/sessions", map[string]any{
			"title": "IDOR Probe",
			"focus_context": map[string]any{
				"kind":             "pipeline",
				"pipeline_item_id": otherPipe.ID,
				"label":            "Forged Label",
			},
		}).
		AssertCreated().
		JSON[struct {
		Data models.HunterSession `json:"data"`
	}]().Data
	if idorSess.FocusContext != nil {
		t.Fatalf("expected unowned pipeline_item_id stripped from session focus_context, got %+v", idorSess.FocusContext)
	}

	ownerPipe := client.WithToken(tokenOwner).
		PostJSON("/api/v1/pipeline", map[string]any{"vacancy_id": vac.ID, "stage": models.StageInterviewing}).
		AssertCreated().
		JSON[struct {
		Data models.PipelineItem `json:"data"`
	}]().Data

	// Create session directly focused on owner's tracked item (simulating Tracker Ask AI launch).
	sess := client.WithToken(tokenOwner).
		PostJSON("/api/v1/hunter/sessions", map[string]any{
			"focus_context": map[string]any{
				"kind":             "pipeline",
				"pipeline_item_id": ownerPipe.ID,
			},
		}).
		AssertCreated().
		JSON[struct {
		Data models.HunterSession `json:"data"`
	}]().Data
	if sess.FocusContext == nil || sess.FocusContext.V.PipelineItemID != ownerPipe.ID || sess.FocusContext.V.Label != "Staff Backend Engineer @ PayGrid" {
		t.Fatalf("expected canonical session focus_context saved on create, got %+v", sess.FocusContext)
	}

	aiServer := httpclienttest.New(client).Respond(
		"localhost:20128/v1/chat/completions",
		openRouterSSEChunksResponse([]string{"Berdasarkan interview di PayGrid, persiapkan arsitektur Go high-throughput."}, 0),
	)

	// Send prompt WITHOUT pipeline_item_id/vacancy_id in request body; backend must inherit from session.focus_context!
	client.WithToken(tokenOwner).
		PostJSON("/api/v1/hunter/sessions/"+itoa64(sess.ID)+"/stream", map[string]any{
			"prompt":          "Apa fokus utama interview role ini?",
			"idempotency_key": "inherit-focus-1",
		}).
		AssertOK().
		AssertSee("PayGrid")

	aiServer.AssertSent(func(req *httpclienttest.Request) bool {
		body := string(req.Body)
		return strings.Contains(body, `pipeline_item_id: `+itoa64(ownerPipe.ID)) &&
			strings.Contains(body, "Staff Backend Engineer")
	})

	// Clear focus_context via PATCH /api/v1/hunter/sessions/{session} and verify DB persistence.
	cleared := client.WithToken(tokenOwner).
		PatchJSON("/api/v1/hunter/sessions/"+itoa64(sess.ID), map[string]any{
			"clear_focus": true,
		}).
		AssertOK().
		JSON[struct {
		Data models.HunterSession `json:"data"`
	}]().Data
	if cleared.FocusContext != nil {
		t.Fatalf("expected PATCH clear_focus to clear focus_context, got %+v", cleared.FocusContext)
	}
	reloadedCleared, err := model.Find[models.HunterSession](client.Context(), sess.ID)
	if err != nil || reloadedCleared.FocusContext != nil {
		t.Fatalf("expected cleared focus_context persisted in DB, got %+v (err=%v)", reloadedCleared.FocusContext, err)
	}

	// Re-attach focus_context via PATCH and verify DB persistence.
	reattached := client.WithToken(tokenOwner).
		PatchJSON("/api/v1/hunter/sessions/"+itoa64(sess.ID), map[string]any{
			"focus_context": map[string]any{
				"kind":             "pipeline",
				"pipeline_item_id": ownerPipe.ID,
			},
		}).
		AssertOK().
		JSON[struct {
		Data models.HunterSession `json:"data"`
	}]().Data
	if reattached.FocusContext == nil || reattached.FocusContext.V.PipelineItemID != ownerPipe.ID {
		t.Fatalf("expected PATCH focus_context to set pipeline_item_id=%d, got %+v", ownerPipe.ID, reattached.FocusContext)
	}
	reloadedSet, err := model.Find[models.HunterSession](client.Context(), sess.ID)
	if err != nil || reloadedSet.FocusContext == nil || reloadedSet.FocusContext.V.PipelineItemID != ownerPipe.ID {
		t.Fatalf("expected updated focus_context persisted in DB, got %+v (err=%v)", reloadedSet.FocusContext, err)
	}
}

func itoa64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
