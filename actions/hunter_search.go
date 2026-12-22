package actions

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"go.laravel.com/model"

	"app/app/ai"
	"app/app/scraper"
	"app/models"
)

func searchHunterVacancies(ctx context.Context, intent ai.HunterIntent) ([]models.Vacancy, error) {
	runQuery := func(withCategory, withWorkplace, withLocation, withKeywords bool) ([]models.Vacancy, error) {
		q := model.Query[models.Vacancy]().WhereEq("is_active", true)

		if withWorkplace && intent.WorkplaceType != "" {
			q = q.WhereEq("workplace_type", intent.WorkplaceType)
		}
		if withCategory && intent.Category != "" {
			q = q.WhereEq("category", intent.Category)
		}
		if withLocation && intent.Location != "" && !strings.EqualFold(intent.Location, "remote") {
			countryCode := scraper.InferCountryCode(intent.Location)
			locPattern := "%" + intent.Location + "%"
			if countryCode != nil {
				cc := *countryCode
				q = q.WhereGroup(func(group *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
					group = group.WhereEq("country_code", cc).OrWhereLike("location", locPattern, false)
					if intent.WorkplaceType == "" || intent.WorkplaceType == models.WorkplaceRemote {
						group = group.OrWhereGroup(func(rem *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
							return rem.WhereEq("workplace_type", models.WorkplaceRemote).WhereNull("country_code")
						})
					}
					return group
				})
			} else {
				q = q.WhereLike("location", locPattern, false)
			}
		}

		candidates, err := q.OrderByDesc("is_featured").OrderByDesc("id").Limit(120).Get(ctx)
		if err != nil {
			return nil, err
		}
		if !withKeywords || len(intent.Keywords) == 0 {
			if len(candidates) > 8 {
				return candidates[:8], nil
			}
			return candidates, nil
		}

		return filterAndRankHunterVacancies(candidates, intent.Keywords, 8), nil
	}

	items, err := runQuery(true, true, true, true)
	if err != nil {
		return nil, fmt.Errorf("search hunter vacancies: %w", err)
	}
	if len(items) > 0 {
		return items, nil
	}

	if intent.Category != "" {
		if relaxed, rErr := runQuery(false, true, true, true); rErr == nil && len(relaxed) > 0 {
			return relaxed, nil
		}
	}
	if (intent.WorkplaceType != "" || intent.Location != "") && len(intent.Keywords) > 0 {
		if relaxed, rErr := runQuery(false, false, false, true); rErr == nil && len(relaxed) > 0 {
			return relaxed, nil
		}
	}

	return []models.Vacancy{}, nil
}

type scoredVacancy struct {
	vacancy models.Vacancy
	score   int
}

func filterAndRankHunterVacancies(candidates []models.Vacancy, keywords []string, limit int) []models.Vacancy {
	normKeywords := make([]string, 0, len(keywords))
	for _, kw := range keywords {
		if k := strings.ToLower(strings.TrimSpace(kw)); k != "" {
			normKeywords = append(normKeywords, k)
		}
	}
	if len(normKeywords) == 0 {
		if len(candidates) > limit {
			return candidates[:limit]
		}
		return candidates
	}

	scored := make([]scoredVacancy, 0, len(candidates))
	for _, v := range candidates {
		if s := scoreVacancyByKeywords(v, normKeywords); s > 0 {
			scored = append(scored, scoredVacancy{vacancy: v, score: s})
		}
	}
	slices.SortStableFunc(scored, func(a, b scoredVacancy) int {
		return cmp.Compare(b.score, a.score)
	})

	out := make([]models.Vacancy, 0, min(len(scored), limit))
	for _, entry := range scored {
		out = append(out, entry.vacancy)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func scoreVacancyByKeywords(v models.Vacancy, keywords []string) int {
	titleLower := strings.ToLower(v.Title)
	companyLower := strings.ToLower(v.Company)
	tagsLower := strings.ToLower(strings.Join(v.Tags.V, " "))
	reqsLower := strings.ToLower(strings.Join(v.Requirements.V, " "))
	descLower := ""
	if v.Description != nil {
		descLower = strings.ToLower(*v.Description)
	}

	total := 0
	for _, kw := range keywords {
		hit := 0
		if strings.Contains(titleLower, kw) {
			hit += 4
		}
		if strings.Contains(tagsLower, kw) {
			hit += 3
		}
		if strings.Contains(reqsLower, kw) {
			hit += 2
		}
		if strings.Contains(companyLower, kw) {
			hit += 2
		}
		if descLower != "" && strings.Contains(descLower, kw) {
			hit += 1
		}
		total += hit
	}
	return total
}

func buildLegacySearchSummaryPrompt(vacancies []models.Vacancy) string {
	if len(vacancies) == 0 {
		return "The vacancy search returned 0 active matches. Reply naturally in the user's language and suggest 1 practical adjustment."
	}
	var b strings.Builder
	b.WriteString("Matched active vacancies from database:\n")
	for i, v := range vacancies {
		fmt.Fprintf(&b, "%d. #%d %s @ %s (%s, %s, %s)\n", i+1, v.ID, v.Title, v.Company, v.Location, v.WorkplaceType, v.Salary)
	}
	b.WriteString("Summarize these matches naturally in the user's language.")
	return b.String()
}

func enqueueHunterDemand(ctx context.Context, intent ai.HunterIntent) {
	query := strings.TrimSpace(strings.Join(intent.Keywords, " "))
	if query == "" {
		query = intent.Category
	}
	if query == "" {
		return
	}
	_ = RecordScrapeDemand(ctx, ScrapeDemandInput{
		Query:         query,
		Location:      intent.Location,
		CountryCode:   scraper.InferCountryCode(intent.Location),
		WorkplaceType: intent.WorkplaceType,
		Category:      intent.Category,
	})
}

func pluralizeRole(n int) string {
	if n == 1 {
		return "role"
	}
	return "roles"
}
