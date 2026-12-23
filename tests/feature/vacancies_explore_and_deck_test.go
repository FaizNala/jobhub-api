package feature_test

import (
	"fmt"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/actions"
	"app/database/factories"
	"app/models"
	"app/tests"
)

func TestExplorePureSQLPaginationNullsLastAndFullText(t *testing.T) {
	client := tests.New(t)
	now := time.Now().UTC()

	// Seed 2 vacancies with NULL posted_at_ts and 105 with valid descending timestamps.
	for i := 0; i < 2; i++ {
		client.Create(factories.Vacancy, func(v *models.Vacancy) {
			v.Title = fmt.Sprintf("Undated Role %d", i)
			v.PostedAt = nil
			v.PostedAtTS = nil
			v.IsActive = true
		})
	}
	for i := 0; i < 105; i++ {
		ts := now.Add(-time.Duration(i) * time.Minute)
		title := fmt.Sprintf("Platform Engineer %d", i)
		if i == 50 {
			title = "Staff Kubernetes Architect"
		}
		client.Create(factories.Vacancy, func(v *models.Vacancy) {
			v.Title = title
			v.PostedAtTS = &ts
			v.IsActive = true
		})
	}

	// Dated rows come before NULL rows (DESC NULLS LAST).
	page1 := client.GetJSON("/api/v1/vacancies?limit=5&offset=0").
		AssertOK().
		AssertJSONCount("data", 5)
	type listEnv struct {
		Data []models.Vacancy `json:"data"`
	}
	items1 := page1.JSON[listEnv]().Data
	if items1[0].PostedAtTS == nil {
		t.Fatalf("expected newest dated row first, got NULL posted_at_ts: %+v", items1[0])
	}

	// Offset beyond old 100-item hardcode returns remaining 7 rows (5 dated + 2 NULL).
	client.GetJSON("/api/v1/vacancies?limit=20&offset=100").
		AssertOK().
		AssertJSONCount("data", 7)

	// FullText GIN search finds Kubernetes match cleanly.
	client.GetJSON("/api/v1/vacancies?search=kubernetes").
		AssertOK().
		AssertJSONCount("data", 1).
		AssertJSONPath("data.0.title", "Staff Kubernetes Architect")
}

func TestDailyDeckMultiCVExploreMatchMetaAndStopWords(t *testing.T) {
	client := tests.New(t)
	client.GetJSON("/api/v1/vacancies/daily-deck").AssertUnauthorized()

	proToken, proID := registerUserForTest(client, "deck-pro@example.com")
	freeToken, _ := registerUserForTest(client, "deck-free@example.com")
	otherToken, _ := registerUserForTest(client, "deck-other@example.com")
	promoteUserToPro(t, client, proID, time.Now().UTC().AddDate(0, 1, 0))

	client.WithToken(proToken).PutJSON("/api/v1/cv/profile", map[string]any{
		"location": "Jakarta, Indonesia",
		"preferences": map[string]any{
			"target_locations": []string{"Indonesia"},
			"salary_currency":  "IDR",
			"salary_period":    "monthly",
		},
	}).AssertOK()

	type docEnv struct {
		Data models.CVDocument `json:"data"`
	}
	sweCV := client.WithToken(proToken).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":                    "Software Engineer CV",
		"target_role":              "Software Engineer",
		"headline":                 "Go Backend Engineer",
		"hard_skills":              []string{"Go", "PostgreSQL", "Docker"},
		"salary_min_override":      12_000_000,
		"workplace_types_override": []string{models.WorkplaceRemote},
		"include_in_matching":      true,
	}).AssertCreated().JSON[docEnv]().Data

	baristaCV := client.WithToken(proToken).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":                    "Barista CV",
		"target_role":              "Barista",
		"headline":                 "Specialty Coffee Barista",
		"hard_skills":              []string{"Espresso", "Latte Art", "V60"},
		"salary_min_override":      4_000_000,
		"workplace_types_override": []string{models.WorkplaceOnSite},
		"include_in_matching":      true,
	}).AssertCreated().JSON[docEnv]().Data

	// Free user has filler words in skills/role to verify stop-words do not cause false matches.
	client.WithToken(freeToken).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Generalist CV",
		"target_role": "Specialist",
		"hard_skills": []string{"and", "for", "di", "pt"},
	}).AssertCreated()

	ccID := "ID"
	currIDR := "IDR"
	periodMo := "monthly"
	sweMin := int64(15_000_000)
	baristaMin := int64(5_000_000)
	now := time.Now().UTC()

	sweJob := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Senior Go Software Engineer"
		v.Company = "Flip"
		v.Category = "tech"
		v.WorkplaceType = models.WorkplaceRemote
		v.CountryCode = &ccID
		v.Tags = db.NewJSON([]string{"Go", "PostgreSQL"})
		v.SalaryMin = &sweMin
		v.SalaryCurrency = &currIDR
		v.SalaryPeriod = &periodMo
		v.PostedAtTS = &now
	})
	trackedSweJob := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Go Software Engineer (Tracked)"
		v.Company = "Xendit"
		v.Category = "tech"
		v.WorkplaceType = models.WorkplaceRemote
		v.CountryCode = &ccID
		v.Tags = db.NewJSON([]string{"Go"})
		v.PostedAtTS = &now
	})
	baristaJob := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Head Barista di PT Kopi"
		v.Company = "Fore Coffee"
		v.Category = "general"
		v.WorkplaceType = models.WorkplaceOnSite
		v.CountryCode = &ccID
		v.Tags = db.NewJSON([]string{"Espresso", "Latte Art"})
		v.SalaryMin = &baristaMin
		v.SalaryCurrency = &currIDR
		v.SalaryPeriod = &periodMo
		v.PostedAtTS = &now
	})

	// Track one SWE job -> Daily Deck excludes it by default.
	client.WithToken(proToken).PostJSON("/api/v1/pipeline", map[string]any{
		"vacancy_id": trackedSweJob.ID,
		"stage":      models.StageShortlisted,
	}).AssertCreated()

	// Explore IDOR guard on cv_document_id returns 404.
	client.WithToken(otherToken).GetJSON(fmt.Sprintf("/api/v1/vacancies?cv_document_id=%d", baristaCV.ID)).AssertNotFound()

	// Explore with ?cv_document_id=<baristaCV> applies On-Site override and annotates match_meta.
	exploreRes := client.WithToken(proToken).GetJSON(fmt.Sprintf("/api/v1/vacancies?cv_document_id=%d", baristaCV.ID)).
		AssertOK().
		AssertJSONCount("data", 1).
		AssertJSONPath("data.0.id", int(baristaJob.ID)).
		AssertJSONPath("data.0.match_meta.matched_cv_id", int(baristaCV.ID)).
		AssertJSONPath("data.0.match_meta.is_fallback", false)
	_ = exploreRes

	// Pro Daily Deck includes both SWE and Barista, excludes tracked job, and reports multi_cv_enabled = true.
	type deckEnv struct {
		Data actions.DailyDeckResult `json:"data"`
	}
	proDeck := client.WithToken(proToken).GetJSON("/api/v1/vacancies/daily-deck?limit=10").
		AssertOK().
		AssertJSONPath("data.multi_cv_enabled", true).
		JSON[deckEnv]().Data

	var sawSwe, sawBarista, sawTracked bool
	for _, item := range proDeck.Items {
		if item.ID == trackedSweJob.ID {
			sawTracked = true
		}
		if item.ID == sweJob.ID && item.MatchMeta != nil && item.MatchMeta.MatchedCVID != nil && *item.MatchMeta.MatchedCVID == sweCV.ID {
			sawSwe = true
			if item.MatchMeta.Score <= 0 || item.MatchMeta.Score > 100 {
				t.Fatalf("expected normalized 0-100 score, got %d", item.MatchMeta.Score)
			}
		}
		if item.ID == baristaJob.ID && item.MatchMeta != nil && item.MatchMeta.MatchedCVID != nil && *item.MatchMeta.MatchedCVID == baristaCV.ID {
			sawBarista = true
		}
	}
	if !sawSwe || !sawBarista || sawTracked {
		t.Fatalf("unexpected pro deck composition: sawSwe=%t sawBarista=%t sawTracked=%t items=%+v", sawSwe, sawBarista, sawTracked, proDeck.Items)
	}

	// Free deck runs single-CV mode with is_fallback = true and zero stop-word matched skills.
	freeDeck := client.WithToken(freeToken).GetJSON("/api/v1/vacancies/daily-deck?limit=10").
		AssertOK().
		AssertJSONPath("data.multi_cv_enabled", false).
		JSON[deckEnv]().Data
	for _, item := range freeDeck.Items {
		if item.ID == baristaJob.ID && item.MatchMeta != nil {
			if !item.MatchMeta.IsFallback {
				t.Fatalf("expected is_fallback=true on off-role match for free user")
			}
			if len(item.MatchMeta.MatchedSkills) > 0 {
				t.Fatalf("expected filler stop-words excluded from matched_skills, got %+v", item.MatchMeta.MatchedSkills)
			}
		}
	}
}

func TestSyncActiveCVScrapeDemandIncludesProSecondaryAndSkipsDowngraded(t *testing.T) {
	client := tests.New(t)
	proToken, proID := registerUserForTest(client, "demand-pro@example.com")
	downToken, downID := registerUserForTest(client, "demand-down@example.com")
	promoteUserToPro(t, client, proID, time.Now().UTC().AddDate(0, 1, 0))
	promoteUserToPro(t, client, downID, time.Now().UTC().AddDate(0, 1, 0))

	client.WithToken(proToken).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Primary SWE",
		"target_role": "Software Engineer",
	}).AssertCreated()
	client.WithToken(proToken).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":                    "Secondary Barista",
		"target_role":              "Barista",
		"workplace_types_override": []string{models.WorkplaceOnSite},
		"include_in_matching":      true,
	}).AssertCreated()

	client.WithToken(downToken).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Primary Designer",
		"target_role": "UI Designer",
	}).AssertCreated()
	client.WithToken(downToken).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":               "Secondary Chef",
		"target_role":         "Pastry Chef",
		"include_in_matching": true,
	}).AssertCreated()

	// Expire downID back to Free and clear prior targets so we verify SyncActiveCVScrapeDemand skips downgraded excess CVs.
	if _, err := db.Table("user_subscriptions").
		WhereEq("user_id", downID).
		Update(client.Context(), db.Values{"current_period_end": time.Now().UTC().Add(-time.Hour)}); err != nil {
		t.Fatalf("expire sub: %v", err)
	}
	if _, err := db.Table("scrape_targets").Delete(client.Context()); err != nil {
		t.Fatalf("reset scrape_targets: %v", err)
	}

	if _, err := actions.SyncActiveCVScrapeDemand(client.Context()); err != nil {
		t.Fatalf("sync active cv scrape demand: %v", err)
	}

	baristaTarget, err := model.Query[models.ScrapeTarget]().
		WhereEq("query", "barista").
		WhereEq("workplace_type", models.WorkplaceOnSite).
		First(client.Context())
	if err != nil || baristaTarget.ID == 0 {
		t.Fatalf("expected Pro secondary Barista On-Site scrape target registered, got %+v (err=%v)", baristaTarget, err)
	}

	_, chefErr := model.Query[models.ScrapeTarget]().WhereEq("query", "pastry chef").First(client.Context())
	if chefErr == nil {
		t.Fatalf("did not expect downgraded Free excess CV to register scrape demand")
	}
}

func TestDailyDeckAvoidsPoolStarvationAndExcludesNoiseWhenAlignedExists(t *testing.T) {
	client := tests.New(t)
	token, _ := registerUserForTest(client, "deck-relevance@example.com")

	client.WithToken(token).PutJSON("/api/v1/cv/profile", map[string]any{
		"location": "Jakarta, Indonesia",
		"preferences": map[string]any{
			"target_roles":     []string{"Fullstack Engineer", "Senior Software Engineer"},
			"work_models":      []string{models.WorkplaceRemote},
			"target_locations": []string{"Indonesia"},
			"salary_currency":  "IDR",
			"salary_period":    "monthly",
		},
	}).AssertOK()

	// Update the auto-created primary base CV with a broad title so it relies on preferences.target_roles.
	type docsEnv struct {
		Data struct {
			Documents []models.CVDocument `json:"documents"`
		} `json:"data"`
	}
	docs := client.WithToken(token).GetJSON("/api/v1/cv/documents").AssertOK().JSON[docsEnv]().Data.Documents
	if len(docs) == 0 {
		t.Fatal("expected auto-created primary CV document")
	}
	client.WithToken(token).PutJSON(fmt.Sprintf("/api/v1/cv/documents/%d", docs[0].ID), map[string]any{
		"version":     docs[0].Version,
		"title":       "Tech CV",
		"target_role": "Software & Technology",
		"headline":    "Developer",
		"hard_skills": []string{"Go", "React", "TypeScript"},
	}).AssertOK()

	ccID := "ID"
	older := time.Now().UTC().Add(-48 * time.Hour)
	newer := time.Now().UTC()

	relevant := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Senior Fullstack Engineer"
		v.Company = "CorePay"
		v.Category = "tech"
		v.WorkplaceType = models.WorkplaceRemote
		v.CountryCode = &ccID
		v.Tags = db.NewJSON([]string{"Go", "React"})
		v.PostedAtTS = &older
	})
	client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Maintenance Bangunan (Daily Worker - BALI)"
		v.Company = "PT Gadai"
		v.Category = "tech"
		v.WorkplaceType = models.WorkplaceRemote
		v.CountryCode = &ccID
		v.Tags = db.NewJSON([]string{"Maintenance Engineer"})
		v.PostedAtTS = &newer
	})
	client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Satpam"
		v.Company = "PT Aman"
		v.Category = "tech"
		v.WorkplaceType = models.WorkplaceOnSite
		v.CountryCode = &ccID
		v.Tags = db.NewJSON([]string{"IT", "Security Management"})
		v.PostedAtTS = &newer
	})
	for i := 0; i < 20; i++ {
		client.Create(factories.Vacancy, func(v *models.Vacancy) {
			v.Title = fmt.Sprintf("Kasir Outlet %d", i)
			v.Company = fmt.Sprintf("Toko %d", i)
			v.Category = "general"
			v.WorkplaceType = models.WorkplaceOnSite
			v.CountryCode = &ccID
			v.PostedAtTS = &newer
		})
	}

	type deckEnv struct {
		Data actions.DailyDeckResult `json:"data"`
	}
	deck := client.WithToken(token).GetJSON("/api/v1/vacancies/daily-deck?limit=15").
		AssertOK().
		JSON[deckEnv]().Data

	if len(deck.Items) != 1 || deck.Items[0].ID != relevant.ID {
		t.Fatalf("expected only aligned Fullstack role without noise padding, got %+v", deck.Items)
	}
	if deck.Items[0].MatchMeta == nil || deck.Items[0].MatchMeta.IsFallback {
		t.Fatalf("expected non-fallback match meta on aligned role, got %+v", deck.Items[0].MatchMeta)
	}
}

func TestDailyDeckDynamicQuotaAndServerActions(t *testing.T) {
	client := tests.New(t)
	freeToken, _ := registerUserForTest(client, "quota-free@example.com")
	proToken, proID := registerUserForTest(client, "quota-pro@example.com")
	promoteUserToPro(t, client, proID, time.Now().UTC().AddDate(0, 1, 0))

	// Lower free limit dynamically in DB to verify zero-code dynamic entitlements.
	if _, err := db.Exec(client.Context(), `
		UPDATE plans
		SET entitlements = COALESCE(entitlements, '{}'::jsonb) || '{"daily_deck_limit": 2}'::jsonb
		WHERE slug = 'free'
	`); err != nil {
		t.Fatalf("update free daily_deck_limit: %v", err)
	}

	ccID := "ID"
	now := time.Now().UTC()
	var vacIDs []int64
	for i := 0; i < 4; i++ {
		v := client.Create(factories.Vacancy, func(v *models.Vacancy) {
			v.Title = fmt.Sprintf("Software Engineer %d", i)
			v.Company = fmt.Sprintf("Corp %d", i)
			v.Category = "tech"
			v.WorkplaceType = models.WorkplaceRemote
			v.CountryCode = &ccID
			v.PostedAtTS = &now
		})
		vacIDs = append(vacIDs, v.ID)
	}

	type deckEnv struct {
		Data actions.DailyDeckResult `json:"data"`
	}
	freeDeck := client.WithToken(freeToken).GetJSON("/api/v1/vacancies/daily-deck?limit=25").
		AssertOK().
		JSON[deckEnv]().Data
	if freeDeck.Quota.Limit != 2 || freeDeck.Quota.RemainingToday != 2 || len(freeDeck.Items) != 2 {
		t.Fatalf("expected free quota capped dynamically at 2, got quota=%+v items=%d", freeDeck.Quota, len(freeDeck.Items))
	}

	// Pro still receives dynamic 50 limit and all 4 items.
	proDeck := client.WithToken(proToken).GetJSON("/api/v1/vacancies/daily-deck").
		AssertOK().
		JSON[deckEnv]().Data
	if proDeck.Quota.Limit != 50 || len(proDeck.Items) != 4 {
		t.Fatalf("expected pro quota 50 with 4 items, got quota=%+v items=%d", proDeck.Quota, len(proDeck.Items))
	}

	// Record 2 swipes for Free -> 3rd swipe returns 429; Undo restores 1 slot.
	client.WithToken(freeToken).PostJSON("/api/v1/vacancies/daily-deck/actions", map[string]any{
		"vacancy_id": vacIDs[0],
		"action":     models.DeckActionPass,
	}).AssertOK().AssertJSONPath("data.quota.remaining_today", 1)

	client.WithToken(freeToken).PostJSON("/api/v1/vacancies/daily-deck/actions", map[string]any{
		"vacancy_id": vacIDs[1],
		"action":     models.DeckActionSave,
	}).AssertOK().AssertJSONPath("data.quota.remaining_today", 0)

	client.WithToken(freeToken).PostJSON("/api/v1/vacancies/daily-deck/actions", map[string]any{
		"vacancy_id": vacIDs[2],
		"action":     models.DeckActionPass,
	}).AssertStatus(429)

	// Re-fetching daily-deck when quota exhausted returns 0 items and remaining_today=0.
	exhausted := client.WithToken(freeToken).GetJSON("/api/v1/vacancies/daily-deck").
		AssertOK().
		JSON[deckEnv]().Data
	if len(exhausted.Items) != 0 || exhausted.Quota.RemainingToday != 0 {
		t.Fatalf("expected exhausted free deck empty, got quota=%+v items=%d", exhausted.Quota, len(exhausted.Items))
	}

	// Undo restores 1 slot and allows another swipe.
	client.WithToken(freeToken).DeleteJSON(fmt.Sprintf("/api/v1/vacancies/daily-deck/actions/%d", vacIDs[0])).
		AssertOK().
		AssertJSONPath("data.quota.remaining_today", 1)
}
