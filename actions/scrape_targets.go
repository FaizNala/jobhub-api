package actions

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/scraper"
	"app/models"
	"app/services"
)

type ScrapeDemandInput struct {
	Query         string
	Location      string
	CountryCode   *string
	WorkplaceType string
	Category      string
	IsBaseline    bool
}

type TargetSyncSummary struct {
	TargetsProcessed  int      `json:"targets_processed"`
	VacanciesUpserted int      `json:"vacancies_upserted"`
	PausedIdle        int64    `json:"paused_idle"`
	FailedTargets     []string `json:"failed_targets"`
}

// RecordScrapeDemand registers or increments user/Hunter demand for an underserved role + location combination.
func RecordScrapeDemand(ctx context.Context, input ScrapeDemandInput) error {
	rawQueries := expandRoleQueries(input.Query)
	if len(rawQueries) == 0 {
		cat := strings.ToLower(strings.TrimSpace(input.Category))
		if cat == "" {
			return nil
		}
		rawQueries = []string{cat}
	}

	var firstErr error
	for _, q := range rawQueries {
		item := input
		item.Query = q
		if item.Category == "" {
			item.Category = scraper.InferCategory("", q, "")
		}
		if err := recordSingleScrapeDemand(ctx, item); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func recordSingleScrapeDemand(ctx context.Context, input ScrapeDemandInput) error {
	query := strings.ToLower(strings.Join(strings.Fields(input.Query), " "))
	category := strings.ToLower(strings.TrimSpace(input.Category))
	if query == "" && category == "" {
		return nil
	}
	if query == "" {
		query = category
	}

	location := scraper.NormalizeLocationDisplay(input.Location)
	if strings.TrimSpace(input.Location) == "" {
		location = ""
	}
	cc := input.CountryCode
	if cc == nil && location != "" {
		cc = scraper.InferCountryCode(location)
	}
	ccStr := ""
	if cc != nil {
		upper := strings.ToUpper(strings.TrimSpace(*cc))
		if upper != "" {
			cc = &upper
			ccStr = upper
		} else {
			cc = nil
		}
	}

	workplace := strings.TrimSpace(input.WorkplaceType)
	targetKey := fmt.Sprintf("%s|%s|%s|%s", query, ccStr, workplace, category)

	now := date.Now(ctx).UTC()
	existing, err := model.Query[models.ScrapeTarget]().
		WhereEq("target_key", targetKey).
		First(ctx)
	if err != nil && !db.IsNotFound(err) {
		return fmt.Errorf("lookup scrape target: %w", err)
	}

	if db.IsNotFound(err) {
		var wpPtr, catPtr *string
		if workplace != "" {
			wpPtr = &workplace
		}
		if category != "" {
			catPtr = &category
		}
		target := models.ScrapeTarget{
			Query:           query,
			Location:        location,
			CountryCode:     cc,
			WorkplaceType:   wpPtr,
			Category:        catPtr,
			TargetKey:       targetKey,
			IsBaseline:      input.IsBaseline,
			DemandCount:     1,
			CooldownHours:   12,
			Status:          models.ScrapeTargetStatusActive,
			LastRequestedAt: now,
			NextSyncAt:      &now,
		}
		if createErr := model.Create(ctx, &target); createErr != nil {
			return fmt.Errorf("create scrape target: %w", createErr)
		}
		return nil
	}

	updates := db.Values{
		"demand_count":      existing.DemandCount + 1,
		"last_requested_at": now,
		"status":            models.ScrapeTargetStatusActive,
		"updated_at":        now,
	}
	if location != "" && existing.Location == "" {
		updates["location"] = location
	}
	if err := model.Update(ctx, &existing, updates); err != nil {
		return fmt.Errorf("update scrape target demand: %w", err)
	}
	return nil
}

// ListDueScrapeTargets returns active demand targets whose cooldown window has elapsed.
func ListDueScrapeTargets(ctx context.Context, limit int) ([]models.ScrapeTarget, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	now := date.Now(ctx).UTC()
	targets, err := model.Query[models.ScrapeTarget]().
		WhereEq("status", models.ScrapeTargetStatusActive).
		WhereGroup(func(g *model.Builder[models.ScrapeTarget]) *model.Builder[models.ScrapeTarget] {
			return g.WhereNull("next_sync_at").OrWhere("next_sync_at", "<=", now)
		}).
		OrderByDesc("is_baseline").
		OrderByDesc("demand_count").
		OrderBy("id").
		Limit(limit).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list due scrape targets: %w", err)
	}
	return targets, nil
}

// SyncActiveCVScrapeDemand registers demand targets for primary CVs and Pro secondary matching Role CVs.
func SyncActiveCVScrapeDemand(ctx context.Context) (int, error) {
	docs, err := model.Query[models.CVDocument]().
		WhereEq("kind", models.CVKindBase).
		WhereEq("include_in_matching", true).
		WhereNull("archived_at").
		Where("target_role", "!=", "").
		OrderByDesc("updated_at").
		Limit(200).
		Get(ctx)
	if err != nil {
		return 0, fmt.Errorf("load active cv docs for scrape demand: %w", err)
	}

	entCache := make(map[int64]ResolvedEntitlements)
	profileCache := make(map[int64]*models.CandidateProfile)
	seen := make(map[string]struct{})
	registered := 0

	for i := range docs {
		doc := &docs[i]
		ent, ok := entCache[doc.UserID]
		if !ok {
			resolved, rErr := ResolveEntitlements(ctx, doc.UserID)
			if rErr != nil {
				continue
			}
			ent = resolved
			entCache[doc.UserID] = ent
		}
		if !doc.IsPrimary && (!ent.MultiCVMatching || isDocReadOnly(ctx, doc.UserID, doc, ent.MaxBaseCVs)) {
			continue
		}

		loc := ""
		workplace := ""
		prof, pOK := profileCache[doc.UserID]
		if !pOK {
			if loaded, lErr := model.Query[models.CandidateProfile]().WhereEq("user_id", doc.UserID).First(ctx); lErr == nil {
				prof = &loaded
			}
			profileCache[doc.UserID] = prof
		}
		if prof != nil {
			loc = prof.Location
			if prof.Preferences != nil {
				if len(prof.Preferences.V.TargetLocations) > 0 {
					loc = prof.Preferences.V.TargetLocations[0]
				}
				if len(prof.Preferences.V.WorkModels) == 1 {
					workplace = prof.Preferences.V.WorkModels[0]
				}
			}
		}
		if doc.WorkplaceTypesOverride != nil && len(doc.WorkplaceTypesOverride.V) == 1 {
			workplace = doc.WorkplaceTypesOverride.V[0]
		}

		roleQueries := expandRoleQueries(doc.TargetRole)
		// Fall back to specific preferences.target_roles when a primary CV only holds an umbrella label like "Software & Technology".
		if len(roleQueries) == 0 && doc.IsPrimary && prof != nil && prof.Preferences != nil {
			for _, pr := range prof.Preferences.V.TargetRoles {
				roleQueries = append(roleQueries, expandRoleQueries(pr)...)
				if len(roleQueries) >= 4 {
					roleQueries = roleQueries[:4]
					break
				}
			}
		}
		if len(roleQueries) == 0 {
			continue
		}

		cc := scraper.InferCountryCode(loc)
		ccStr := ""
		if cc != nil {
			ccStr = *cc
		}
		for _, query := range roleQueries {
			dedupeKey := query + "|" + ccStr + "|" + workplace
			if _, dup := seen[dedupeKey]; dup {
				continue
			}
			seen[dedupeKey] = struct{}{}

			if err := RecordScrapeDemand(ctx, ScrapeDemandInput{
				Query:         query,
				Location:      loc,
				CountryCode:   cc,
				WorkplaceType: workplace,
				Category:      scraper.InferCategory("", query, ""),
			}); err == nil {
				registered++
			}
		}
	}
	return registered, nil
}

var umbrellaTargetQueries = map[string]struct{}{
	"software & technology": {}, "software and technology": {},
	"it & software": {}, "it and software": {},
	"technology": {}, "tech": {}, "general": {}, "all": {}, "jobs": {}, "other": {},
}

func expandRoleQueries(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '|' || r == '\n'
	})
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		q := strings.ToLower(strings.Join(strings.Fields(part), " "))
		if len(q) < 2 {
			continue
		}
		if _, isUmbrella := umbrellaTargetQueries[q]; isUmbrella {
			continue
		}
		if _, dup := seen[q]; dup {
			continue
		}
		seen[q] = struct{}{}
		out = append(out, q)
	}
	return out
}

// SyncDueScrapeTargets pauses idle non-baseline targets, executes due targets respecting daily search caps, and upserts vacancies.
func SyncDueScrapeTargets(ctx context.Context, limit int) (*TargetSyncSummary, error) {
	_, _ = SyncActiveCVScrapeDemand(ctx)
	now := date.Now(ctx).UTC()
	idleCutoff := now.AddDate(0, 0, -14)
	pausedIdle, pauseErr := db.Table("scrape_targets").
		WhereEq("status", models.ScrapeTargetStatusActive).
		WhereEq("is_baseline", false).
		Where("last_requested_at", "<", idleCutoff).
		Update(ctx, db.Values{
			"status":     models.ScrapeTargetStatusPaused,
			"updated_at": now,
		})
	if pauseErr != nil {
		return nil, fmt.Errorf("pause idle scrape targets: %w", pauseErr)
	}

	targets, err := ListDueScrapeTargets(ctx, limit)
	if err != nil {
		return nil, err
	}

	cfg := services.From(ctx).Scraper
	summary := &TargetSyncSummary{
		PausedIdle:    pausedIdle,
		FailedTargets: []string{},
	}

	dailyKey := "scraper:google_jobs:" + now.Format("2006-01-02")
	for _, target := range targets {
		summary.TargetsProcessed++
		var collected []scraper.NormalizedVacancy
		var targetErr error

		isRemoteTarget := target.WorkplaceType != nil && *target.WorkplaceType == models.WorkplaceRemote
		if isRemoteTarget || target.CountryCode == nil || strings.TrimSpace(cfg.SerpAPIKey) == "" {
			items, remErr := scraper.FetchRemotiveSearch(ctx, cfg.Timeout, target.Query)
			if remErr != nil {
				targetErr = remErr
			} else {
				collected = append(collected, items...)
			}
		}

		if strings.TrimSpace(cfg.SerpAPIKey) != "" {
			usedCount, _, cacheErr := cache.Get[int64](ctx, dailyKey)
			if cacheErr == nil && usedCount < int64(cfg.DailySearchCap) {
				if _, incErr := cache.IncrementOrAdd(ctx, dailyKey, 1, 26*time.Hour); incErr == nil {
					gItems, gErr := scraper.FetchGoogleJobsTarget(ctx, cfg, target)
					if gErr != nil {
						targetErr = gErr
					} else {
						collected = append(collected, gItems...)
					}
				}
			}
		}

		if len(collected) == 0 && targetErr != nil {
			_ = model.Update(ctx, &target, db.Values{
				"last_error": trimBoardError(targetErr.Error()),
				"updated_at": now,
			})
			summary.FailedTargets = append(summary.FailedTargets, target.TargetKey)
			continue
		}

		upserted, upErr := UpsertNormalizedVacancies(ctx, collected)
		if upErr != nil {
			_ = model.Update(ctx, &target, db.Values{
				"last_error": trimBoardError(upErr.Error()),
				"updated_at": now,
			})
			summary.FailedTargets = append(summary.FailedTargets, target.TargetKey)
			continue
		}

		cooldown := cmp.Or(target.CooldownHours, 12)
		nextSync := now.Add(time.Duration(cooldown) * time.Hour)
		if updErr := model.Update(ctx, &target, db.Values{
			"last_synced_at": now,
			"next_sync_at":   nextSync,
			"last_error":     nil,
			"updated_at":     now,
		}); updErr != nil {
			return summary, fmt.Errorf("update synced scrape target: %w", updErr)
		}
		summary.VacanciesUpserted += upserted
	}

	return summary, nil
}

// AckScrapeTarget advances cooldown for a processed demand target or records a retry backoff error.
func AckScrapeTarget(ctx context.Context, targetID int64, errMsg string) (*models.ScrapeTarget, error) {
	target, err := model.Find[models.ScrapeTarget](ctx, targetID)
	if err != nil {
		return nil, err
	}

	now := date.Now(ctx).UTC()
	trimmedErr := strings.TrimSpace(errMsg)
	if trimmedErr != "" {
		if err := model.Update(ctx, &target, db.Values{
			"last_error":   trimBoardError(trimmedErr),
			"next_sync_at": now.Add(2 * time.Hour),
			"updated_at":   now,
		}); err != nil {
			return nil, fmt.Errorf("record scrape target error: %w", err)
		}
		return &target, nil
	}

	cooldown := cmp.Or(target.CooldownHours, 12)
	if err := model.Update(ctx, &target, db.Values{
		"last_synced_at": now,
		"next_sync_at":   now.Add(time.Duration(cooldown) * time.Hour),
		"last_error":     nil,
		"updated_at":     now,
	}); err != nil {
		return nil, fmt.Errorf("acknowledge scrape target: %w", err)
	}
	return &target, nil
}
