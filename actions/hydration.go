package actions

import (
	"context"
	"fmt"
	"log/slog"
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

const (
	maxHydrationAttempts = 3
	// Teaser rows shorter than this with no requirements still need detail hydration.
	teaserMaxRunes = 280
	// Match both blank descriptions and short teasers lacking extracted requirements.
	needsHydrationSQL = "(description IS NULL OR btrim(description) = '' OR (length(description) < 280 AND jsonb_array_length(COALESCE(requirements, '[]'::jsonb)) = 0))"
)

type HydrationCandidate struct {
	ID             int64  `json:"id"`
	SourceProvider string `json:"source_provider"`
	ExternalID     string `json:"external_id"`
	RawURL         string `json:"raw_url"`
	Title          string `json:"title"`
	Company        string `json:"company"`
}

type HydrationUpdate struct {
	ID             int64    `json:"id"`
	Description    string   `json:"description"`
	Requirements   []string `json:"requirements"`
	Salary         string   `json:"salary,omitempty"`
	WorkplaceType  string   `json:"workplace_type,omitempty"`
	EmploymentType string   `json:"employment_type,omitempty"`
}

type HydrationFailure struct {
	ID        int64 `json:"id"`
	Permanent bool  `json:"permanent"`
}

type HydrationResult struct {
	Hydrated       int `json:"hydrated"`
	FailedRecorded int `json:"failed_recorded"`
}

func isVacancyUnhydratedOrTeaser(v models.Vacancy) bool {
	if v.Description == nil || strings.TrimSpace(*v.Description) == "" {
		return true
	}
	return utf8.RuneCountInString(strings.TrimSpace(*v.Description)) < teaserMaxRunes && len(v.Requirements.V) == 0
}

// ListUnhydratedVacanciesByIDs returns eligible unhydrated rows for prioritized vacancy IDs.
func ListUnhydratedVacanciesByIDs(ctx context.Context, ids []int64, limit int) ([]HydrationCandidate, error) {
	if len(ids) == 0 {
		return []HydrationCandidate{}, nil
	}
	safeLimit := min(max(limit, 1), 100)
	cleanIDs := make([]int64, 0, min(len(ids), safeLimit))
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if id > 0 {
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				cleanIDs = append(cleanIDs, id)
				if len(cleanIDs) >= safeLimit {
					break
				}
			}
		}
	}
	if len(cleanIDs) == 0 {
		return []HydrationCandidate{}, nil
	}

	rows, err := model.Query[models.Vacancy]().
		WhereEq("is_active", true).
		WhereIn("id", cleanIDs).
		Where("source_provider", "!=", "manual").
		WhereNotNull("raw_url").
		Where("raw_url", "!=", "").
		WhereNotNull("external_id").
		Where("external_id", "!=", "").
		Where("hydration_attempts", "<", maxHydrationAttempts).
		WhereRaw(needsHydrationSQL).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("query prioritized unhydrated vacancies: %w", err)
	}

	byID := make(map[int64]HydrationCandidate, len(rows))
	for _, row := range rows {
		rawURL := strings.TrimSpace(*row.RawURL)
		extID := strings.TrimSpace(*row.ExternalID)
		if rawURL == "" || extID == "" {
			continue
		}
		byID[row.ID] = HydrationCandidate{
			ID:             row.ID,
			SourceProvider: row.SourceProvider,
			ExternalID:     extID,
			RawURL:         rawURL,
			Title:          row.Title,
			Company:        row.Company,
		}
	}

	out := make([]HydrationCandidate, 0, len(byID))
	for _, id := range cleanIDs {
		if cand, ok := byID[id]; ok {
			out = append(out, cand)
		}
	}
	return out, nil
}

// ListUnhydratedVacancies distributes newest eligible unhydrated or teaser vacancies fairly across providers.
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
		WhereNotNull("external_id").
		Where("external_id", "!=", "").
		Where("hydration_attempts", "<", maxHydrationAttempts).
		WhereRaw(needsHydrationSQL).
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
			WhereNotNull("external_id").
			Where("external_id", "!=", "").
			Where("hydration_attempts", "<", maxHydrationAttempts).
			WhereRaw(needsHydrationSQL).
			WhereGroup(func(g *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
				return g.WhereNull("hydration_next_at").OrWhere("hydration_next_at", "<=", now)
			}).
			OrderByRaw("posted_at_ts DESC NULLS LAST").
			OrderByDesc("id").
			Limit(safeLimit).
			Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("query unhydrated vacancies for %s: %w", provider, err)
		}
		if len(rows) == 0 {
			continue
		}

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
		if utf8.RuneCountInString(cleaned) < 20 {
			nextAttempts := existing.HydrationAttempts + 1
			values := db.Values{
				"hydration_attempts": nextAttempts,
				"updated_at":         now,
			}
			if nextAttempts >= maxHydrationAttempts {
				values["hydration_next_at"] = nil
			} else {
				values["hydration_next_at"] = now.Add(hydrationBackoff(nextAttempts))
			}
			if _, err := db.Table("vacancies").
				WhereEq("id", existing.ID).
				Update(ctx, values); err != nil {
				return result, fmt.Errorf("backoff short hydration %d: %w", existing.ID, err)
			}
			result.FailedRecorded++
			continue
		}

		reqs := scraper.DedupeStrings(u.Requirements, 10)
		if len(reqs) == 0 {
			reqs = scraper.ExtractRequirements(u.Description)
		}

		category := scraper.InferCategory(existing.Category, existing.Title, "")
		tags := scraper.ExtractSkillTags(existing.Tags.V, existing.Title, cleaned)
		applyEmail := existing.ApplyEmail
		if applyEmail == nil {
			applyEmail = scraper.ExtractApplyEmail(cleaned)
		}

		// Prevent genuinely short listings (e.g. concise UMKM posts with no bullets) from looping forever.
		nextAttempts := 0
		if utf8.RuneCountInString(cleaned) < teaserMaxRunes && len(reqs) == 0 {
			nextAttempts = maxHydrationAttempts
		}

		values := db.Values{
			"category":           category,
			"description":        cleaned,
			"requirements":       db.NewJSON(reqs),
			"tags":               db.NewJSON(tags),
			"apply_email":        applyEmail,
			"hydration_attempts": nextAttempts,
			"hydration_next_at":  nil,
			"updated_at":         now,
		}

		// Backfill structured salary only when missing so numeric feed salaries are never downgraded.
		if existing.SalaryMin == nil && existing.SalaryMax == nil {
			parsedSalary := scraper.ParseSalary(u.Salary, cleaned)
			if parsedSalary.Min != nil || parsedSalary.Max != nil {
				values["salary"] = parsedSalary.Display
				values["salary_min"] = parsedSalary.Min
				values["salary_max"] = parsedSalary.Max
				values["salary_currency"] = parsedSalary.Currency
				values["salary_period"] = parsedSalary.Period
			}
		}

		if existing.WorkplaceType == models.WorkplaceOnSite && strings.TrimSpace(u.WorkplaceType) != "" {
			inferredWP := scraper.InferWorkplaceType(u.WorkplaceType, "", "")
			if inferredWP != models.WorkplaceOnSite {
				values["workplace_type"] = inferredWP
			}
		}
		if existing.EmploymentType == models.EmploymentFullTime && strings.TrimSpace(u.EmploymentType) != "" {
			inferredEmp := scraper.InferEmploymentType(u.EmploymentType)
			if inferredEmp != models.EmploymentFullTime {
				values["employment_type"] = inferredEmp
			}
		}

		if _, err := db.Table("vacancies").
			WhereEq("id", existing.ID).
			Update(ctx, values); err != nil {
			return result, fmt.Errorf("update hydrated vacancy %d: %w", existing.ID, err)
		}
		result.Hydrated++
	}

	for _, f := range failures {
		existing, err := model.Query[models.Vacancy]().WhereEq("id", f.ID).First(ctx)
		if err != nil {
			continue
		}
		if !isVacancyUnhydratedOrTeaser(existing) {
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
		WhereRaw(needsHydrationSQL).
		WhereGroup(func(g *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
			return g.WhereNull("hydration_next_at").OrWhere("hydration_next_at", "<=", now)
		}).
		OrderByRaw("posted_at_ts DESC NULLS LAST").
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
				if len(updates) > 0 || len(failures) > 0 {
					flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
					if _, flushErr := ApplyVacancyHydrations(flushCtx, updates, failures); flushErr != nil {
						slog.Warn("flush partial ATS hydrations failed", "provider", source.Provider, "error", flushErr)
					}
					cancel()
				}
				return
			case <-timer.C:
			}
		}

		var rawHTML string
		var reqs []string
		var fetchErr error
		switch strings.ToLower(strings.TrimSpace(source.Provider)) {
		case models.ScraperProviderWorkable:
			rawHTML, reqs, fetchErr = scraper.FetchWorkableDetail(ctx, timeout, source.BoardSlug, *row.ExternalID)
		case models.ScraperProviderSmartRecruiters:
			rawHTML, reqs, fetchErr = scraper.FetchSmartRecruitersDetail(ctx, timeout, source.BoardSlug, *row.ExternalID)
		}
		if fetchErr != nil {
			msg := fetchErr.Error()
			permanent := strings.Contains(msg, "HTTP 404") || strings.Contains(msg, "HTTP 410")
			failures = append(failures, HydrationFailure{ID: row.ID, Permanent: permanent})
			continue
		}
		if strings.TrimSpace(rawHTML) == "" {
			failures = append(failures, HydrationFailure{ID: row.ID, Permanent: false})
			continue
		}
		updates = append(updates, HydrationUpdate{
			ID:           row.ID,
			Description:  rawHTML,
			Requirements: reqs,
		})
	}

	if _, applyErr := ApplyVacancyHydrations(ctx, updates, failures); applyErr != nil {
		slog.Warn("apply ATS hydrations failed", "provider", source.Provider, "board", source.BoardSlug, "error", applyErr)
	}
}
