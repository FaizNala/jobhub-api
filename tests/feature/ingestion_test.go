package feature_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/actions"
	"app/app/scraper"
	"app/models"
	"app/services"
	"app/tests"
)

func TestScraperWebhookValidatesSignatureReplayWindowAndCrossSourceDeduplication(t *testing.T) {
	const secret = "test-scraper-secret"
	client := tests.New(t, laraveltest.Env(map[string]string{
		"SCRAPER_WEBHOOK_SECRET": secret,
	}))

	nowTS := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	staleTS := strconv.FormatInt(time.Now().UTC().Add(-10*time.Minute).Unix(), 10)

	rawDesc := "<p>Scale <b>distributed</b> APIs &amp; queues.</p>"
	validURL := "https://boards.greenhouse.io/corepay/jobs/901"
	payloadBytes, _ := json.Marshal(map[string]any{
		"vacancies": []map[string]any{
			{
				"title":           "Backend Engineer",
				"company":         "CorePay",
				"location":        "Jakarta, Indonesia",
				"salary":          "Rp 15.000.000 - Rp 20.000.000/bulan",
				"description":     rawDesc,
				"tags":            []string{"Go", "PostgreSQL"},
				"source_provider": "greenhouse",
				"external_id":     "gh-901",
				"raw_url":         validURL,
			},
			{
				"title":           "Backend Engineer",
				"company":         "CorePay",
				"location":        "Jakarta, Indonesia",
				"salary":          "Rp 15.000.000 - Rp 20.000.000/bulan",
				"description":     rawDesc,
				"tags":            []string{"Go", "PostgreSQL"},
				"source_provider": "greenhouse",
				"external_id":     "gh-901",
				"raw_url":         validURL,
			},
		},
	})

	// Missing, invalid, and expired signatures -> 401
	client.PostBody("/api/v1/internal/scraper/webhook", "application/json", payloadBytes).
		AssertUnauthorized()
	client.WithHeader("X-JobHub-Timestamp", nowTS).
		WithHeader("X-JobHub-Signature", "sha256=deadbeef").
		PostBody("/api/v1/internal/scraper/webhook", "application/json", payloadBytes).
		AssertUnauthorized()
	client.WithHeader("X-JobHub-Timestamp", staleTS).
		WithHeader("X-JobHub-Signature", scraper.SignWebhook(secret, staleTS, payloadBytes)).
		PostBody("/api/v1/internal/scraper/webhook", "application/json", payloadBytes).
		AssertUnauthorized()

	// Valid signature & intra-batch dedup -> 200 OK, upserted = 1
	client.WithHeader("X-JobHub-Timestamp", nowTS).
		WithHeader("X-JobHub-Signature", scraper.SignWebhook(secret, nowTS, payloadBytes)).
		PostBody("/api/v1/internal/scraper/webhook", "application/json", payloadBytes).
		AssertOK().
		AssertJSONPath("data.upserted", 1)

	// Identical company + title + country coming from google_jobs must NOT create a duplicate row!
	crossSourceBytes, _ := json.Marshal(map[string]any{
		"vacancies": []map[string]any{
			{
				"title":           "Backend Engineer",
				"company":         "CorePay",
				"location":        "Jakarta",
				"salary":          "Rp 15jt - 20jt/mo",
				"description":     rawDesc,
				"source_provider": "google_jobs",
				"external_id":     "gj-999",
				"raw_url":         "https://glints.com/corepay/backend",
			},
		},
	})
	client.WithHeader("X-JobHub-Timestamp", nowTS).
		WithHeader("X-JobHub-Signature", scraper.SignWebhook(secret, nowTS, crossSourceBytes)).
		PostBody("/api/v1/internal/scraper/webhook", "application/json", crossSourceBytes).
		AssertOK().
		AssertJSONPath("data.upserted", 1)

	totalCount, err := model.Query[models.Vacancy]().Count(client.Context())
	if err != nil || totalCount != 1 {
		t.Fatalf("expected 1 deduplicated vacancy across sources, got %d (err=%v)", totalCount, err)
	}

	stored, err := model.Query[models.Vacancy]().First(client.Context())
	if err != nil {
		t.Fatalf("load stored vacancy: %v", err)
	}
	if stored.CountryCode == nil || *stored.CountryCode != "ID" || stored.Salary != "Rp 15jt - 20jt/mo" {
		t.Fatalf("expected ID country & IDR structured salary, got %+v", stored)
	}
}

func TestSyncActiveVacancySourcesFetchesGreenhouseLeverAshbyAndSurvivesPartialFailure(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	httpclienttest.New(client).
		Respond("boards-api.greenhouse.io/v1/boards/acme-pay/*", httpclienttest.JSON(map[string]any{
			"jobs": []map[string]any{
				{
					"id":           501,
					"title":        "Staff Platform Engineer",
					"absolute_url": "https://boards.greenhouse.io/acmepay/jobs/501",
					"content":      "<p>Own Go &amp; Postgres infrastructure.</p>",
					"location":     map[string]any{"name": "Remote"},
					"departments":  []map[string]any{{"name": "Engineering"}},
				},
			},
		})).
		Respond("api.lever.co/v0/postings/design-co*", httpclienttest.JSON([]map[string]any{
			{
				"id":               "lev-202",
				"text":             "Principal Product Designer",
				"hostedUrl":        "https://jobs.lever.co/designco/lev-202",
				"workplaceType":    "hybrid",
				"descriptionPlain": "Lead design systems across mobile and web.",
				"categories": map[string]any{
					"location":   "Singapore",
					"team":       "Design",
					"commitment": "Full-time",
				},
			},
		})).
		Respond("api.ashbyhq.com/posting-api/job-board/broken-board", httpclienttest.Status(http.StatusInternalServerError))

	ghSource := models.VacancySource{
		Provider:        models.ScraperProviderGreenhouse,
		BoardSlug:       "acme-pay",
		CompanyName:     "AcmePay",
		DefaultCategory: "tech",
		IsActive:        true,
	}
	leverSource := models.VacancySource{
		Provider:        models.ScraperProviderLever,
		BoardSlug:       "design-co",
		CompanyName:     "DesignCo",
		DefaultCategory: "design",
		IsActive:        true,
	}
	ashbySource := models.VacancySource{
		Provider:        models.ScraperProviderAshby,
		BoardSlug:       "broken-board",
		CompanyName:     "BrokenCorp",
		DefaultCategory: "tech",
		IsActive:        true,
	}
	for _, src := range []*models.VacancySource{&ghSource, &leverSource, &ashbySource} {
		if err := model.Create(ctx, src); err != nil {
			t.Fatalf("create vacancy_source %s: %v", src.BoardSlug, err)
		}
	}

	summary, err := actions.SyncActiveVacancySources(ctx)
	if err != nil {
		t.Fatalf("SyncActiveVacancySources failed: %v", err)
	}
	if summary.SourcesProcessed != 3 || summary.VacanciesUpserted != 2 || len(summary.FailedBoards) != 1 {
		t.Fatalf("unexpected sync summary: %+v", summary)
	}

	reloadedGH, _ := model.Find[models.VacancySource](ctx, ghSource.ID)
	reloadedAshby, _ := model.Find[models.VacancySource](ctx, ashbySource.ID)
	if reloadedGH.LastSyncedAt == nil || reloadedGH.LastError != nil {
		t.Fatalf("expected healthy greenhouse source synced cleanly, got %+v", reloadedGH)
	}
	if reloadedAshby.LastError == nil {
		t.Fatalf("expected broken ashby source to persist last_error, got %+v", reloadedAshby)
	}

	client.GetJSON("/api/v1/vacancies?search=Staff+Platform+Engineer").
		AssertOK().
		AssertSee("https://boards.greenhouse.io/acmepay/jobs/501")
}

func TestDemandTargetsCooldownDailyCapAndTargetsEndpoint(t *testing.T) {
	const secret = "test-scraper-secret"
	client := tests.New(t, laraveltest.Env(map[string]string{
		"SCRAPER_WEBHOOK_SECRET":   secret,
		"SCRAPER_SERPAPI_KEY":      "test-serp-key",
		"SCRAPER_DAILY_SEARCH_CAP": "1",
	}))
	ctx := client.Context()

	fakeHTTP := httpclienttest.New(client).
		Respond("remotive.com/api/remote-jobs*", httpclienttest.JSON(map[string]any{"jobs": []any{}})).
		Respond("serpapi.com/search.json*", httpclienttest.JSON(map[string]any{
			"jobs_results": []map[string]any{
				{
					"job_id":       "gj-mkt-1",
					"title":        "Performance Marketing Specialist",
					"company_name": "KopiLokal",
					"location":     "Jakarta",
					"description":  "Gaji Rp 9.000.000 - Rp 13.000.000/bulan. Minimal 2 tahun Meta Ads.",
					"apply_options": []map[string]any{
						{"title": "Dealls", "link": "https://dealls.com/loker/gj-mkt-1"},
					},
				},
			},
		}))

	// Record 2 distinct due demand targets + 1 stale idle target (>14 days old).
	ccID := "ID"
	if err := actions.RecordScrapeDemand(ctx, actions.ScrapeDemandInput{
		Query:       "performance marketing",
		Location:    "Jakarta",
		CountryCode: &ccID,
		Category:    "marketing",
	}); err != nil {
		t.Fatalf("record demand 1: %v", err)
	}
	if err := actions.RecordScrapeDemand(ctx, actions.ScrapeDemandInput{
		Query:       "accounting",
		Location:    "Surabaya",
		CountryCode: &ccID,
		Category:    "finance",
	}); err != nil {
		t.Fatalf("record demand 2: %v", err)
	}
	staleTarget := models.ScrapeTarget{
		Query:           "old role",
		Location:        "Medan",
		TargetKey:       "old role|ID||",
		Status:          models.ScrapeTargetStatusActive,
		LastRequestedAt: time.Now().UTC().AddDate(0, 0, -20),
	}
	if err := model.Create(ctx, &staleTarget); err != nil {
		t.Fatalf("create stale target: %v", err)
	}

	// Internal HMAC GET /v1/internal/scraper/targets rejects invalid and returns due targets when signed.
	reqPath := "/api/v1/internal/scraper/targets?limit=5"
	nowTS := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	client.GetJSON(reqPath).AssertUnauthorized()
	client.WithHeader("X-JobHub-Timestamp", nowTS).
		WithHeader("X-JobHub-Signature", scraper.SignWebhook(secret, nowTS, []byte(reqPath))).
		GetJSON(reqPath).
		AssertOK().
		AssertSee("performance marketing")

	// Run target sync: cap=1 limits SerpApi calls to 1 despite 2 due active targets, and pauses staleTarget.
	summary, err := actions.SyncDueScrapeTargets(ctx, 10)
	if err != nil {
		t.Fatalf("SyncDueScrapeTargets failed: %v", err)
	}
	if summary.PausedIdle != 1 || summary.TargetsProcessed != 2 || summary.VacanciesUpserted != 1 {
		t.Fatalf("unexpected target sync summary: %+v", summary)
	}
	serpCalls := 0
	for _, sent := range fakeHTTP.Sent() {
		if strings.Contains(sent.URL, "serpapi.com") {
			serpCalls++
		}
	}
	if serpCalls != 1 {
		t.Fatalf("expected daily cap=1 to restrict SerpApi calls to 1, got %d", serpCalls)
	}

	reloadedStale, _ := model.Find[models.ScrapeTarget](ctx, staleTarget.ID)
	if reloadedStale.Status != models.ScrapeTargetStatusPaused {
		t.Fatalf("expected stale demand target auto-paused, got %q", reloadedStale.Status)
	}

	// Re-running immediately respects 12h cooldown -> 0 due targets processed.
	secondRun, err := actions.SyncDueScrapeTargets(ctx, 10)
	if err != nil || secondRun.TargetsProcessed != 0 {
		t.Fatalf("expected cooldown to skip second immediate sync, got %+v err=%v", secondRun, err)
	}
}

func TestCountryFilterRankingAndStaleVacancyExpiry(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	ccID := "ID"
	ccUS := "US"
	usdCur := "USD"
	idrCur := "IDR"
	yrPer := "yearly"
	moPer := "monthly"
	minUSD := int64(150_000)
	minIDR := int64(15_000_000)
	oldSeen := time.Now().UTC().AddDate(0, 0, -45)

	_, token := registerBillingTestUser(client, "id-candidate@example.com")
	client.WithToken(token).
		PutJSON("/api/v1/cv/profile", map[string]any{
			"headline": "Senior Product Engineer",
			"location": "Jakarta, Indonesia",
			"preferences": map[string]any{
				"target_roles":     []string{"Product Engineer"},
				"min_compensation": "Rp 15jt/mo",
				"work_models":      []string{"Hybrid", "Remote"},
				"target_locations": []string{"Jakarta, Indonesia"},
			},
		}).
		AssertOK()

	// Creating the profile above also registered demand in scrape_targets (0 LLM tokens!).
	demandCount, err := model.Query[models.ScrapeTarget]().WhereEq("country_code", "ID").Count(ctx)
	if err != nil || demandCount < 1 {
		t.Fatalf("expected saving ID profile to record scrape demand, count=%d err=%v", demandCount, err)
	}

	usOnsite := models.Vacancy{
		Title: "Staff Engineer US", Company: "USCorp", CompanyInitial: "U",
		Location: "San Francisco", WorkplaceType: models.WorkplaceOnSite, EmploymentType: models.EmploymentFullTime,
		Salary: "$150k/yr", SalaryMin: &minUSD, SalaryCurrency: &usdCur, SalaryPeriod: &yrPer,
		Category: "tech", CountryCode: &ccUS, SourceProvider: "greenhouse", IsActive: true,
	}
	worldRemote := models.Vacancy{
		Title: "Remote Go Engineer", Company: "RemoteCo", CompanyInitial: "R",
		Location: "Worldwide", WorkplaceType: models.WorkplaceRemote, EmploymentType: models.EmploymentFullTime,
		Salary: "$150k/yr", Category: "tech", SourceProvider: "remotive", IsActive: true,
	}
	idHybrid := models.Vacancy{
		Title: "Product Engineer", Company: "IndoFin", CompanyInitial: "I",
		Location: "Jakarta", WorkplaceType: models.WorkplaceHybrid, EmploymentType: models.EmploymentFullTime,
		Salary: "Rp 15jt/mo", SalaryMin: &minIDR, SalaryCurrency: &idrCur, SalaryPeriod: &moPer,
		Category: "tech", CountryCode: &ccID, SourceProvider: "greenhouse", IsActive: true,
	}
	staleScraped := models.Vacancy{
		Title: "Old Scraped Role", Company: "OldCo", CompanyInitial: "O",
		Location: "Jakarta", WorkplaceType: models.WorkplaceOnSite, EmploymentType: models.EmploymentFullTime,
		Salary: "Competitive", Category: "tech", CountryCode: &ccID,
		SourceProvider: "greenhouse", LastSeenAt: &oldSeen, IsActive: true,
	}
	oldManual := models.Vacancy{
		Title: "Manual Curated Role", Company: "ManualCo", CompanyInitial: "M",
		Location: "Jakarta", WorkplaceType: models.WorkplaceOnSite, EmploymentType: models.EmploymentFullTime,
		Salary: "Rp 15jt/mo", Category: "tech", CountryCode: &ccID,
		SourceProvider: "manual", LastSeenAt: &oldSeen, IsActive: true,
	}

	for _, v := range []*models.Vacancy{&usOnsite, &worldRemote, &idHybrid, &staleScraped, &oldManual} {
		if err := model.Create(ctx, v); err != nil {
			t.Fatalf("create vacancy %s: %v", v.Title, err)
		}
	}

	// ExpireStaleVacancies deactivates staleScraped (>45d) while keeping oldManual active.
	expiredCount, err := actions.ExpireStaleVacancies(ctx, 30)
	if err != nil || expiredCount != 1 {
		t.Fatalf("expected 1 expired scraped vacancy, got %d (err=%v)", expiredCount, err)
	}
	reloadedManual, _ := model.Find[models.Vacancy](ctx, oldManual.ID)
	if !reloadedManual.IsActive {
		t.Fatalf("expected manual vacancy never auto-expired")
	}

	// Public country=ID returns ID + Worldwide Remote, excluding US On-Site.
	client.GetJSON("/api/v1/vacancies?country=ID").
		AssertOK().
		AssertSee("IndoFin").
		AssertSee("RemoteCo").
		AssertDontSee("USCorp").
		AssertDontSee("OldCo")

	// Personalized Bearer GET /v1/vacancies ranks matching ID Product Engineer first and excludes US On-Site.
	rankedRes := client.WithToken(token).
		GetJSON("/api/v1/vacancies").
		AssertOK().
		AssertDontSee("USCorp").
		JSON[struct {
		Data []models.Vacancy `json:"data"`
	}]()
	if len(rankedRes.Data) < 2 || rankedRes.Data[0].Company != "IndoFin" {
		t.Fatalf("expected personalized ranking to put matching ID Product Engineer first, got %+v", rankedRes.Data)
	}
}

func TestHunterRecordsDemandWhenVacancySupplyThin(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "https://openrouter.ai/api/v1",
		"AI_API_KEY":         "test-openrouter-key",
		"AI_TIMEOUT_SECONDS": "15",
	}))

	aiServer := httpclienttest.New(client).Respond(
		"openrouter.ai/api/v1/chat/completions",
		httpclienttest.NewSequence(
			openRouterIntentResponse([]string{"supply chain"}, "", "operations", "Surabaya", 0.0001),
			openRouterSSEChunksResponse([]string{"No matching Surabaya roles yet, search queued."}, 0.0001),
		),
	)

	_, token, _ := seedFundedUser(t, client, "hunter-demand@example.com", 20_000)
	client.WithToken(token).
		PostJSON("/api/v1/hunter/prompt", map[string]any{
			"prompt":          "Cari loker supply chain di Surabaya",
			"idempotency_key": "hunt-demand-1",
		}).
		AssertCreated()

	// Exactly 2 LLM calls (intent + synthesis), zero extra AI calls for scraping demand!
	llmCalls := 0
	for _, sent := range aiServer.Sent() {
		if strings.Contains(sent.URL, "openrouter.ai") {
			llmCalls++
		}
	}
	if llmCalls != 2 {
		t.Fatalf("expected exactly 2 LLM calls without scraping via AI, got %d", llmCalls)
	}

	target, err := model.Query[models.ScrapeTarget]().
		WhereEq("country_code", "ID").
		WhereEq("query", "supply chain").
		First(client.Context())
	if err != nil {
		t.Fatalf("expected Hunter thin supply to record scrape target: %v", err)
	}
	if target.Status != models.ScrapeTargetStatusActive || target.DemandCount < 1 {
		t.Fatalf("unexpected scrape target state: %+v", target)
	}
}

func TestRemoteFeedsAndGoogleJobsConnectorsViaMockHTTP(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	httpclienttest.New(client).
		Respond("remotive.com/api/remote-jobs*", httpclienttest.JSON(map[string]any{
			"jobs": []map[string]any{
				{
					"id":                          9901,
					"url":                         "https://remotive.com/remote-jobs/design/ui-9901",
					"title":                       "Product Designer",
					"company_name":                "GlobalCo",
					"category":                    "design",
					"tags":                        []string{"Figma"},
					"job_type":                    "full_time",
					"publication_date":            "2026-12-10T10:00:00",
					"candidate_required_location": "Worldwide",
					"salary":                      "$90k - $120k/yr",
					"description":                 "<p>Build Figma design systems.</p>",
				},
			},
		})).
		Respond("himalayas.app/jobs/api*", httpclienttest.JSON(map[string]any{
			"jobs": []map[string]any{
				{
					"guid":                 "him-55",
					"title":                "Finance Lead",
					"description":          "<p>Manage treasury.</p>",
					"companyName":          "SEA Pay",
					"employmentType":       "Full Time",
					"minSalary":            7000,
					"maxSalary":            9000,
					"salaryPeriod":         "monthly",
					"currency":             "SGD",
					"locationRestrictions": []string{"Singapore"},
					"categories":           []string{"Finance"},
					"pubDate":              1765324800,
					"applicationLink":      "https://himalayas.app/jobs/him-55",
				},
			},
		})).
		Respond("serpapi.com/search.json*", httpclienttest.JSON(map[string]any{
			"jobs_results": []map[string]any{
				{
					"job_id":       "gj-id-1",
					"title":        "Digital Marketing Manager",
					"company_name": "Nusantara Brand",
					"location":     "Jakarta Selatan",
					"description":  "Gaji Rp 12.000.000 - Rp 16.000.000 per bulan.",
					"detected_extensions": map[string]any{
						"schedule_type":  "Penuh Waktu",
						"work_from_home": false,
						"posted_at":      "2026-12-11",
					},
					"job_highlights": []map[string]any{
						{
							"title": "Qualifications",
							"items": []string{"Minimal 3 tahun mengelola Meta Ads dan Google Ads"},
						},
					},
					"apply_options": []map[string]any{
						{"title": "Glints", "link": "https://glints.com/id/opportunities/jobs/gj-id-1"},
					},
				},
			},
		}))

	cfg := services.ScraperConfig{SerpAPIKey: "test-serp-key", Timeout: 5 * time.Second}

	remItems, err := scraper.FetchRemotiveSearch(ctx, 5*time.Second, "design")
	if err != nil || len(remItems) != 1 {
		t.Fatalf("expected 1 remotive item, got len=%d err=%v", len(remItems), err)
	}
	if remItems[0].CountryCode != nil || remItems[0].SalaryCurrency == nil || *remItems[0].SalaryCurrency != "USD" {
		t.Fatalf("unexpected remotive normalization: %+v", remItems[0])
	}

	himItems, err := scraper.FetchSourceVacancies(ctx, cfg, models.VacancySource{Provider: models.ScraperProviderHimalayas, BoardSlug: "all"})
	if err != nil || len(himItems) != 1 {
		t.Fatalf("expected 1 himalayas item, got len=%d err=%v", len(himItems), err)
	}
	if himItems[0].CountryCode == nil || *himItems[0].CountryCode != "SG" || himItems[0].Salary != "S$7k - 9k/mo" {
		t.Fatalf("unexpected himalayas structured salary/country: %+v", himItems[0])
	}

	ccID := "ID"
	gItems, err := scraper.FetchGoogleJobsTarget(ctx, cfg, models.ScrapeTarget{
		Query:       "marketing",
		Location:    "Jakarta",
		CountryCode: &ccID,
	})
	if err != nil || len(gItems) != 1 {
		t.Fatalf("expected 1 google_jobs item, got len=%d err=%v", len(gItems), err)
	}
	if gItems[0].Category != "marketing" || gItems[0].Salary != "Rp 12jt - 16jt/mo" || len(gItems[0].Requirements) != 1 {
		t.Fatalf("unexpected google_jobs normalization: %+v", gItems[0])
	}
}

func TestScraperTargetAckAdvancesCooldownAndValidatesHMAC(t *testing.T) {
	const secret = "test-scraper-secret"
	client := tests.New(t, laraveltest.Env(map[string]string{
		"SCRAPER_WEBHOOK_SECRET": secret,
	}))
	ctx := client.Context()

	ccID := "ID"
	if err := actions.RecordScrapeDemand(ctx, actions.ScrapeDemandInput{
		Query:       "product designer",
		Location:    "Jakarta",
		CountryCode: &ccID,
		Category:    "design",
	}); err != nil {
		t.Fatalf("record demand: %v", err)
	}

	target, err := model.Query[models.ScrapeTarget]().WhereEq("query", "product designer").First(ctx)
	if err != nil {
		t.Fatalf("load target: %v", err)
	}

	ackPath := "/api/v1/internal/scraper/targets/" + strconv.FormatInt(target.ID, 10) + "/ack"
	ackBody := []byte(`{"upserted":3}`)
	nowTS := strconv.FormatInt(time.Now().UTC().Unix(), 10)

	// Unsigned -> 401
	client.PostBody(ackPath, "application/json", ackBody).AssertUnauthorized()

	// Valid HMAC -> 200 & advances cooldown so subsequent GET /targets returns empty
	client.WithHeader("X-JobHub-Timestamp", nowTS).
		WithHeader("X-JobHub-Signature", scraper.SignWebhook(secret, nowTS, ackBody)).
		PostBody(ackPath, "application/json", ackBody).
		AssertOK()

	reloaded, err := model.Find[models.ScrapeTarget](ctx, target.ID)
	if err != nil {
		t.Fatalf("reload target: %v", err)
	}
	if reloaded.LastSyncedAt == nil || reloaded.NextSyncAt == nil || !reloaded.NextSyncAt.After(time.Now().UTC()) {
		t.Fatalf("expected ack to advance next_sync_at and set last_synced_at, got %+v", reloaded)
	}

	listPath := "/api/v1/internal/scraper/targets?limit=5"
	res := client.WithHeader("X-JobHub-Timestamp", nowTS).
		WithHeader("X-JobHub-Signature", scraper.SignWebhook(secret, nowTS, []byte(listPath))).
		GetJSON(listPath).
		AssertOK()
	res.AssertDontSee("product designer")
}
