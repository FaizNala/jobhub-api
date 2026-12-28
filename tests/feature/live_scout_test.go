package feature_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/actions"
	"app/app/ai"
	"app/app/scraper"
	"app/database/factories"
	"app/models"
	"app/services"
	"app/tests"
)

func TestSyncDueScrapeTargetsSkipsNonRemoteCountryWhenSerpAPIEmpty(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	cfg := services.From(ctx)
	cfg.Scraper.SerpAPIKey = ""

	cc := "ID"
	wp := models.WorkplaceOnSite
	if err := actions.RecordScrapeDemand(ctx, actions.ScrapeDemandInput{
		Query:         "backend engineer",
		Location:      "Jakarta",
		CountryCode:   &cc,
		WorkplaceType: wp,
		Category:      "tech",
	}); err != nil {
		t.Fatalf("record demand: %v", err)
	}

	// Also ensure ID + Remote targets remain untouched for jobhub-scraper when SerpAPI is empty.
	remoteWP := models.WorkplaceRemote
	if err := actions.RecordScrapeDemand(ctx, actions.ScrapeDemandInput{
		Query:         "product designer",
		Location:      "Indonesia",
		CountryCode:   &cc,
		WorkplaceType: remoteWP,
		Category:      "design",
	}); err != nil {
		t.Fatalf("record ID remote demand: %v", err)
	}
	// Global Remote target SHOULD be processed by Go Remotive sync.
	if err := actions.RecordScrapeDemand(ctx, actions.ScrapeDemandInput{
		Query:         "definitelynoresultsxyz99",
		Location:      "Worldwide",
		CountryCode:   nil,
		WorkplaceType: remoteWP,
		Category:      "tech",
	}); err != nil {
		t.Fatalf("record global remote demand: %v", err)
	}

	summary, err := actions.SyncDueScrapeTargets(ctx, 10)
	if err != nil {
		t.Fatalf("sync due targets: %v", err)
	}
	if summary.TargetsProcessed != 1 {
		t.Fatalf("expected only global remote target processed when SerpAPI empty, got processed=%d", summary.TargetsProcessed)
	}

	for _, q := range []string{"backend engineer", "product designer"} {
		target, err := model.Query[models.ScrapeTarget]().WhereEq("query", q).First(ctx)
		if err != nil {
			t.Fatalf("load target %q: %v", q, err)
		}
		if target.LastSyncedAt != nil {
			t.Fatalf("expected last_synced_at for %q to remain nil, got %v", q, target.LastSyncedAt)
		}
	}
}

func TestUpsertNormalizedVacanciesProtectsHydratedDetailsAndReturnsIDs(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	richDesc := "Build resilient distributed Go services with PostgreSQL, Redis, and Kubernetes across Southeast Asia."
	richReqs := []string{"3+ years Go", "PostgreSQL internals"}
	count, ids, err := actions.UpsertNormalizedVacanciesWithIDs(ctx, []scraper.NormalizedVacancy{
		{
			Title:          "Backend Engineer",
			Company:        "Nusantara Pay",
			Location:       "Jakarta, Indonesia",
			WorkplaceType:  models.WorkplaceHybrid,
			EmploymentType: models.EmploymentFullTime,
			SourceProvider: "kalibrr",
			ExternalID:     "hyd-100",
			Description:    &richDesc,
			Requirements:   richReqs,
			CountryCode:    strPtr("ID"),
		},
	})
	if err != nil || count != 1 || len(ids) != 1 {
		t.Fatalf("initial upsert failed: count=%d ids=%v err=%v", count, ids, err)
	}

	// Simulate a concurrent live scout payload arriving with empty description/requirements.
	count2, ids2, err := actions.UpsertNormalizedVacanciesWithIDs(ctx, []scraper.NormalizedVacancy{
		{
			Title:          "Backend Engineer",
			Company:        "Nusantara Pay",
			Location:       "Jakarta, Indonesia",
			WorkplaceType:  models.WorkplaceHybrid,
			EmploymentType: models.EmploymentFullTime,
			SourceProvider: "kalibrr",
			ExternalID:     "hyd-100",
			Description:    nil,
			Requirements:   nil,
			CountryCode:    strPtr("ID"),
		},
	})
	if err != nil || count2 != 1 || len(ids2) != 1 || ids2[0] != ids[0] {
		t.Fatalf("second upsert failed: count=%d ids=%v err=%v", count2, ids2, err)
	}

	row, err := model.Find[models.Vacancy](ctx, ids[0])
	if err != nil {
		t.Fatalf("reload vacancy: %v", err)
	}
	if row.Description == nil || *row.Description != richDesc {
		t.Fatalf("expected hydrated description preserved, got %v", row.Description)
	}
	if len(row.Requirements.V) != 2 {
		t.Fatalf("expected hydrated requirements preserved, got %v", row.Requirements.V)
	}
}

func TestListHunterMessagesRefreshesEmbeddedJobSnapshots(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	_, userID := registerUserForTest(client, "hunter-refresh@example.com")
	user, err := model.Find[models.User](ctx, userID)
	if err != nil {
		t.Fatalf("find user: %v", err)
	}

	vac, err := factories.Vacancy.Create(ctx, func(v *models.Vacancy) {
		v.Title = "Data Engineer"
		v.Company = "Kopi Tech"
		v.Description = nil
		v.Requirements = db.NewJSON([]string{})
	})
	if err != nil {
		t.Fatalf("create vacancy: %v", err)
	}

	session, err := actions.CreateHunterSession(ctx, &user, "Data Hunt")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	msg := models.HunterMessage{
		SessionID:        session.ID,
		Role:             models.HunterRoleAgent,
		Content:          "Found 1 role.",
		Steps:            db.NewJSON([]models.HunterStatusStep{}),
		Jobs:             db.NewJSON([]models.Vacancy{vac}),
		SuggestedPrompts: db.NewJSON([]string{}),
	}
	if err := model.Create(ctx, &msg); err != nil {
		t.Fatalf("create message: %v", err)
	}

	hydratedDesc := "Design ETL pipelines with Airflow, dbt, and BigQuery for analytics."
	if _, err := db.Table("vacancies").WhereEq("id", vac.ID).Update(ctx, db.Values{
		"description":  hydratedDesc,
		"requirements": db.NewJSON([]string{"Airflow", "SQL"}),
	}); err != nil {
		t.Fatalf("hydrate vacancy: %v", err)
	}

	msgs, err := actions.ListHunterMessages(ctx, &user, session.ID)
	if err != nil {
		t.Fatalf("list hunter messages: %v", err)
	}
	if len(msgs) != 2 || len(msgs[1].Jobs.V) != 1 {
		t.Fatalf("expected 2 messages with 1 job snapshot, got %d", len(msgs))
	}
	got := msgs[1].Jobs.V[0]
	if got.Description == nil || *got.Description != hydratedDesc {
		t.Fatalf("expected refreshed description in chat history, got %v", got.Description)
	}
	if len(got.Requirements.V) != 2 {
		t.Fatalf("expected refreshed requirements in chat history, got %v", got.Requirements.V)
	}
}

func TestExecuteCVTailorBlocksUnhydratedVacancyWithoutChargingCredits(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	cfg := services.From(ctx)
	cfg.AI.APIKey = "test-key"
	cfg.Scraper.InternalURL = ""

	_, userID := registerUserForTest(client, "tailor-guard@example.com")
	user, err := model.Find[models.User](ctx, userID)
	if err != nil {
		t.Fatalf("find user: %v", err)
	}
	vac, err := factories.Vacancy.Create(ctx, func(v *models.Vacancy) {
		v.Title = "Senior Software Engineer"
		v.Company = "Silent Corp"
		v.SourceProvider = "kalibrr"
		rawURL := "https://www.kalibrr.com/jobs/pending-1"
		v.RawURL = &rawURL
		v.HydrationAttempts = 0
		v.Description = nil
		v.Requirements = db.NewJSON([]string{})
	})
	if err != nil {
		t.Fatalf("create vacancy: %v", err)
	}

	_, walletBefore, _ := actions.LoadBillingSnapshot(ctx, userID)
	_, err = actions.ExecuteCVTailor(ctx, &user, actions.TailorCVInput{
		VacancyID: vac.ID,
	})
	if err != actions.ErrTailorVacancyDetailsPending {
		t.Fatalf("expected ErrTailorVacancyDetailsPending, got %v", err)
	}

	// Permanent/manual vacancy without description returns distinct unavailable error.
	manualVac, err := factories.Vacancy.Create(ctx, func(v *models.Vacancy) {
		v.Title = "Manual Role"
		v.Company = "Local Corp"
		v.SourceProvider = "manual"
		v.RawURL = nil
		v.Description = nil
		v.Requirements = db.NewJSON([]string{})
	})
	if err != nil {
		t.Fatalf("create manual vacancy: %v", err)
	}
	_, err = actions.ExecuteCVTailor(ctx, &user, actions.TailorCVInput{
		VacancyID: manualVac.ID,
	})
	if err != actions.ErrTailorVacancyDetailsUnavailable {
		t.Fatalf("expected ErrTailorVacancyDetailsUnavailable, got %v", err)
	}

	_, walletAfter, _ := actions.LoadBillingSnapshot(ctx, userID)
	if walletBefore != nil && walletAfter != nil && walletBefore.AvailableMicroUSD != walletAfter.AvailableMicroUSD {
		t.Fatalf("expected 0 credits charged, before=%d after=%d", walletBefore.AvailableMicroUSD, walletAfter.AvailableMicroUSD)
	}
}

func TestScoutLiveVacanciesAndHydrateOnDemandHMACAndFailOpen(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	secret := "live-scout-secret"

	var sawScoutSig bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !scraper.VerifyWebhook(secret, r.Header.Get("X-JobHub-Timestamp"), r.Header.Get("X-JobHub-Signature"), body, time.Now().UTC()) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/internal/scout":
			sawScoutSig = true
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"status": "ok",
					"vacancies": []map[string]any{
						{
							"title":           "Go Engineer",
							"company":         "Garuda Cloud",
							"location":        "Jakarta, Indonesia",
							"workplace_type":  "Hybrid",
							"employment_type": "Full-time",
							"source_provider": "kalibrr",
							"external_id":     "live-999",
							"raw_url":         "https://www.kalibrr.com/jobs/live-999",
							"country_code":    "ID",
						},
					},
				},
			})
		case "/internal/hydrate-one":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"description":  "Build high-throughput Go microservices with PostgreSQL and gRPC.",
					"requirements": []string{"Go", "gRPC"},
					"permanent":    false,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := services.From(ctx)
	cfg.Scraper.InternalURL = srv.URL
	cfg.Scraper.WebhookSecret = secret

	outcome := actions.ScoutLiveVacancies(ctx, ai.HunterIntent{
		Keywords:      []string{"go", "engineer"},
		Location:      "Jakarta",
		WorkplaceType: models.WorkplaceHybrid,
	})
	if !sawScoutSig {
		t.Fatal("expected valid HMAC signature on /internal/scout")
	}
	if outcome.Status != "ok" || len(outcome.UpsertedIDs) != 1 {
		t.Fatalf("unexpected scout outcome: %+v", outcome)
	}

	vac, err := model.Find[models.Vacancy](ctx, outcome.UpsertedIDs[0])
	if err != nil {
		t.Fatalf("find scouted vacancy: %v", err)
	}
	refreshed, ok := actions.HydrateVacancyOnDemand(ctx, &vac)
	if !ok || refreshed == nil || refreshed.Description == nil || *refreshed.Description == "" {
		t.Fatalf("expected on-demand hydration to populate description, ok=%v refreshed=%+v", ok, refreshed)
	}

	// Verify fail-open when scraper returns 503.
	busySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer busySrv.Close()
	cfg.Scraper.InternalURL = busySrv.URL

	busyOut := actions.ScoutLiveVacancies(ctx, ai.HunterIntent{
		Keywords: []string{"rust"},
		Location: "Jakarta",
	})
	if busyOut.Status != "busy" {
		t.Fatalf("expected fail-open busy status, got %+v", busyOut)
	}

	// Verify 503 on hydrate-one does NOT increment attempts or set backoff.
	vacBusy, err := factories.Vacancy.Create(ctx, func(v *models.Vacancy) {
		v.SourceProvider = "kalibrr"
		u := "https://www.kalibrr.com/jobs/busy-1"
		v.RawURL = &u
		v.Description = nil
		v.Requirements = db.NewJSON([]string{})
		v.IsActive = true
	})
	if err != nil {
		t.Fatalf("create busy vacancy: %v", err)
	}
	_, _ = actions.HydrateVacancyOnDemand(ctx, &vacBusy)
	reloadedBusy, _ := model.Find[models.Vacancy](ctx, vacBusy.ID)
	if reloadedBusy.HydrationAttempts != 0 || reloadedBusy.HydrationNextAt != nil {
		t.Fatalf("expected 503 not to record hydration backoff, got attempts=%d next=%v", reloadedBusy.HydrationAttempts, reloadedBusy.HydrationNextAt)
	}

	// Verify permanent: true updates in-memory HydrationAttempts immediately.
	permSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"description": nil, "requirements": []string{}, "permanent": true},
		})
	}))
	defer permSrv.Close()
	cfg.Scraper.InternalURL = permSrv.URL
	vacPerm, _ := factories.Vacancy.Create(ctx, func(v *models.Vacancy) {
		v.SourceProvider = "kalibrr"
		u := "https://www.kalibrr.com/jobs/gone-404"
		v.RawURL = &u
		v.Description = nil
		v.Requirements = db.NewJSON([]string{})
		v.IsActive = true
	})
	actions.HydrateVacancyOnDemand(ctx, &vacPerm)
	if vacPerm.HydrationAttempts < 3 {
		t.Fatalf("expected permanent hydration failure to update in-memory attempts >= 3, got %d", vacPerm.HydrationAttempts)
	}

	// Verify future HydrationNextAt skips remote call.
	var calledBackoff bool
	backoffSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calledBackoff = true
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer backoffSrv.Close()
	cfg.Scraper.InternalURL = backoffSrv.URL
	future := time.Now().UTC().Add(time.Hour)
	vacBackoff, _ := factories.Vacancy.Create(ctx, func(v *models.Vacancy) {
		v.SourceProvider = "kalibrr"
		u := "https://www.kalibrr.com/jobs/backoff-1"
		v.RawURL = &u
		v.Description = nil
		v.Requirements = db.NewJSON([]string{})
		v.HydrationNextAt = &future
		v.IsActive = true
	})
	actions.HydrateVacancyOnDemand(ctx, &vacBackoff)
	if calledBackoff {
		t.Fatal("expected HydrateVacancyOnDemand to skip vacancy with future HydrationNextAt")
	}

	// Verify HTTP 500 records transient failure backoff.
	vacFail, _ := factories.Vacancy.Create(ctx, func(v *models.Vacancy) {
		v.SourceProvider = "kalibrr"
		u := "https://www.kalibrr.com/jobs/fail-500"
		v.RawURL = &u
		v.Description = nil
		v.Requirements = db.NewJSON([]string{})
		v.IsActive = true
	})
	actions.HydrateVacancyOnDemand(ctx, &vacFail)
	reloadedFail, _ := model.Find[models.Vacancy](ctx, vacFail.ID)
	if reloadedFail.HydrationAttempts != 1 || reloadedFail.HydrationNextAt == nil {
		t.Fatalf("expected 500 to record transient backoff, got attempts=%d next=%v", reloadedFail.HydrationAttempts, reloadedFail.HydrationNextAt)
	}

	// Verify genuinely short UMKM description (20-279 chars, 0 reqs) stops re-hydration loop.
	shortVac, _ := factories.Vacancy.Create(ctx, func(v *models.Vacancy) {
		v.SourceProvider = "kalibrr"
		u := "https://www.kalibrr.com/jobs/short-umkm"
		v.RawURL = &u
		v.Description = nil
		v.Requirements = db.NewJSON([]string{})
		v.IsActive = true
	})
	res, err := actions.ApplyVacancyHydrations(ctx, []actions.HydrationUpdate{{
		ID:          shortVac.ID,
		Description: "Dicari kasir cafe area Tebet Jakarta Selatan. Jam kerja shift, gaji pokok plus bonus.",
	}}, nil)
	if err != nil || res.Hydrated != 1 {
		t.Fatalf("expected short hydration saved, res=%+v err=%v", res, err)
	}
	reloadedShort, _ := model.Find[models.Vacancy](ctx, shortVac.ID)
	if reloadedShort.HydrationAttempts < 3 {
		t.Fatalf("expected short hydrated listing marked exhausted to stop loop, got attempts=%d", reloadedShort.HydrationAttempts)
	}
}

func TestHunterSearchStrictCityAndGlobalRemoteLocations(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	for i := range 4 {
		_, err := factories.Vacancy.Create(ctx, func(v *models.Vacancy) {
			v.Title = "Backend Engineer Remote"
			v.Company = "Global Corp"
			v.Location = "Worldwide"
			v.WorkplaceType = models.WorkplaceRemote
			v.CountryCode = nil
			v.Category = "tech"
			v.Tags = db.NewJSON([]string{"Backend", "Go"})
			ext := "global-rem-" + string(rune('a'+i))
			v.ExternalID = &ext
			v.IsActive = true
		})
		if err != nil {
			t.Fatalf("seed global remote vacancy: %v", err)
		}
	}

	// Surabaya search with empty WorkplaceType must NOT count Global Remote jobs in StrictCount.
	resCity, err := actions.SearchHunterVacanciesDetailed(ctx, ai.HunterIntent{
		Keywords: []string{"backend", "engineer"},
		Location: "Surabaya",
		Category: "tech",
	}, nil)
	if err != nil {
		t.Fatalf("city search failed: %v", err)
	}
	if resCity.StrictCount != 0 {
		t.Fatalf("expected StrictCount=0 for Surabaya with only global remote rows, got %d", resCity.StrictCount)
	}

	// Worldwide/Global location must bypass location ILIKE and return global remote rows strictly.
	resGlobal, err := actions.SearchHunterVacanciesDetailed(ctx, ai.HunterIntent{
		Keywords:      []string{"backend", "engineer"},
		Location:      "Global",
		WorkplaceType: models.WorkplaceRemote,
		Category:      "tech",
	}, nil)
	if err != nil {
		t.Fatalf("global search failed: %v", err)
	}
	if resGlobal.StrictCount == 0 || resGlobal.Relaxed {
		t.Fatalf("expected strict global remote hits without relaxing, got %+v", resGlobal)
	}

	// On-site Jakarta row must NOT match Worldwide/Anywhere when WorkplaceType is empty.
	_, err = factories.Vacancy.Create(ctx, func(v *models.Vacancy) {
		v.Title = "Backend Engineer Jakarta"
		v.Company = "JKT Tech"
		v.Location = "South Jakarta, Indonesia"
		v.WorkplaceType = models.WorkplaceOnSite
		v.CountryCode = strPtr("ID")
		v.Category = "tech"
		v.Tags = db.NewJSON([]string{"Backend", "Go"})
		ext := "jkt-onsite-1"
		v.ExternalID = &ext
		v.IsActive = true
	})
	if err != nil {
		t.Fatalf("seed onsite jakarta: %v", err)
	}
	resAny, err := actions.SearchHunterVacanciesDetailed(ctx, ai.HunterIntent{
		Keywords: []string{"backend", "engineer"},
		Location: "Anywhere",
		Category: "tech",
	}, nil)
	if err != nil {
		t.Fatalf("anywhere search failed: %v", err)
	}
	for _, v := range resAny.Vacancies {
		if v.WorkplaceType != models.WorkplaceRemote || v.CountryCode != nil {
			t.Fatalf("expected Anywhere search to return only global remote rows, got %+v", v)
		}
	}

	// Bilingual city search: "Jakarta Selatan" matches "South Jakarta, Indonesia" strictly.
	resJaksel, err := actions.SearchHunterVacanciesDetailed(ctx, ai.HunterIntent{
		Keywords: []string{"backend", "engineer"},
		Location: "Jakarta Selatan",
		Category: "tech",
	}, nil)
	if err != nil {
		t.Fatalf("jaksel search failed: %v", err)
	}
	if resJaksel.StrictCount != 1 || resJaksel.Vacancies[0].Company != "JKT Tech" {
		t.Fatalf("expected strict match for South Jakarta via Jakarta Selatan, got %+v", resJaksel)
	}

	// Alias search: "Jogja" matches "Yogyakarta, Indonesia" strictly including boostIDs.
	yogya, err := factories.Vacancy.Create(ctx, func(v *models.Vacancy) {
		v.Title = "Barista Specialty"
		v.Company = "Kopi Jogja"
		v.Location = "Yogyakarta, Indonesia"
		v.WorkplaceType = models.WorkplaceOnSite
		v.CountryCode = strPtr("ID")
		v.Category = "general"
		ext := "yogya-barista-1"
		v.ExternalID = &ext
		v.IsActive = true
	})
	if err != nil {
		t.Fatalf("seed yogya: %v", err)
	}
	resJogja, err := actions.SearchHunterVacanciesDetailed(ctx, ai.HunterIntent{
		Keywords: []string{"barista"},
		Location: "Jogja",
	}, []int64{yogya.ID})
	if err != nil {
		t.Fatalf("jogja search failed: %v", err)
	}
	if resJogja.StrictCount != 1 || resJogja.Vacancies[0].ID != yogya.ID {
		t.Fatalf("expected strict match for Yogyakarta via Jogja, got %+v", resJogja)
	}
}

func TestOnboardingGlobalLocationNormalizationAndCityScopedCVDemand(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	cfg := services.From(ctx)
	cfg.Scraper.SerpAPIKey = ""

	if err := actions.RecordScrapeDemand(ctx, actions.ScrapeDemandInput{
		Query:         "devopsonboardingxyz99",
		Location:      "Remote / Worldwide",
		WorkplaceType: "",
		Category:      "tech",
	}); err != nil {
		t.Fatalf("record onboarding remote demand: %v", err)
	}
	row, err := model.Query[models.ScrapeTarget]().WhereEq("query", "devopsonboardingxyz99").First(ctx)
	if err != nil {
		t.Fatalf("find normalized target: %v", err)
	}
	if row.Location != "Worldwide" || row.CountryCode != nil {
		t.Fatalf("expected Remote / Worldwide normalized to Worldwide with nil country_code, got loc=%q cc=%v", row.Location, row.CountryCode)
	}

	// SyncDueScrapeTargets should pick up normalized global target even with empty workplace_type.
	summary, err := actions.SyncDueScrapeTargets(ctx, 10)
	if err != nil {
		t.Fatalf("sync due targets: %v", err)
	}
	if summary.TargetsProcessed < 1 {
		t.Fatalf("expected normalized Worldwide target processed by Go sync, got %+v", summary)
	}

	// Two active users with the same role in Jakarta vs Surabaya must register distinct city targets.
	_, u1 := registerUserForTest(client, "cv-jkt@example.com")
	_, u2 := registerUserForTest(client, "cv-sby@example.com")
	seedCityUser := func(uid int64, city string) {
		p := models.CandidateProfile{
			UserID:   uid,
			FullName: "Candidate " + city,
			Location: city,
			Preferences: func() *db.JSON[models.JobPreferences] {
				j := db.NewJSON(models.JobPreferences{
					TargetRoles:     []string{"Unique Regional Role"},
					TargetLocations: []string{city},
				})
				return &j
			}(),
		}
		if err := model.Create(ctx, &p); err != nil {
			t.Fatalf("create profile %s: %v", city, err)
		}
		doc := models.CVDocument{
			UserID:            uid,
			Kind:              models.CVKindBase,
			Title:             "Primary CV",
			TargetRole:        "Unique Regional Role",
			IsPrimary:         true,
			IncludeInMatching: true,
			TemplateID:        models.TemplateClassicATS,
			Version:           1,
			Skills:            db.NewJSON([]string{}),
			HardSkills:        db.NewJSON([]string{}),
			SoftSkills:        db.NewJSON([]string{}),
			Experiences:       db.NewJSON([]models.WorkExperience{}),
			Projects:          db.NewJSON([]models.ProjectItem{}),
			Organizations:     db.NewJSON([]models.OrganizationItem{}),
			Education:         db.NewJSON([]models.EducationItem{}),
			Certifications:    db.NewJSON([]models.CertificationItem{}),
		}
		if err := model.Create(ctx, &doc); err != nil {
			t.Fatalf("create cv doc %s: %v", city, err)
		}
	}
	seedCityUser(u1, "Jakarta")
	seedCityUser(u2, "Surabaya")
	if _, err := actions.SyncActiveCVScrapeDemand(ctx); err != nil {
		t.Fatalf("sync active cv demand: %v", err)
	}
	targets, err := model.Query[models.ScrapeTarget]().WhereEq("query", "unique regional role").Get(ctx)
	if err != nil {
		t.Fatalf("list city targets: %v", err)
	}
	if len(targets) < 2 {
		t.Fatalf("expected distinct Jakarta and Surabaya scrape targets, got %d (%+v)", len(targets), targets)
	}

	// On-Site / empty-location target must NOT be swallowed by Go Remotive sync when SerpAPI is empty.
	if err := actions.RecordScrapeDemand(ctx, actions.ScrapeDemandInput{
		Query:         "kasirumkmempty99",
		Location:      "",
		WorkplaceType: models.WorkplaceOnSite,
		Category:      "general",
	}); err != nil {
		t.Fatalf("record empty-location onsite demand: %v", err)
	}
	if _, err := actions.SyncDueScrapeTargets(ctx, 20); err != nil {
		t.Fatalf("re-run sync due targets: %v", err)
	}
	onsiteRow, err := model.Query[models.ScrapeTarget]().WhereEq("query", "kasirumkmempty99").First(ctx)
	if err != nil {
		t.Fatalf("find onsite row: %v", err)
	}
	if onsiteRow.LastSyncedAt != nil {
		t.Fatalf("expected empty-location On-Site target left for jobhub-scraper, got last_synced_at=%v", onsiteRow.LastSyncedAt)
	}

	// Authenticated Explore filtered by cv_document_id must still respect profile country (ID) and exclude foreign On-Site roles.
	tok, uid := registerUserForTest(client, "explore-cc@example.com")
	seedCityUser(uid, "Jakarta")
	doc, err := model.Query[models.CVDocument]().WhereEq("user_id", uid).First(ctx)
	if err != nil {
		t.Fatalf("find cv doc: %v", err)
	}
	idVac, _ := factories.Vacancy.Create(ctx, func(v *models.Vacancy) {
		v.Title = "ExploreIDRole99"
		v.Company = "Lokal Corp"
		v.Location = "Jakarta, Indonesia"
		v.WorkplaceType = models.WorkplaceOnSite
		v.CountryCode = strPtr("ID")
		ext := "exp-id-99"
		v.ExternalID = &ext
		v.IsActive = true
	})
	usVac, _ := factories.Vacancy.Create(ctx, func(v *models.Vacancy) {
		v.Title = "ExploreUSRole99"
		v.Company = "Foreign Corp"
		v.Location = "San Francisco, USA"
		v.WorkplaceType = models.WorkplaceOnSite
		v.CountryCode = strPtr("US")
		ext := "exp-us-99"
		v.ExternalID = &ext
		v.IsActive = true
	})
	resp := client.WithToken(tok).GetJSON("/api/v1/vacancies?search=Explore&cv_document_id=" + strconv.FormatInt(doc.ID, 10)).AssertOK()
	body := resp.JSON[struct {
		Data []struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}]()
	sawID := false
	for _, row := range body.Data {
		if row.ID == usVac.ID {
			t.Fatalf("did not expect foreign On-Site vacancy %d in ID user's CV-filtered Explore", usVac.ID)
		}
		if row.ID == idVac.ID {
			sawID = true
		}
	}
	if !sawID {
		t.Fatalf("expected ID vacancy %d in CV-filtered Explore, got %+v", idVac.ID, body.Data)
	}
}

func strPtr(s string) *string { return &s }
