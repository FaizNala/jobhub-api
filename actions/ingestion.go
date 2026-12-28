package actions

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/scraper"
	"app/models"
	"app/services"
)

type SyncSummary struct {
	SourcesProcessed  int      `json:"sources_processed"`
	VacanciesUpserted int      `json:"vacancies_upserted"`
	FailedBoards      []string `json:"failed_boards"`
}

func vacancyModelToNormalized(row models.Vacancy) scraper.NormalizedVacancy {
	extID := ""
	if row.ExternalID != nil {
		extID = *row.ExternalID
	}
	return scraper.NormalizedVacancy{
		Title:          row.Title,
		Company:        row.Company,
		CompanyInitial: row.CompanyInitial,
		Location:       row.Location,
		WorkplaceType:  row.WorkplaceType,
		EmploymentType: row.EmploymentType,
		Salary:         row.Salary,
		Category:       row.Category,
		Tags:           row.Tags.V,
		Description:    row.Description,
		Requirements:   row.Requirements.V,
		PostedAt:       row.PostedAt,
		SourceProvider: row.SourceProvider,
		ExternalID:     extID,
		RawURL:         row.RawURL,
		CountryCode:    row.CountryCode,
		SalaryMin:      row.SalaryMin,
		SalaryMax:      row.SalaryMax,
		SalaryCurrency: row.SalaryCurrency,
		SalaryPeriod:   row.SalaryPeriod,
		ApplyEmail:     row.ApplyEmail,
	}
}

func descRuneLen(ptr *string) int {
	if ptr == nil {
		return 0
	}
	return utf8.RuneCountInString(strings.TrimSpace(*ptr))
}

func hasNumericSalary(v scraper.NormalizedVacancy) bool {
	return v.SalaryMin != nil || v.SalaryMax != nil
}

// mergeNormalizedVacancy keeps the richer value for each field so short re-scrapes or skeleton rows never clobber hydrated data.
func mergeNormalizedVacancy(existing, incoming scraper.NormalizedVacancy) scraper.NormalizedVacancy {
	merged := incoming
	merged.SourceProvider = existing.SourceProvider
	merged.ExternalID = existing.ExternalID
	merged.DedupeHash = incoming.DedupeHash
	if merged.DedupeHash == "" {
		merged.DedupeHash = existing.DedupeHash
	}

	if descRuneLen(existing.Description) >= descRuneLen(incoming.Description) && descRuneLen(existing.Description) > 0 {
		merged.Description = existing.Description
	}
	if len(existing.Requirements) > 0 && (len(incoming.Requirements) == 0 || len(existing.Requirements) >= len(incoming.Requirements)) {
		merged.Requirements = existing.Requirements
	}

	combinedTags := make([]string, 0, len(existing.Tags)+len(incoming.Tags))
	combinedTags = append(combinedTags, existing.Tags...)
	combinedTags = append(combinedTags, incoming.Tags...)
	merged.Tags = scraper.DedupeStrings(combinedTags, 5)

	if hasNumericSalary(existing) && !hasNumericSalary(incoming) {
		merged.Salary = existing.Salary
		merged.SalaryMin = existing.SalaryMin
		merged.SalaryMax = existing.SalaryMax
		merged.SalaryCurrency = existing.SalaryCurrency
		merged.SalaryPeriod = existing.SalaryPeriod
	}

	if existing.Category != "" && existing.Category != "general" && (incoming.Category == "" || incoming.Category == "general") {
		merged.Category = existing.Category
	}
	if existing.WorkplaceType != "" && existing.WorkplaceType != models.WorkplaceOnSite && (incoming.WorkplaceType == "" || incoming.WorkplaceType == models.WorkplaceOnSite) {
		merged.WorkplaceType = existing.WorkplaceType
	}
	if existing.EmploymentType != "" && existing.EmploymentType != models.EmploymentFullTime && (incoming.EmploymentType == "" || incoming.EmploymentType == models.EmploymentFullTime) {
		merged.EmploymentType = existing.EmploymentType
	}
	if merged.ApplyEmail == nil && existing.ApplyEmail != nil {
		merged.ApplyEmail = existing.ApplyEmail
	}
	if (merged.RawURL == nil || strings.TrimSpace(*merged.RawURL) == "") && existing.RawURL != nil {
		merged.RawURL = existing.RawURL
	}
	if merged.CountryCode == nil && existing.CountryCode != nil {
		merged.CountryCode = existing.CountryCode
	}
	if (merged.PostedAt == nil || strings.TrimSpace(*merged.PostedAt) == "") && existing.PostedAt != nil {
		merged.PostedAt = existing.PostedAt
	}
	if merged.Location == "" || merged.Location == "Worldwide" {
		if existing.Location != "" && existing.Location != "Worldwide" {
			merged.Location = existing.Location
		}
	}

	return merged
}

func vacancyImproved(before, after scraper.NormalizedVacancy) bool {
	return descRuneLen(after.Description) > descRuneLen(before.Description) ||
		len(after.Requirements) > len(before.Requirements) ||
		(!hasNumericSalary(before) && hasNumericSalary(after)) ||
		(before.ApplyEmail == nil && after.ApplyEmail != nil) ||
		((before.Category == "" || before.Category == "general") && after.Category != "" && after.Category != "general") ||
		((before.WorkplaceType == "" || before.WorkplaceType == models.WorkplaceOnSite) && after.WorkplaceType != "" && after.WorkplaceType != models.WorkplaceOnSite) ||
		((before.EmploymentType == "" || before.EmploymentType == models.EmploymentFullTime) && after.EmploymentType != "" && after.EmploymentType != models.EmploymentFullTime) ||
		len(after.Tags) > len(before.Tags)
}

// UpsertNormalizedVacancies normalizes, cross-source deduplicates, and atomically upserts vacancies without losing richer fields.
func UpsertNormalizedVacancies(ctx context.Context, inputs []scraper.NormalizedVacancy) (int, error) {
	count, _, err := UpsertNormalizedVacanciesWithIDs(ctx, inputs)
	return count, err
}

// UpsertNormalizedVacanciesWithIDs persists normalized vacancies deterministically and returns persisted vacancy IDs.
func UpsertNormalizedVacanciesWithIDs(ctx context.Context, inputs []scraper.NormalizedVacancy) (int, []int64, error) {
	if len(inputs) == 0 {
		return 0, nil, nil
	}

	now := date.Now(ctx).UTC()
	staleCutoff := now.AddDate(0, 0, -30)
	deduped := make([]scraper.NormalizedVacancy, 0, len(inputs))
	indexByProviderKey := make(map[string]int, len(inputs))
	indexByDedupeHash := make(map[string]int, len(inputs))
	candidateHashes := make([]string, 0, len(inputs))
	candidateExtIDs := make([]string, 0, len(inputs))
	providerSeen := make(map[string]struct{}, 8)
	candidateProviders := make([]string, 0, 8)

	for _, raw := range inputs {
		norm, ok := scraper.NormalizeVacancy(raw)
		if !ok {
			continue
		}
		postedAtTS := scraper.ParsePostedAtTS(norm.PostedAt, now)
		if postedAtTS != nil && postedAtTS.Before(staleCutoff) {
			continue
		}

		providerKey := norm.SourceProvider + "|" + norm.ExternalID
		if idx, exists := indexByProviderKey[providerKey]; exists {
			deduped[idx] = mergeNormalizedVacancy(deduped[idx], norm)
			continue
		}
		if idx, dupHash := indexByDedupeHash[norm.DedupeHash]; dupHash {
			deduped[idx] = mergeNormalizedVacancy(deduped[idx], norm)
			continue
		}

		indexByDedupeHash[norm.DedupeHash] = len(deduped)
		indexByProviderKey[providerKey] = len(deduped)
		deduped = append(deduped, norm)
		candidateHashes = append(candidateHashes, norm.DedupeHash)
		candidateExtIDs = append(candidateExtIDs, norm.ExternalID)
		if _, seen := providerSeen[norm.SourceProvider]; !seen {
			providerSeen[norm.SourceProvider] = struct{}{}
			candidateProviders = append(candidateProviders, norm.SourceProvider)
		}
	}

	if len(deduped) == 0 {
		return 0, nil, nil
	}

	// Sort deterministically by (source_provider, external_id) to prevent Postgres 40P01 row-lock deadlocks.
	slices.SortFunc(deduped, func(a, b scraper.NormalizedVacancy) int {
		if c := cmp.Compare(a.SourceProvider, b.SourceProvider); c != 0 {
			return c
		}
		return cmp.Compare(a.ExternalID, b.ExternalID)
	})

	// Scope lookup by both provider and external_id so collisions across portals cannot cross-contaminate fields.
	existingByProviderKey := make(map[string]models.Vacancy)
	if len(candidateExtIDs) > 0 && len(candidateProviders) > 0 {
		existingOwnRows, err := model.Query[models.Vacancy]().
			WhereIn("source_provider", candidateProviders).
			WhereIn("external_id", candidateExtIDs).
			Get(ctx)
		if err != nil {
			return 0, nil, fmt.Errorf("lookup existing provider vacancies: %w", err)
		}
		for _, row := range existingOwnRows {
			if row.ExternalID != nil && *row.ExternalID != "" {
				existingByProviderKey[row.SourceProvider+"|"+*row.ExternalID] = row
			}
		}
	}

	// Detect existing active vacancies with the same dedupe_hash from a different source to prevent cross-source duplicates.
	existingByHash := make(map[string]models.Vacancy)
	if len(candidateHashes) > 0 {
		existingRows, err := model.Query[models.Vacancy]().
			WhereIn("dedupe_hash", candidateHashes).
			WhereEq("is_active", true).
			Get(ctx)
		if err != nil {
			return 0, nil, fmt.Errorf("lookup cross-source dedupe hashes: %w", err)
		}
		for _, row := range existingRows {
			if row.DedupeHash != nil && *row.DedupeHash != "" {
				existingByHash[*row.DedupeHash] = row
			}
		}
	}

	rowsToUpsert := make([]db.Values, 0, len(deduped))
	crossMatchedIDs := make([]int64, 0)
	persistedIDSet := make(map[int64]struct{}, len(deduped))
	persistedIDs := make([]int64, 0, len(deduped))
	addPersistedID := func(id int64) {
		if id <= 0 {
			return
		}
		if _, ok := persistedIDSet[id]; !ok {
			persistedIDSet[id] = struct{}{}
			persistedIDs = append(persistedIDs, id)
		}
	}
	upsertedKeys := make([]struct {
		provider string
		extID    string
	}, 0, len(deduped))
	crossEnrichedCount := 0

	for _, norm := range deduped {
		if existing, matched := existingByHash[norm.DedupeHash]; matched {
			sameExternal := existing.ExternalID != nil && *existing.ExternalID == norm.ExternalID
			if existing.SourceProvider != norm.SourceProvider || !sameExternal {
				existingNorm := vacancyModelToNormalized(existing)
				merged := mergeNormalizedVacancy(existingNorm, norm)
				if vacancyImproved(existingNorm, merged) {
					updateVals := db.Values{
						"description": db.Raw(
							"CASE WHEN length(btrim(COALESCE(?, ''))) > length(btrim(COALESCE(vacancies.description, ''))) THEN ? ELSE vacancies.description END",
							merged.Description, merged.Description,
						),
						"requirements": db.Raw(
							"CASE WHEN (CASE WHEN jsonb_typeof(?::jsonb) = 'array' THEN jsonb_array_length(?::jsonb) ELSE 0 END) > (CASE WHEN jsonb_typeof(vacancies.requirements) = 'array' THEN jsonb_array_length(vacancies.requirements) ELSE 0 END) THEN ?::jsonb ELSE vacancies.requirements END",
							db.NewJSON(merged.Requirements), db.NewJSON(merged.Requirements), db.NewJSON(merged.Requirements),
						),
						"tags": db.Raw(
							"CASE WHEN (CASE WHEN jsonb_typeof(?::jsonb) = 'array' THEN jsonb_array_length(?::jsonb) ELSE 0 END) > (CASE WHEN jsonb_typeof(vacancies.tags) = 'array' THEN jsonb_array_length(vacancies.tags) ELSE 0 END) THEN ?::jsonb ELSE vacancies.tags END",
							db.NewJSON(merged.Tags), db.NewJSON(merged.Tags), db.NewJSON(merged.Tags),
						),
						"category": db.Raw(
							"CASE WHEN vacancies.category <> '' AND vacancies.category <> 'general' AND (? = '' OR ? = 'general') THEN vacancies.category ELSE ? END",
							merged.Category, merged.Category, merged.Category,
						),
						"workplace_type": db.Raw(
							"CASE WHEN vacancies.workplace_type <> '' AND vacancies.workplace_type <> 'On-Site' AND (? = '' OR ? = 'On-Site') THEN vacancies.workplace_type ELSE ? END",
							merged.WorkplaceType, merged.WorkplaceType, merged.WorkplaceType,
						),
						"employment_type": db.Raw(
							"CASE WHEN vacancies.employment_type <> '' AND vacancies.employment_type <> 'Full-time' AND (? = '' OR ? = 'Full-time') THEN vacancies.employment_type ELSE ? END",
							merged.EmploymentType, merged.EmploymentType, merged.EmploymentType,
						),
						"salary": db.Raw(
							"CASE WHEN ?::bigint IS NOT NULL OR ?::bigint IS NOT NULL THEN ? ELSE vacancies.salary END",
							merged.SalaryMin, merged.SalaryMax, merged.Salary,
						),
						"salary_min": db.Raw(
							"CASE WHEN ?::bigint IS NOT NULL OR ?::bigint IS NOT NULL THEN ?::bigint ELSE vacancies.salary_min END",
							merged.SalaryMin, merged.SalaryMax, merged.SalaryMin,
						),
						"salary_max": db.Raw(
							"CASE WHEN ?::bigint IS NOT NULL OR ?::bigint IS NOT NULL THEN ?::bigint ELSE vacancies.salary_max END",
							merged.SalaryMin, merged.SalaryMax, merged.SalaryMax,
						),
						"salary_currency": db.Raw(
							"CASE WHEN ?::bigint IS NOT NULL OR ?::bigint IS NOT NULL THEN ? ELSE vacancies.salary_currency END",
							merged.SalaryMin, merged.SalaryMax, merged.SalaryCurrency,
						),
						"salary_period": db.Raw(
							"CASE WHEN ?::bigint IS NOT NULL OR ?::bigint IS NOT NULL THEN ? ELSE vacancies.salary_period END",
							merged.SalaryMin, merged.SalaryMax, merged.SalaryPeriod,
						),
						"apply_email":  db.Raw("COALESCE(?, vacancies.apply_email)", merged.ApplyEmail),
						"last_seen_at": now,
						"updated_at":   now,
					}
					if descRuneLen(merged.Description) > descRuneLen(existingNorm.Description) {
						updateVals["hydration_attempts"] = 0
						updateVals["hydration_next_at"] = nil
					}
					if _, err := db.Table("vacancies").WhereEq("id", existing.ID).Update(ctx, updateVals); err != nil {
						return 0, nil, fmt.Errorf("enrich cross-source vacancy %d: %w", existing.ID, err)
					}
					addPersistedID(existing.ID)
					crossEnrichedCount++
					continue
				}
				crossMatchedIDs = append(crossMatchedIDs, existing.ID)
				addPersistedID(existing.ID)
				continue
			}
		}

		if existingOwn, hasOwn := existingByProviderKey[norm.SourceProvider+"|"+norm.ExternalID]; hasOwn {
			norm = mergeNormalizedVacancy(vacancyModelToNormalized(existingOwn), norm)
		}

		upsertedKeys = append(upsertedKeys, struct {
			provider string
			extID    string
		}{provider: norm.SourceProvider, extID: norm.ExternalID})
		rowsToUpsert = append(rowsToUpsert, db.Values{
			"title":            norm.Title,
			"company":          norm.Company,
			"company_initial":  norm.CompanyInitial,
			"location":         norm.Location,
			"workplace_type":   norm.WorkplaceType,
			"employment_type":  norm.EmploymentType,
			"salary":           norm.Salary,
			"category":         norm.Category,
			"tags":             db.NewJSON(norm.Tags),
			"card_variant":     "default",
			"is_featured":      false,
			"interview_stages": db.NewJSON([]models.InterviewStage{}),
			"description":      norm.Description,
			"requirements":     db.NewJSON(norm.Requirements),
			"posted_at":        norm.PostedAt,
			"posted_at_ts":     scraper.ParsePostedAtTS(norm.PostedAt, now),
			"source_provider":  norm.SourceProvider,
			"external_id":      norm.ExternalID,
			"raw_url":          norm.RawURL,
			"country_code":     norm.CountryCode,
			"salary_min":       norm.SalaryMin,
			"salary_max":       norm.SalaryMax,
			"salary_currency":  norm.SalaryCurrency,
			"salary_period":    norm.SalaryPeriod,
			"apply_email":      norm.ApplyEmail,
			"dedupe_hash":      norm.DedupeHash,
			"last_seen_at":     now,
			"is_active":        true,
			"created_at":       now,
			"updated_at":       now,
		})
	}

	if len(crossMatchedIDs) > 0 {
		if _, err := db.Table("vacancies").
			WhereIn("id", crossMatchedIDs).
			Update(ctx, db.Values{
				"last_seen_at": now,
				"updated_at":   now,
			}); err != nil {
			return 0, nil, fmt.Errorf("touch cross-source vacancies: %w", err)
		}
	}

	if len(rowsToUpsert) > 0 {
		// Guard rich fields atomically at SQL conflict time so concurrent scouts never clobber hydration or salary ranges.
		conflictSet := db.Values{
			"title":           db.Excluded("title"),
			"company":         db.Excluded("company"),
			"company_initial": db.Excluded("company_initial"),
			"location":        db.Excluded("location"),
			"workplace_type": db.Raw(
				"CASE WHEN vacancies.workplace_type <> '' AND vacancies.workplace_type <> 'On-Site' AND (? = '' OR ? = 'On-Site') THEN vacancies.workplace_type ELSE ? END",
				db.Excluded("workplace_type"), db.Excluded("workplace_type"), db.Excluded("workplace_type"),
			),
			"employment_type": db.Raw(
				"CASE WHEN vacancies.employment_type <> '' AND vacancies.employment_type <> 'Full-time' AND (? = '' OR ? = 'Full-time') THEN vacancies.employment_type ELSE ? END",
				db.Excluded("employment_type"), db.Excluded("employment_type"), db.Excluded("employment_type"),
			),
			"salary": db.Raw(
				"CASE WHEN ? IS NOT NULL OR ? IS NOT NULL THEN ? ELSE vacancies.salary END",
				db.Excluded("salary_min"), db.Excluded("salary_max"), db.Excluded("salary"),
			),
			"category": db.Raw(
				"CASE WHEN vacancies.category <> '' AND vacancies.category <> 'general' AND (? = '' OR ? = 'general') THEN vacancies.category ELSE ? END",
				db.Excluded("category"), db.Excluded("category"), db.Excluded("category"),
			),
			"tags": db.Raw(
				"CASE WHEN (CASE WHEN jsonb_typeof(?) = 'array' THEN jsonb_array_length(?) ELSE 0 END) > (CASE WHEN jsonb_typeof(vacancies.tags) = 'array' THEN jsonb_array_length(vacancies.tags) ELSE 0 END) THEN ? ELSE vacancies.tags END",
				db.Excluded("tags"), db.Excluded("tags"), db.Excluded("tags"),
			),
			"description": db.Raw(
				"CASE WHEN length(btrim(COALESCE(?, ''))) > length(btrim(COALESCE(vacancies.description, ''))) THEN ? ELSE vacancies.description END",
				db.Excluded("description"), db.Excluded("description"),
			),
			"requirements": db.Raw(
				"CASE WHEN (CASE WHEN jsonb_typeof(?) = 'array' THEN jsonb_array_length(?) ELSE 0 END) > (CASE WHEN jsonb_typeof(vacancies.requirements) = 'array' THEN jsonb_array_length(vacancies.requirements) ELSE 0 END) THEN ? ELSE vacancies.requirements END",
				db.Excluded("requirements"), db.Excluded("requirements"), db.Excluded("requirements"),
			),
			"posted_at":    db.Raw("COALESCE(?, vacancies.posted_at)", db.Excluded("posted_at")),
			"posted_at_ts": db.Raw("COALESCE(?, vacancies.posted_at_ts)", db.Excluded("posted_at_ts")),
			"raw_url":      db.Raw("COALESCE(?, vacancies.raw_url)", db.Excluded("raw_url")),
			"country_code": db.Raw("COALESCE(?, vacancies.country_code)", db.Excluded("country_code")),
			"salary_min": db.Raw(
				"CASE WHEN ? IS NOT NULL OR ? IS NOT NULL THEN ? ELSE vacancies.salary_min END",
				db.Excluded("salary_min"), db.Excluded("salary_max"), db.Excluded("salary_min"),
			),
			"salary_max": db.Raw(
				"CASE WHEN ? IS NOT NULL OR ? IS NOT NULL THEN ? ELSE vacancies.salary_max END",
				db.Excluded("salary_min"), db.Excluded("salary_max"), db.Excluded("salary_max"),
			),
			"salary_currency": db.Raw(
				"CASE WHEN ? IS NOT NULL OR ? IS NOT NULL THEN ? ELSE vacancies.salary_currency END",
				db.Excluded("salary_min"), db.Excluded("salary_max"), db.Excluded("salary_currency"),
			),
			"salary_period": db.Raw(
				"CASE WHEN ? IS NOT NULL OR ? IS NOT NULL THEN ? ELSE vacancies.salary_period END",
				db.Excluded("salary_min"), db.Excluded("salary_max"), db.Excluded("salary_period"),
			),
			"apply_email":  db.Raw("COALESCE(?, vacancies.apply_email)", db.Excluded("apply_email")),
			"dedupe_hash":  db.Excluded("dedupe_hash"),
			"last_seen_at": db.Excluded("last_seen_at"),
			"is_active":    db.Excluded("is_active"),
			"updated_at":   db.Excluded("updated_at"),
		}

		if _, err := db.Table("vacancies").UpsertSet(
			ctx,
			rowsToUpsert,
			[]string{"source_provider", "external_id"},
			conflictSet,
		); err != nil {
			return 0, nil, fmt.Errorf("upsert vacancies: %w", err)
		}

		upsertProviders := make([]string, 0, len(upsertedKeys))
		upsertExtIDs := make([]string, 0, len(upsertedKeys))
		wantKey := make(map[string]struct{}, len(upsertedKeys))
		pSeen := make(map[string]struct{}, 8)
		for _, k := range upsertedKeys {
			wantKey[k.provider+"|"+k.extID] = struct{}{}
			upsertExtIDs = append(upsertExtIDs, k.extID)
			if _, ok := pSeen[k.provider]; !ok {
				pSeen[k.provider] = struct{}{}
				upsertProviders = append(upsertProviders, k.provider)
			}
		}
		var resolved []struct {
			ID             int64  `db:"id"`
			SourceProvider string `db:"source_provider"`
			ExternalID     string `db:"external_id"`
		}
		if qErr := db.Table("vacancies").
			Select("id", "source_provider", "external_id").
			WhereIn("source_provider", upsertProviders).
			WhereIn("external_id", upsertExtIDs).
			GetInto(ctx, &resolved); qErr == nil {
			for _, r := range resolved {
				if _, want := wantKey[r.SourceProvider+"|"+r.ExternalID]; want {
					addPersistedID(r.ID)
				}
			}
		}
	}

	return len(rowsToUpsert) + len(crossMatchedIDs) + crossEnrichedCount, persistedIDs, nil
}

func SyncActiveVacancySources(ctx context.Context) (*SyncSummary, error) {
	cfg := services.From(ctx).Scraper
	sources, err := model.Query[models.VacancySource]().
		WhereEq("is_active", true).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load active vacancy sources: %w", err)
	}

	summary := &SyncSummary{
		FailedBoards: []string{},
	}
	lastProviderCall := make(map[string]time.Time)

	for _, source := range sources {
		if cfg.ProviderDelay > 0 {
			if prev, seen := lastProviderCall[source.Provider]; seen {
				if wait := cfg.ProviderDelay - time.Since(prev); wait > 0 {
					timer := time.NewTimer(wait)
					select {
					case <-ctx.Done():
						timer.Stop()
						return summary, ctx.Err()
					case <-timer.C:
					}
				}
			}
		}

		summary.SourcesProcessed++
		items, fetchErr := scraper.FetchSourceVacancies(ctx, cfg, source)
		lastProviderCall[source.Provider] = time.Now()
		if fetchErr != nil {
			errMsg := trimBoardError(fetchErr.Error())
			_ = model.Update(ctx, &source, db.Values{
				"last_error": errMsg,
			})
			summary.FailedBoards = append(summary.FailedBoards, source.Provider+":"+source.BoardSlug)
			continue
		}

		upserted, upsertErr := UpsertNormalizedVacancies(ctx, items)
		if upsertErr != nil {
			errMsg := trimBoardError(upsertErr.Error())
			_ = model.Update(ctx, &source, db.Values{
				"last_error": errMsg,
			})
			summary.FailedBoards = append(summary.FailedBoards, source.Provider+":"+source.BoardSlug)
			continue
		}

		syncedAt := date.Now(ctx).UTC()
		if updErr := model.Update(ctx, &source, db.Values{
			"last_synced_at": syncedAt,
			"last_error":     nil,
		}); updErr != nil {
			return summary, fmt.Errorf("update vacancy source state: %w", updErr)
		}
		summary.VacanciesUpserted += upserted

		if strings.EqualFold(source.Provider, models.ScraperProviderWorkable) ||
			strings.EqualFold(source.Provider, models.ScraperProviderSmartRecruiters) {
			hydrateATSSourceVacancies(ctx, cfg, source, items, 60)
		}
	}

	return summary, nil
}

// ExpireStaleVacancies deactivates ingested vacancies not seen again within maxAgeDays while preserving manual listings.
func ExpireStaleVacancies(ctx context.Context, maxAgeDays int) (int64, error) {
	if maxAgeDays <= 0 {
		maxAgeDays = 30
	}
	now := date.Now(ctx).UTC()
	cutoff := now.AddDate(0, 0, -maxAgeDays)

	expired, err := db.Table("vacancies").
		WhereEq("is_active", true).
		Where("source_provider", "!=", "manual").
		WhereGroup(func(g *db.Query) *db.Query {
			return g.Where("last_seen_at", "<", cutoff).
				OrWhereGroup(func(inner *db.Query) *db.Query {
					return inner.WhereNull("last_seen_at").Where("updated_at", "<", cutoff)
				}).
				OrWhereGroup(func(stalePosted *db.Query) *db.Query {
					return stalePosted.WhereNotNull("posted_at_ts").Where("posted_at_ts", "<", cutoff)
				})
		}).
		Update(ctx, db.Values{
			"is_active":  false,
			"updated_at": now,
		})
	if err != nil {
		return 0, fmt.Errorf("expire stale vacancies: %w", err)
	}
	return expired, nil
}

// ActivateDefaultSourcesIfEmpty activates defaults only on a fresh DB so operator disables survive redeploys.
func ActivateDefaultSourcesIfEmpty(ctx context.Context) (bool, error) {
	activeCount, err := db.Table("vacancy_sources").WhereEq("is_active", true).Count(ctx)
	if err != nil {
		return false, fmt.Errorf("count active vacancy sources: %w", err)
	}
	if activeCount > 0 {
		return false, nil
	}
	if err := ActivateDefaultSources(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// ActivateDefaultSources activates seeded free ATS/remote sources and baseline scrape targets for local/prod bootstrapping.
func ActivateDefaultSources(ctx context.Context) error {
	now := date.Now(ctx).UTC()
	if _, err := db.Table("vacancy_sources").Update(ctx, db.Values{
		"is_active":  true,
		"updated_at": now,
	}); err != nil {
		return fmt.Errorf("activate default vacancy sources: %w", err)
	}
	if _, err := db.Table("scrape_targets").
		WhereEq("is_baseline", true).
		Update(ctx, db.Values{
			"status":     models.ScrapeTargetStatusActive,
			"updated_at": now,
		}); err != nil {
		return fmt.Errorf("activate baseline scrape targets: %w", err)
	}
	return nil
}

func trimBoardError(raw string) string {
	cleaned := strings.TrimSpace(raw)
	if len(cleaned) > 400 {
		return cleaned[:400]
	}
	return cleaned
}
