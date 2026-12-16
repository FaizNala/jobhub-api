package actions

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/scraper"
	"app/models"
	"app/services"
)

const maxHydrationAttempts = 3

type HydrationCandidate struct {
	ID             int64  `json:"id"`
	SourceProvider string `json:"source_provider"`
	ExternalID     string `json:"external_id"`
	RawURL         string `json:"raw_url"`
	Title          string `json:"title"`
	Company        string `json:"company"`
}

type HydrationUpdate struct {
	ID           int64    `json:"id"`
	Description  string   `json:"description"`
	Requirements []string `json:"requirements"`
}

type HydrationFailure struct {
	ID        int64 `json:"id"`
	Permanent bool  `json:"permanent"`
}

type HydrationResult struct {
	Hydrated       int `json:"hydrated"`
	FailedRecorded int `json:"failed_recorded"`
}

// ListUnhydratedVacancies distributes newest eligible unhydrated vacancies fairly across providers.
func ListUnhydratedVacancies(ctx context.Context, limit int) ([]HydrationCandidate, error) {
	now := date.Now(ctx).UTC()
	safeLimit := min(max(limit, 1), 200)

	var providers []string
	if err := db.Table("vacancies").
		Select("source_provider").
		Distinct().
		WhereEq("is_active", true).
		Where("source_provider", "!=", "manual").
		WhereNotNull("raw_url").
		Where("raw_url", "!=", "").
		Where("hydration_attempts", "<", maxHydrationAttempts).
		WhereGroup(func(g *db.Query) *db.Query {
			return g.WhereNull("description").OrWhere("description", "=", "")
		}).
		WhereGroup(func(g *db.Query) *db.Query {
			return g.WhereNull("hydration_next_at").OrWhere("hydration_next_at", "<=", now)
		}).
		GetInto(ctx, &providers); err != nil {
		return nil, fmt.Errorf("list unhydrated providers: %w", err)
	}
	if len(providers) == 0 {
		return []HydrationCandidate{}, nil
	}
	slices.Sort(providers)

	buckets := make([][]HydrationCandidate, 0, len(providers))
	for _, provider := range providers {
		rows, err := model.Query[models.Vacancy]().
			WhereEq("is_active", true).
			WhereEq("source_provider", provider).
			WhereNotNull("raw_url").
			Where("raw_url", "!=", "").
			Where("hydration_attempts", "<", maxHydrationAttempts).
			WhereGroup(func(g *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
				return g.WhereNull("description").OrWhere("description", "=", "")
			}).
			WhereGroup(func(g *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
				return g.WhereNull("hydration_next_at").OrWhere("hydration_next_at", "<=", now)
			}).
			OrderByDesc("id").
			Limit(safeLimit).
			Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("query unhydrated vacancies for %s: %w", provider, err)
		}
		if len(rows) == 0 {
			continue
		}

		slices.SortFunc(rows, func(a, b models.Vacancy) int {
			pa, pb := "", ""
			if a.PostedAt != nil {
				pa = *a.PostedAt
			}
			if b.PostedAt != nil {
				pb = *b.PostedAt
			}
			if pa != pb {
				return cmp.Compare(pb, pa)
			}
			return cmp.Compare(b.ID, a.ID)
		})

		bucket := make([]HydrationCandidate, 0, len(rows))
		for _, row := range rows {
			rawURL := ""
			if row.RawURL != nil {
				rawURL = strings.TrimSpace(*row.RawURL)
			}
			extID := ""
			if row.ExternalID != nil {
				extID = strings.TrimSpace(*row.ExternalID)
			}
			if rawURL == "" || extID == "" {
				continue
			}
			bucket = append(bucket, HydrationCandidate{
				ID:             row.ID,
				SourceProvider: row.SourceProvider,
				ExternalID:     extID,
				RawURL:         rawURL,
				Title:          row.Title,
				Company:        row.Company,
			})
		}
		if len(bucket) > 0 {
			buckets = append(buckets, bucket)
		}
	}

	candidates := make([]HydrationCandidate, 0, safeLimit)
	for round := 0; len(candidates) < safeLimit; round++ {
		progressed := false
		for _, bucket := range buckets {
			if round >= len(bucket) {
				continue
			}
			candidates = append(candidates, bucket[round])
			progressed = true
			if len(candidates) >= safeLimit {
				break
			}
		}
		if !progressed {
			break
		}
	}

	return candidates, nil
}

// ApplyVacancyHydrations persists hydrated details and records permanent or backed-off failures.
func ApplyVacancyHydrations(ctx context.Context, updates []HydrationUpdate, failures []HydrationFailure) (HydrationResult, error) {
	result := HydrationResult{}
	if len(updates) == 0 && len(failures) == 0 {
		return result, nil
	}

	now := date.Now(ctx).UTC()

	for _, u := range updates {
		existing, err := model.Query[models.Vacancy]().WhereEq("id", u.ID).First(ctx)
		if err != nil {
			continue
		}

		cleaned := scraper.StripHTML(u.Description)
		if len(cleaned) < 20 {
			if _, err := db.Table("vacancies").
				WhereEq("id", existing.ID).
				Update(ctx, db.Values{
					"hydration_attempts": maxHydrationAttempts,
					"hydration_next_at":  nil,
					"updated_at":         now,
				}); err != nil {
				return result, fmt.Errorf("retire empty hydration %d: %w", existing.ID, err)
			}
			result.FailedRecorded++
			continue
		}

		reqs := make([]string, 0, len(u.Requirements))
		for _, item := range u.Requirements {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				reqs = append(reqs, trimmed)
			}
		}
		if len(reqs) == 0 {
			reqs = scraper.ExtractRequirements(u.Description)
		}

		tags := scraper.ExtractSkillTags(existing.Tags.V, existing.Title, cleaned)
		applyEmail := existing.ApplyEmail
		if applyEmail == nil {
			applyEmail = scraper.ExtractApplyEmail(u.Description)
		}

		if _, err := db.Table("vacancies").
			WhereEq("id", existing.ID).
			Update(ctx, db.Values{
				"description":        cleaned,
				"requirements":       db.NewJSON(reqs),
				"tags":               db.NewJSON(tags),
				"apply_email":        applyEmail,
				"hydration_attempts": 0,
				"hydration_next_at":  nil,
				"updated_at":         now,
			}); err != nil {
			return result, fmt.Errorf("update hydrated vacancy %d: %w", existing.ID, err)
		}
		result.Hydrated++
	}

	for _, f := range failures {
		existing, err := model.Query[models.Vacancy]().WhereEq("id", f.ID).First(ctx)
		if err != nil {
			continue
		}
		if existing.Description != nil && strings.TrimSpace(*existing.Description) != "" {
			continue
		}

		values := db.Values{"updated_at": now}
		if f.Permanent {
			values["hydration_attempts"] = maxHydrationAttempts
			values["hydration_next_at"] = nil
		} else {
			nextAttempts := existing.HydrationAttempts + 1
			values["hydration_attempts"] = nextAttempts
			if nextAttempts >= maxHydrationAttempts {
				values["hydration_next_at"] = nil
			} else {
				values["hydration_next_at"] = now.Add(hydrationBackoff(nextAttempts))
			}
		}

		if _, err := db.Table("vacancies").
			WhereEq("id", existing.ID).
			Update(ctx, values); err != nil {
			return result, fmt.Errorf("record hydration failure %d: %w", existing.ID, err)
		}
		result.FailedRecorded++
	}

	return result, nil
}

func hydrationBackoff(attempt int) time.Duration {
	switch attempt {
	case 1:
		return time.Hour
	case 2:
		return 6 * time.Hour
	default:
		return 24 * time.Hour
	}
}

func hydrateATSSourceVacancies(
	ctx context.Context,
	cfg services.ScraperConfig,
	source models.VacancySource,
	items []scraper.NormalizedVacancy,
	maxHydrate int,
) {
	if len(items) == 0 || maxHydrate <= 0 {
		return
	}

	now := date.Now(ctx).UTC()
	extIDs := make([]string, 0, len(items))
	for _, item := range items {
		if id := strings.TrimSpace(item.ExternalID); id != "" {
			extIDs = append(extIDs, id)
		}
	}
	if len(extIDs) == 0 {
		return
	}

	rows, err := model.Query[models.Vacancy]().
		WhereEq("source_provider", source.Provider).
		WhereEq("is_active", true).
		WhereIn("external_id", extIDs).
		Where("hydration_attempts", "<", maxHydrationAttempts).
		WhereGroup(func(g *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
			return g.WhereNull("description").OrWhere("description", "=", "")
		}).
		WhereGroup(func(g *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
			return g.WhereNull("hydration_next_at").OrWhere("hydration_next_at", "<=", now)
		}).
		OrderByDesc("id").
		Limit(maxHydrate).
		Get(ctx)
	if err != nil || len(rows) == 0 {
		return
	}

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	updates := make([]HydrationUpdate, 0, len(rows))
	failures := make([]HydrationFailure, 0)
	for idx, row := range rows {
		if row.ExternalID == nil || strings.TrimSpace(*row.ExternalID) == "" {
			continue
		}
		if idx > 0 && cfg.ProviderDelay > 0 {
			timer := time.NewTimer(150 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}

		var rawHTML string
		var fetchErr error
		switch strings.ToLower(strings.TrimSpace(source.Provider)) {
		case models.ScraperProviderWorkable:
			rawHTML, fetchErr = scraper.FetchWorkableDetail(ctx, timeout, source.BoardSlug, *row.ExternalID)
		case models.ScraperProviderSmartRecruiters:
			rawHTML, fetchErr = scraper.FetchSmartRecruitersDetail(ctx, timeout, source.BoardSlug, *row.ExternalID)
		}
		if fetchErr != nil {
			msg := fetchErr.Error()
			permanent := strings.Contains(msg, "HTTP 403") || strings.Contains(msg, "HTTP 404") || strings.Contains(msg, "HTTP 410")
			failures = append(failures, HydrationFailure{ID: row.ID, Permanent: permanent})
			continue
		}
		if strings.TrimSpace(rawHTML) == "" {
			failures = append(failures, HydrationFailure{ID: row.ID, Permanent: true})
			continue
		}
		updates = append(updates, HydrationUpdate{
			ID:          row.ID,
			Description: rawHTML,
		})
	}

	_, _ = ApplyVacancyHydrations(ctx, updates, failures)
}
