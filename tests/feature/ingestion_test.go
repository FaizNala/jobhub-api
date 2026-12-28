package feature_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/date"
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
	if summary.PausedIdle != 1 || summary.TargetsProcessed != 1 || summary.VacanciesUpserted != 1 {
		t.Fatalf("unexpected target sync summary: %+v", summary)
	}
	t1, _ := model.Query[models.ScrapeTarget]().WhereEq("query", "performance marketing").First(ctx)
	t2, _ := model.Query[models.ScrapeTarget]().WhereEq("query", "accounting").First(ctx)
	if t1.LastSyncedAt == nil || t2.LastSyncedAt != nil {
		t.Fatalf("expected cap=1 to sync only target 1 and leave target 2 pending, t1=%v t2=%v", t1.LastSyncedAt, t2.LastSyncedAt)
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

func TestWorkableAndSmartRecruitersConnectorsNormalizeIndonesiaVacancies(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	httpclienttest.New(client).
		Respond("apply.workable.com/api/v3/accounts/nusantara-pay/jobs", httpclienttest.JSON(map[string]any{
			"nextPage": "",
			"results": []map[string]any{
				{
					"title":      "Backend Engineer - Money",
					"shortcode":  "WK1234",
					"type":       "full",
					"remote":     true,
					"workplace":  "remote",
					"state":      "published",
					"department": []string{"Engineering"},
					"published":  "2026-12-10T00:00:00.000Z",
					"location": map[string]any{
						"country":     "Indonesia",
						"countryCode": "ID",
						"city":        "Jakarta",
					},
				},
			},
		})).
		Respond("apply.workable.com/api/v2/accounts/nusantara-pay/jobs/WK1234", httpclienttest.JSON(map[string]any{
			"description":  "<p>Design resilient Go payment services for Indonesian merchants.</p>",
			"requirements": "<ul><li>Minimal 3 tahun pengalaman Golang dan PostgreSQL.</li></ul>",
		})).
		Respond("api.smartrecruiters.com/v1/companies/KopiCo/postings/744000167078209", httpclienttest.JSON(map[string]any{
			"jobAd": map[string]any{
				"sections": map[string]any{
					"jobDescription": map[string]any{"text": "<p>Lead monthly closing and financial reporting across Indonesia units.</p>"},
					"qualifications": map[string]any{"text": "<ul><li>Minimum 2 years in Financial Modeling and SQL.</li></ul>"},
				},
			},
		})).
		Respond("api.smartrecruiters.com/v1/companies/KopiCo/postings*", httpclienttest.JSON(map[string]any{
			"content": []map[string]any{
				{
					"id":           "744000167078209",
					"name":         "Analyst, Finance Solutions Excellence",
					"releasedDate": "2026-12-15T01:57:08.712Z",
					"company":      map[string]any{"identifier": "KopiCo", "name": "KopiCo"},
					"location": map[string]any{
						"city":         "Jakarta",
						"country":      "id",
						"remote":       false,
						"hybrid":       true,
						"fullLocation": "Jakarta, , Indonesia",
					},
					"function":         map[string]any{"label": "Finance"},
					"typeOfEmployment": map[string]any{"label": "Full-time"},
				},
			},
		}))

	wkSrc := models.VacancySource{
		Provider:        models.ScraperProviderWorkable,
		BoardSlug:       "nusantara-pay",
		CompanyName:     "NusantaraPay",
		DefaultCategory: "finance",
		IsActive:        true,
	}
	srSrc := models.VacancySource{
		Provider:        models.ScraperProviderSmartRecruiters,
		BoardSlug:       "KopiCo:id",
		CompanyName:     "KopiCo",
		DefaultCategory: "tech",
		IsActive:        true,
	}
	if err := model.Create(ctx, &wkSrc); err != nil {
		t.Fatalf("create workable source: %v", err)
	}
	if err := model.Create(ctx, &srSrc); err != nil {
		t.Fatalf("create smartrecruiters source: %v", err)
	}

	summary, err := actions.SyncActiveVacancySources(ctx)
	if err != nil {
		t.Fatalf("SyncActiveVacancySources failed: %v", err)
	}
	if summary.SourcesProcessed != 2 || summary.VacanciesUpserted != 2 || len(summary.FailedBoards) != 0 {
		t.Fatalf("unexpected sync summary: %+v", summary)
	}

	wkVac, err := model.Query[models.Vacancy]().WhereEq("source_provider", "workable").WhereEq("external_id", "WK1234").First(ctx)
	if err != nil {
		t.Fatalf("load workable vacancy: %v", err)
	}
	if wkVac.CountryCode == nil || *wkVac.CountryCode != "ID" || wkVac.WorkplaceType != models.WorkplaceRemote {
		t.Fatalf("unexpected workable normalization: %+v", wkVac)
	}
	if wkVac.Description == nil || !strings.Contains(*wkVac.Description, "payment services") || len(wkVac.Requirements.V) == 0 {
		t.Fatalf("expected hydrated workable description & requirements, got desc=%v req=%v", wkVac.Description, wkVac.Requirements.V)
	}

	srVac, err := model.Query[models.Vacancy]().WhereEq("source_provider", "smartrecruiters").WhereEq("external_id", "744000167078209").First(ctx)
	if err != nil {
		t.Fatalf("load smartrecruiters vacancy: %v", err)
	}
	if srVac.CountryCode == nil || *srVac.CountryCode != "ID" || srVac.WorkplaceType != models.WorkplaceHybrid || srVac.Location != "Jakarta, Indonesia" {
		t.Fatalf("unexpected smartrecruiters normalization: %+v", srVac)
	}
	if srVac.Description == nil || !strings.Contains(*srVac.Description, "monthly closing") || len(srVac.Requirements.V) == 0 {
		t.Fatalf("expected hydrated smartrecruiters description & requirements, got desc=%v req=%v", srVac.Description, srVac.Requirements.V)
	}
	if srVac.RawURL == nil || *srVac.RawURL != "https://jobs.smartrecruiters.com/KopiCo/744000167078209" {
		t.Fatalf("unexpected smartrecruiters raw_url: %v", srVac.RawURL)
	}
}

func TestFreshnessGateAndCompanyDiverseNewestFeed(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	now := time.Now().UTC()
	freshDate := now.AddDate(0, 0, -1).Format("2006-01-02")
	staleDate := now.AddDate(0, 0, -45).Format("2006-01-02")

	upsertedFirst, err := actions.UpsertNormalizedVacancies(ctx, []scraper.NormalizedVacancy{
		{
			Title:          "Old Archived Role",
			Company:        "StaleCorp",
			Location:       "Jakarta, Indonesia",
			PostedAt:       &staleDate,
			SourceProvider: "dealls",
			ExternalID:     "stale-1",
		},
		{
			Title:          "Accountant",
			Company:        "Warung Maju",
			Location:       "Yogyakarta, Indonesia",
			PostedAt:       &freshDate,
			SourceProvider: "kalibrr",
			ExternalID:     "wm-1",
		},
	})
	if err != nil {
		t.Fatalf("UpsertNormalizedVacancies (seed) failed: %v", err)
	}
	upsertedSecond, err := actions.UpsertNormalizedVacancies(ctx, []scraper.NormalizedVacancy{
		{
			Title:          "Store Supervisor A",
			Company:        "Kopi Nusantara",
			Location:       "Jakarta, Indonesia",
			PostedAt:       &freshDate,
			SourceProvider: "dealls",
			ExternalID:     "kn-1",
		},
		{
			Title:          "Store Supervisor B",
			Company:        "Kopi Nusantara",
			Location:       "Bandung, Indonesia",
			PostedAt:       &freshDate,
			SourceProvider: "dealls",
			ExternalID:     "kn-2",
		},
		{
			Title:          "Store Supervisor C",
			Company:        "Kopi Nusantara",
			Location:       "Surabaya, Indonesia",
			PostedAt:       &freshDate,
			SourceProvider: "dealls",
			ExternalID:     "kn-3",
		},
	})
	if err != nil {
		t.Fatalf("UpsertNormalizedVacancies failed: %v", err)
	}
	upserted := upsertedFirst + upsertedSecond
	if upserted != 4 {
		t.Fatalf("expected 4 fresh vacancies upserted and 1 stale skipped, got %d", upserted)
	}

	res := client.GetJSON("/api/v1/vacancies?country=ID&limit=4").
		AssertOK().
		AssertDontSee("Old Archived Role").
		JSON[struct {
		Data []models.Vacancy `json:"data"`
	}]()

	if len(res.Data) != 4 {
		t.Fatalf("expected 4 diversified ID vacancies, got %d", len(res.Data))
	}
	// Third slot should diversify to Warung Maju rather than 3 consecutive Kopi Nusantara roles.
	if res.Data[2].Company != "Warung Maju" {
		t.Fatalf("expected Warung Maju in slot 2 for company diversity, got %q", res.Data[2].Company)
	}
}

func TestScraperWebhookAcceptsRich50VacancyBatchOverDefaultFieldLimit(t *testing.T) {
	const secret = "test-scraper-secret"
	client := tests.New(t, laraveltest.Env(map[string]string{
		"SCRAPER_WEBHOOK_SECRET": secret,
	}))

	freshDate := time.Now().UTC().Format("2006-01-02")
	vacanciesPayload := make([]map[string]any, 0, 50)
	for i := range 50 {
		vacanciesPayload = append(vacanciesPayload, map[string]any{
			"title":           "Retail Operations Staff " + strconv.Itoa(i),
			"company":         "UMKM Nusantara " + strconv.Itoa(i),
			"location":        "Kab. Bogor, Jawa Barat, Indonesia",
			"workplace_type":  "On-Site",
			"employment_type": "Full-time",
			"tags":            []string{"Retail", "UMKM", "Operations", "Inventory"},
			"description":     "<p>Assist daily retail store operations.</p>",
			"posted_at":       freshDate,
			"source_provider": "glints",
			"external_id":     "gl-rich-" + strconv.Itoa(i),
			"raw_url":         "https://glints.com/id/opportunities/jobs/retail-staff/gl-rich-" + strconv.Itoa(i),
			"country_code":    "ID",
			"salary_min":      4500000,
			"salary_max":      6000000,
			"salary_currency": "IDR",
			"salary_period":   "monthly",
		})
	}

	body, err := json.Marshal(map[string]any{"vacancies": vacanciesPayload})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	nowTS := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	client.WithHeader("X-JobHub-Timestamp", nowTS).
		WithHeader("X-JobHub-Signature", scraper.SignWebhook(secret, nowTS, body)).
		PostBody("/api/v1/internal/scraper/webhook", "application/json", body).
		AssertOK().
		AssertJSONPath("data.upserted", 50)
}

func TestHydrationEndpointsAndReUpsertPreservesHydratedDetails(t *testing.T) {
	const secret = "test-scraper-secret"
	client := tests.New(t, laraveltest.Env(map[string]string{
		"SCRAPER_WEBHOOK_SECRET": secret,
	}))
	ctx := client.Context()

	freshDate := time.Now().UTC().Format("2006-01-02")
	rawURL := "https://dealls.com/loker/kasir-store~kopi-umkm"
	upserted, err := actions.UpsertNormalizedVacancies(ctx, []scraper.NormalizedVacancy{
		{
			Title:          "Store Cashier",
			Company:        "Kopi UMKM",
			Location:       "Surabaya, Indonesia",
			PostedAt:       &freshDate,
			SourceProvider: "dealls",
			ExternalID:     "d-hydrate-1",
			RawURL:         &rawURL,
		},
	})
	if err != nil || upserted != 1 {
		t.Fatalf("seed unhydrated vacancy failed: upserted=%d err=%v", upserted, err)
	}

	nowTS := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	listPath := "/api/v1/internal/scraper/unhydrated?limit=10"
	listRes := client.WithHeader("X-JobHub-Timestamp", nowTS).
		WithHeader("X-JobHub-Signature", scraper.SignWebhook(secret, nowTS, []byte(listPath))).
		GetJSON(listPath).
		AssertOK().
		JSON[struct {
		Data []actions.HydrationCandidate `json:"data"`
	}]()

	if len(listRes.Data) != 1 || listRes.Data[0].ExternalID != "d-hydrate-1" {
		t.Fatalf("expected 1 unhydrated dealls candidate, got %+v", listRes.Data)
	}

	hydratePayload, _ := json.Marshal(map[string]any{
		"updates": []map[string]any{
			{
				"id":          listRes.Data[0].ID,
				"description": "<p>Handle POS transactions daily.</p><h3>Requirements</h3><ul><li>Minimal lulusan SMA/SMK dan teliti dalam menghitung kas.</li></ul><p>Kirim CV ke hrd@kopiumkm.id</p>",
			},
		},
	})
	client.WithHeader("X-JobHub-Timestamp", nowTS).
		WithHeader("X-JobHub-Signature", scraper.SignWebhook(secret, nowTS, hydratePayload)).
		PostBody("/api/v1/internal/scraper/hydrate", "application/json", hydratePayload).
		AssertOK().
		AssertJSONPath("data.hydrated", 1)

	// Re-upserting the same posting without description must preserve hydrated fields.
	_, err = actions.UpsertNormalizedVacancies(ctx, []scraper.NormalizedVacancy{
		{
			Title:          "Store Cashier",
			Company:        "Kopi UMKM",
			Location:       "Surabaya, Indonesia",
			PostedAt:       &freshDate,
			SourceProvider: "dealls",
			ExternalID:     "d-hydrate-1",
			RawURL:         &rawURL,
		},
	})
	if err != nil {
		t.Fatalf("re-upsert failed: %v", err)
	}

	stored, err := model.Query[models.Vacancy]().WhereEq("external_id", "d-hydrate-1").First(ctx)
	if err != nil {
		t.Fatalf("load hydrated vacancy: %v", err)
	}
	if stored.Description == nil || !strings.Contains(*stored.Description, "POS transactions") {
		t.Fatalf("expected preserved hydrated description, got %v", stored.Description)
	}
	if len(stored.Requirements.V) == 0 || stored.ApplyEmail == nil || *stored.ApplyEmail != "hrd@kopiumkm.id" {
		t.Fatalf("expected preserved requirements and apply_email, got req=%v email=%v", stored.Requirements.V, stored.ApplyEmail)
	}
}

func TestHydrationRoundRobinAndBackoffStateMachine(t *testing.T) {
	const secret = "test-scraper-secret"
	client := tests.New(t, laraveltest.Env(map[string]string{
		"SCRAPER_WEBHOOK_SECRET": secret,
	}))
	client.Freeze()
	ctx := client.Context()

	signNow := func(payload []byte) (string, string) {
		ts := strconv.FormatInt(date.Now(client.Context()).UTC().Unix(), 10)
		return ts, scraper.SignWebhook(secret, ts, payload)
	}

	// Boundary checks: unauthenticated -> 401, empty hydrate payload -> 422.
	client.GetJSON("/api/v1/internal/scraper/unhydrated?limit=4").AssertUnauthorized()
	ts0, sig0 := signNow([]byte(`{"updates":[]}`))
	client.WithHeader("X-JobHub-Timestamp", ts0).
		WithHeader("X-JobHub-Signature", sig0).
		PostBody("/api/v1/internal/scraper/hydrate", "application/json", []byte(`{"updates":[]}`)).
		AssertUnprocessable()

	today := date.Now(ctx).UTC().Format("2006-01-02")
	yesterday := date.Now(ctx).UTC().AddDate(0, 0, -1).Format("2006-01-02")
	seeds := []scraper.NormalizedVacancy{}
	for i := range 5 {
		u := "https://karirhub.kemnaker.go.id/lowongan-dalam-negeri/lowongan/kh-" + strconv.Itoa(i)
		seeds = append(seeds, scraper.NormalizedVacancy{
			Title:          "Karirhub Role " + strconv.Itoa(i),
			Company:        "UMKM " + strconv.Itoa(i),
			Location:       "Jakarta, Indonesia",
			PostedAt:       &today,
			SourceProvider: "karirhub",
			ExternalID:     "kh-" + strconv.Itoa(i),
			RawURL:         &u,
		})
	}
	glURL := "https://glints.com/id/opportunities/jobs/kasir/gl-1"
	dlURL := "https://dealls.com/loker/admin~toko-maju"
	seeds = append(seeds,
		scraper.NormalizedVacancy{
			Title:          "Glints Role",
			Company:        "Toko Glints",
			Location:       "Bandung, Indonesia",
			PostedAt:       &yesterday,
			SourceProvider: "glints",
			ExternalID:     "gl-1",
			RawURL:         &glURL,
		},
		scraper.NormalizedVacancy{
			Title:          "Dealls Role",
			Company:        "Toko Maju",
			Location:       "Surabaya, Indonesia",
			PostedAt:       &yesterday,
			SourceProvider: "dealls",
			ExternalID:     "dl-1",
			RawURL:         &dlURL,
		},
	)
	if _, err := actions.UpsertNormalizedVacancies(ctx, seeds); err != nil {
		t.Fatalf("seed vacancies: %v", err)
	}

	// Round-robin limit=4 must include glints and dealls alongside karirhub despite newer karirhub dates.
	listPath := "/api/v1/internal/scraper/unhydrated?limit=4"
	tsList, sigList := signNow([]byte(listPath))
	batchRes := client.WithHeader("X-JobHub-Timestamp", tsList).
		WithHeader("X-JobHub-Signature", sigList).
		GetJSON(listPath).
		AssertOK().
		JSON[struct {
		Data []actions.HydrationCandidate `json:"data"`
	}]()

	if len(batchRes.Data) != 4 {
		t.Fatalf("expected 4 round-robin candidates, got %d", len(batchRes.Data))
	}
	seenProviders := map[string]bool{}
	var glintsID, deallsID int64
	for _, c := range batchRes.Data {
		seenProviders[c.SourceProvider] = true
		if c.SourceProvider == "glints" {
			glintsID = c.ID
		}
		if c.SourceProvider == "dealls" {
			deallsID = c.ID
		}
	}
	if !seenProviders["dealls"] || !seenProviders["glints"] || !seenProviders["karirhub"] {
		t.Fatalf("expected round-robin across dealls, glints, karirhub; got %+v", seenProviders)
	}

	// Permanent failure on dealls retires immediately; transient failure #1 on glints backs off 1h.
	failBody, _ := json.Marshal(map[string]any{
		"failures": []map[string]any{
			{"id": deallsID, "permanent": true},
			{"id": glintsID, "permanent": false},
		},
	})
	tsFail, sigFail := signNow(failBody)
	client.WithHeader("X-JobHub-Timestamp", tsFail).
		WithHeader("X-JobHub-Signature", sigFail).
		PostBody("/api/v1/internal/scraper/hydrate", "application/json", failBody).
		AssertOK().
		AssertJSONPath("data.failed_recorded", 2)

	// Immediately after failures, neither dealls nor glints may appear in unhydrated queue.
	afterFail, err := actions.ListUnhydratedVacancies(client.Context(), 10)
	if err != nil {
		t.Fatalf("list after failure: %v", err)
	}
	for _, c := range afterFail {
		if c.ID == deallsID || c.ID == glintsID {
			t.Fatalf("expected failed items hidden immediately, still saw %+v", c)
		}
	}

	// After 65 minutes, transient failure #1 returns while permanently retired dealls stays hidden.
	client.Travel(65 * time.Minute)
	afterBackoff1, err := actions.ListUnhydratedVacancies(client.Context(), 10)
	if err != nil {
		t.Fatalf("list after 65m: %v", err)
	}
	sawGlints := false
	for _, c := range afterBackoff1 {
		if c.ID == deallsID {
			t.Fatalf("permanently retired item %d reappeared after backoff", deallsID)
		}
		if c.ID == glintsID {
			sawGlints = true
		}
	}
	if !sawGlints {
		t.Fatalf("expected glints item %d to return after 1h backoff", glintsID)
	}

	// Two more transient failures (total 3) permanently retire glints even after +48h.
	singleTransient, _ := json.Marshal(map[string]any{
		"failures": []map[string]any{{"id": glintsID, "permanent": false}},
	})
	for range 2 {
		if _, err := actions.ApplyVacancyHydrations(client.Context(), nil, []actions.HydrationFailure{{ID: glintsID, Permanent: false}}); err != nil {
			t.Fatalf("record transient attempt: %v", err)
		}
	}
	_ = singleTransient
	client.Travel(48 * time.Hour)
	after48h, err := actions.ListUnhydratedVacancies(client.Context(), 10)
	if err != nil {
		t.Fatalf("list after 48h: %v", err)
	}
	for _, c := range after48h {
		if c.ID == deallsID || c.ID == glintsID {
			t.Fatalf("expected retired items to stay excluded after 48h, saw %+v", c)
		}
	}
}

func TestReScrapeAndCrossSourceDedupePreserveAndEnrichRichFields(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	today := time.Now().UTC().Format("2006-01-02")
	longDesc := strings.Repeat("Build resilient backend services with Go, PostgreSQL, and clean automated testing. ", 6)
	richURL := "https://id.jobstreet.com/id/job/js-rich-1"
	richSalary := "Rp 18.000.000 - Rp 25.000.000/bulan"
	email := "hr@richcorp.id"

	if _, err := actions.UpsertNormalizedVacancies(ctx, []scraper.NormalizedVacancy{
		{
			Title:          "Backend Engineer",
			Company:        "RichCorp",
			Location:       "Jakarta, Indonesia",
			WorkplaceType:  models.WorkplaceHybrid,
			Salary:         richSalary,
			Description:    &longDesc,
			Requirements:   []string{"Minimal 3 tahun pengalaman Go"},
			Tags:           []string{"Go", "PostgreSQL"},
			ApplyEmail:     &email,
			PostedAt:       &today,
			SourceProvider: "jobstreet",
			ExternalID:     "js-rich-1",
			RawURL:         &richURL,
		},
	}); err != nil {
		t.Fatalf("seed rich vacancy: %v", err)
	}

	// Re-scrape with a short teaser and default Competitive salary must preserve hydrated rich fields.
	shortTeaser := "Short teaser from list page."
	if _, err := actions.UpsertNormalizedVacancies(ctx, []scraper.NormalizedVacancy{
		{
			Title:          "Backend Engineer",
			Company:        "RichCorp",
			Location:       "Jakarta, Indonesia",
			Salary:         "Competitive",
			Description:    &shortTeaser,
			PostedAt:       &today,
			SourceProvider: "jobstreet",
			ExternalID:     "js-rich-1",
			RawURL:         &richURL,
		},
	}); err != nil {
		t.Fatalf("re-upsert teaser: %v", err)
	}

	reloaded, err := model.Query[models.Vacancy]().WhereEq("external_id", "js-rich-1").First(ctx)
	if err != nil {
		t.Fatalf("reload rich vacancy: %v", err)
	}
	if reloaded.Description == nil || !strings.Contains(*reloaded.Description, "resilient backend services") {
		t.Fatalf("expected hydrated description preserved, got %v", reloaded.Description)
	}
	if len(reloaded.Requirements.V) == 0 || reloaded.SalaryMin == nil || reloaded.ApplyEmail == nil || *reloaded.ApplyEmail != email {
		t.Fatalf("expected requirements, salary_min, and apply_email preserved, got req=%v min=%v email=%v", reloaded.Requirements.V, reloaded.SalaryMin, reloaded.ApplyEmail)
	}
	if reloaded.WorkplaceType != models.WorkplaceHybrid {
		t.Fatalf("expected Hybrid workplace preserved, got %q", reloaded.WorkplaceType)
	}

	// Cross-source collision: seed skeleton first, then ingest richer duplicate from another provider.
	skeletonDesc := "Short listing snippet."
	skelURL := "https://glints.com/id/job/sk-1"
	if _, err := actions.UpsertNormalizedVacancies(ctx, []scraper.NormalizedVacancy{
		{
			Title:          "Product Analyst",
			Company:        "SkelCo",
			Location:       "Bandung, Indonesia",
			Description:    &skeletonDesc,
			PostedAt:       &today,
			SourceProvider: "glints",
			ExternalID:     "sk-1",
			RawURL:         &skelURL,
		},
	}); err != nil {
		t.Fatalf("seed skeleton vacancy: %v", err)
	}

	enrichedURL := "https://dealls.com/loker/pa-skelco"
	enrichedDesc := strings.Repeat("Analyze user funnels with SQL, cohorts, and weekly product experiments. ", 6)
	enrichedSalary := "Rp 12.000.000 - Rp 16.000.000/bulan"
	if _, err := actions.UpsertNormalizedVacancies(ctx, []scraper.NormalizedVacancy{
		{
			Title:          "Product Analyst",
			Company:        "SkelCo",
			Location:       "Bandung, Indonesia",
			Salary:         enrichedSalary,
			Description:    &enrichedDesc,
			Requirements:   []string{"Proficient in SQL and funnel analytics"},
			PostedAt:       &today,
			SourceProvider: "dealls",
			ExternalID:     "dl-rich-2",
			RawURL:         &enrichedURL,
		},
	}); err != nil {
		t.Fatalf("upsert richer cross-source posting: %v", err)
	}

	count, err := model.Query[models.Vacancy]().WhereEq("company", "SkelCo").Count(ctx)
	if err != nil || count != 1 {
		t.Fatalf("expected 1 deduplicated SkelCo row, got %d (err=%v)", count, err)
	}
	skelRow, err := model.Query[models.Vacancy]().WhereEq("company", "SkelCo").First(ctx)
	if err != nil {
		t.Fatalf("load SkelCo row: %v", err)
	}
	if skelRow.Description == nil || !strings.Contains(*skelRow.Description, "user funnels") || skelRow.SalaryMin == nil || len(skelRow.Requirements.V) == 0 {
		t.Fatalf("expected skeleton row enriched by richer cross-source posting, got desc=%v min=%v req=%v", skelRow.Description, skelRow.SalaryMin, skelRow.Requirements.V)
	}
}

func TestHydrationTeaserQueueShortBackoffBackfillAndOversize413(t *testing.T) {
	const secret = "test-scraper-secret"
	client := tests.New(t, laraveltest.Env(map[string]string{
		"SCRAPER_WEBHOOK_SECRET": secret,
	}))
	client.Freeze()
	ctx := client.Context()

	today := date.Now(ctx).UTC().Format("2006-01-02")
	teaserText := "Cari kasir outlet shift pagi dan malam di Surabaya."
	teaserURL := "https://id.jobstreet.com/id/job/teaser-1"
	if _, err := actions.UpsertNormalizedVacancies(ctx, []scraper.NormalizedVacancy{
		{
			Title:          "Kasir Outlet",
			Company:        "Warung Kopi",
			Location:       "Surabaya, Indonesia",
			Description:    &teaserText,
			PostedAt:       &today,
			SourceProvider: "jobstreet",
			ExternalID:     "teaser-1",
			RawURL:         &teaserURL,
		},
	}); err != nil {
		t.Fatalf("seed teaser vacancy: %v", err)
	}

	candidates, err := actions.ListUnhydratedVacancies(ctx, 10)
	if err != nil {
		t.Fatalf("list unhydrated teasers: %v", err)
	}
	if len(candidates) != 1 || candidates[0].ExternalID != "teaser-1" {
		t.Fatalf("expected short teaser row queued for hydration, got %+v", candidates)
	}

	// Short <20 rune response must back off transiently instead of retiring permanently on attempt 1.
	if _, err := actions.ApplyVacancyHydrations(ctx, []actions.HydrationUpdate{
		{ID: candidates[0].ID, Description: "<p>Too short</p>"},
	}, nil); err != nil {
		t.Fatalf("apply short hydration: %v", err)
	}
	afterShort, err := model.Find[models.Vacancy](ctx, candidates[0].ID)
	if err != nil {
		t.Fatalf("reload after short hydration: %v", err)
	}
	if afterShort.HydrationAttempts != 1 || afterShort.HydrationNextAt == nil {
		t.Fatalf("expected transient backoff attempt=1 with next_at, got attempts=%d next_at=%v", afterShort.HydrationAttempts, afterShort.HydrationNextAt)
	}

	// Valid hydration backfills numeric salary, dedupes requirements, and extracts email from cleaned text.
	if _, err := actions.ApplyVacancyHydrations(ctx, []actions.HydrationUpdate{
		{
			ID:           candidates[0].ID,
			Description:  "<p>Menangani kasir harian dan laporan penjualan. Gaji Rp 4.500.000 - Rp 5.500.000/bulan. Kirim ke rekrut@warungkopi.id</p>",
			Requirements: []string{"Minimal SMA/SMK", "minimal sma/smk", "Teliti menghitung kas"},
		},
	}, nil); err != nil {
		t.Fatalf("apply valid hydration: %v", err)
	}
	hydrated, err := model.Find[models.Vacancy](ctx, candidates[0].ID)
	if err != nil {
		t.Fatalf("reload hydrated teaser: %v", err)
	}
	if hydrated.SalaryMin == nil || *hydrated.SalaryMin != 4_500_000 {
		t.Fatalf("expected salary_min backfilled to 4500000, got %v", hydrated.SalaryMin)
	}
	if len(hydrated.Requirements.V) != 2 {
		t.Fatalf("expected deduped requirements len=2, got %+v", hydrated.Requirements.V)
	}
	if hydrated.ApplyEmail == nil || *hydrated.ApplyEmail != "rekrut@warungkopi.id" {
		t.Fatalf("expected apply_email extracted from cleaned text, got %v", hydrated.ApplyEmail)
	}

	// Oversized webhook body (>2 MiB) returns 413 instead of misleading 401/422.
	oversize := []byte(`{"vacancies":[{"title":"` + strings.Repeat("a", (2<<20)+1024) + `"}]}`)
	ts := strconv.FormatInt(date.Now(ctx).UTC().Unix(), 10)
	client.WithHeader("X-JobHub-Timestamp", ts).
		WithHeader("X-JobHub-Signature", scraper.SignWebhook(secret, ts, oversize)).
		PostBody("/api/v1/internal/scraper/webhook", "application/json", oversize).
		AssertStatus(http.StatusRequestEntityTooLarge)
}

func TestLeverListsSalaryAndAshbyHTMLCompensationDecoding(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	httpclienttest.New(client).
		Respond("api.lever.co/v0/postings/rich-lever*", httpclienttest.JSON([]map[string]any{
			{
				"id":               "lev-rich-1",
				"text":             "Senior Backend Engineer",
				"hostedUrl":        "https://jobs.lever.co/rich-lever/lev-rich-1",
				"workplaceType":    "remote",
				"descriptionPlain": "Own core payments infrastructure.",
				"lists": []map[string]any{
					{
						"text":    "Requirements",
						"content": "<li>5+ years experience with Go and PostgreSQL</li><li>Strong distributed systems fundamentals</li>",
					},
				},
				"salaryRange": map[string]any{
					"min":      90000,
					"max":      120000,
					"currency": "USD",
					"interval": "per-year-salary",
				},
				"categories": map[string]any{
					"allLocations": []string{"Singapore", "Jakarta"},
					"team":         "Platform",
					"commitment":   "Full-time",
				},
			},
		})).
		Respond("api.ashbyhq.com/posting-api/job-board/rich-ashby*", httpclienttest.JSON(map[string]any{
			"jobs": []map[string]any{
				{
					"id":              "ash-rich-1",
					"title":           "Product Designer",
					"location":        "Remote",
					"workplaceType":   "Remote",
					"employmentType":  "FullTime",
					"descriptionHtml": "<p>Shape our design system.</p><h3>Qualifications</h3><ul><li>3+ years designing Figma component libraries</li></ul>",
					"jobUrl":          "https://jobs.ashbyhq.com/rich-ashby/ash-rich-1",
					"team":            "Design",
					"compensation": map[string]any{
						"compensationTierSummary": "$80k - $100k/yr",
					},
				},
			},
		}))

	cfg := services.ScraperConfig{Timeout: 5 * time.Second}
	levItems, err := scraper.FetchSourceVacancies(ctx, cfg, models.VacancySource{
		Provider: models.ScraperProviderLever, BoardSlug: "rich-lever", CompanyName: "RichLever",
	})
	if err != nil || len(levItems) != 1 {
		t.Fatalf("expected 1 lever item, got len=%d err=%v", len(levItems), err)
	}
	if len(levItems[0].Requirements) < 2 || levItems[0].SalaryMin == nil || *levItems[0].SalaryMin != 90000 {
		t.Fatalf("expected lever requirements and salaryRange decoded, got req=%+v min=%v", levItems[0].Requirements, levItems[0].SalaryMin)
	}

	ashItems, err := scraper.FetchSourceVacancies(ctx, cfg, models.VacancySource{
		Provider: models.ScraperProviderAshby, BoardSlug: "rich-ashby", CompanyName: "RichAshby",
	})
	if err != nil || len(ashItems) != 1 {
		t.Fatalf("expected 1 ashby item, got len=%d err=%v", len(ashItems), err)
	}
	if len(ashItems[0].Requirements) == 0 || ashItems[0].SalaryMin == nil || *ashItems[0].SalaryMin != 80000 {
		t.Fatalf("expected ashby HTML requirements and compensation decoded, got req=%+v min=%v", ashItems[0].Requirements, ashItems[0].SalaryMin)
	}
}
