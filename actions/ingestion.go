package actions

import (
	"context"
	"fmt"
	"strings"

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

// UpsertNormalizedVacancies normalizes, cross-source deduplicates, and atomically upserts vacancies.
func UpsertNormalizedVacancies(ctx context.Context, inputs []scraper.NormalizedVacancy) (int, error) {
	if len(inputs) == 0 {
		return 0, nil
	}

	now := date.Now(ctx).UTC()
	deduped := make([]scraper.NormalizedVacancy, 0, len(inputs))
	indexByProviderKey := make(map[string]int, len(inputs))
	seenDedupeHash := make(map[string]struct{}, len(inputs))
	candidateHashes := make([]string, 0, len(inputs))

	for _, raw := range inputs {
		norm, ok := scraper.NormalizeVacancy(raw)
		if !ok {
			continue
		}

		providerKey := norm.SourceProvider + "|" + norm.ExternalID
		if idx, exists := indexByProviderKey[providerKey]; exists {
			deduped[idx] = norm
			continue
		}
		if _, dupHash := seenDedupeHash[norm.DedupeHash]; dupHash {
			continue
		}

		seenDedupeHash[norm.DedupeHash] = struct{}{}
		indexByProviderKey[providerKey] = len(deduped)
		deduped = append(deduped, norm)
		candidateHashes = append(candidateHashes, norm.DedupeHash)
	}

	if len(deduped) == 0 {
		return 0, nil
	}

	// Detect existing active vacancies with the same dedupe_hash from a different source to prevent cross-source duplicates.
	existingByHash := make(map[string]models.Vacancy)
	if len(candidateHashes) > 0 {
		existingRows, err := model.Query[models.Vacancy]().
			WhereIn("dedupe_hash", candidateHashes).
			WhereEq("is_active", true).
			Get(ctx)
		if err != nil {
			return 0, fmt.Errorf("lookup cross-source dedupe hashes: %w", err)
		}
		for _, row := range existingRows {
			if row.DedupeHash != nil && *row.DedupeHash != "" {
				existingByHash[*row.DedupeHash] = row
			}
		}
	}

	rowsToUpsert := make([]db.Values, 0, len(deduped))
	crossMatchedIDs := make([]int64, 0)

	for _, norm := range deduped {
		if existing, matched := existingByHash[norm.DedupeHash]; matched {
			sameExternal := existing.ExternalID != nil && *existing.ExternalID == norm.ExternalID
			if existing.SourceProvider != norm.SourceProvider || !sameExternal {
				crossMatchedIDs = append(crossMatchedIDs, existing.ID)
				continue
			}
		}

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
			return 0, fmt.Errorf("touch cross-source vacancies: %w", err)
		}
	}

	if len(rowsToUpsert) > 0 {
		updateCols := []string{
			"title",
			"company",
			"company_initial",
			"location",
			"workplace_type",
			"employment_type",
			"salary",
			"category",
			"tags",
			"description",
			"requirements",
			"posted_at",
			"raw_url",
			"country_code",
			"salary_min",
			"salary_max",
			"salary_currency",
			"salary_period",
			"apply_email",
			"dedupe_hash",
			"last_seen_at",
			"is_active",
			"updated_at",
		}

		if _, err := db.Table("vacancies").Upsert(
			ctx,
			rowsToUpsert,
			[]string{"source_provider", "external_id"},
			updateCols,
		); err != nil {
			return 0, fmt.Errorf("upsert vacancies: %w", err)
		}
	}

	return len(rowsToUpsert) + len(crossMatchedIDs), nil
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

	for _, source := range sources {
		summary.SourcesProcessed++
		items, fetchErr := scraper.FetchSourceVacancies(ctx, cfg, source)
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
