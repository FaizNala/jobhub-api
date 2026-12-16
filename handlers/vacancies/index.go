package vacancies

import (
	"cmp"
	"slices"
	"strings"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

// Index lists active vacancies with category, search, limit, and offset filters.
//
//	@Summary	List job vacancies
//	@Tags		Vacancies
//	@Produce	json
//	@Param		category		query		string	false	"Category filter (all, remote, tech, product, design, marketing, sales, finance, operations, general)"
//	@Param		search			query		string	false	"Search by title, company, or location"
//	@Param		country			query		string	false	"ISO-2 country code filter (e.g. ID, SG, US)"
//	@Param		workplace_type	query		string	false	"Workplace type filter (Remote, Hybrid, On-Site)"
//	@Param		include_remote	query		bool	false	"Include worldwide Remote roles with country filter (default true)"
//	@Param		limit			query		int		false	"Max items (1-100)"
//	@Param		offset			query		int		false	"Offset"
//	@Success	200				{object}	VacanciesResponse
//	@Router		/v1/vacancies [get]
func Index(r *web.Request) *web.Response {
	filters, err := r.Query[ListFilters]()
	if err != nil {
		return web.Fail(err)
	}

	baseQuery := func() *model.Builder[models.Vacancy] {
		q := model.Query[models.Vacancy]().WhereEq("is_active", true)

		category := strings.ToLower(strings.TrimSpace(filters.Category))
		if category != "" && category != "all" {
			if category == "remote" {
				q = q.WhereEq("workplace_type", models.WorkplaceRemote)
			} else {
				q = q.WhereEq("category", category)
			}
		}

		if wp := strings.TrimSpace(filters.WorkplaceType); wp != "" {
			q = q.WhereEq("workplace_type", wp)
		}

		if search := strings.TrimSpace(filters.Search); search != "" {
			pattern := "%" + search + "%"
			q = q.WhereGroup(func(inner *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
				return inner.WhereLike("title", pattern, false).
					OrWhereLike("company", pattern, false).
					OrWhereLike("location", pattern, false)
			})
		}

		return q
	}

	limit := filters.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	offset := max(0, filters.Offset)

	var profile *models.CandidateProfile
	if token := strings.TrimSpace(r.BearerToken()); token != "" {
		if user, uErr := actions.FindUserByBearerToken(r, token); uErr == nil && user != nil {
			if p, pErr := model.Query[models.CandidateProfile]().WhereEq("user_id", user.ID).First(r); pErr == nil {
				profile = &p
			}
		}
	}

	cc := strings.ToUpper(strings.TrimSpace(filters.Country))
	includeRemote := filters.IncludeRemote == nil || *filters.IncludeRemote
	if cc != "" && includeRemote {
		exact, exactErr := baseQuery().WhereEq("country_code", cc).OrderByDesc("is_featured").OrderByDesc("posted_at").OrderByDesc("id").Limit(150).Get(r)
		if exactErr != nil {
			return web.Fail(exactErr)
		}
		remote, remErr := baseQuery().WhereEq("workplace_type", models.WorkplaceRemote).WhereNull("country_code").OrderByDesc("is_featured").OrderByDesc("posted_at").OrderByDesc("id").Limit(100).Get(r)
		if remErr != nil {
			return web.Fail(remErr)
		}

		if profile == nil {
			sortVacanciesNewestFirst(exact)
			exact = diversifyVacanciesByCompany(exact, 2)
			sortVacanciesNewestFirst(remote)
			remote = diversifyVacanciesByCompany(remote, 2)
		}

		items := make([]models.Vacancy, 0, len(exact)+len(remote))
		items = append(items, exact...)
		items = append(items, remote...)
		if profile != nil {
			items = actions.RankVacanciesForProfile(items, profile)
		}
		if offset >= len(items) {
			return web.JSON(map[string]any{"data": []models.Vacancy{}})
		}
		end := min(len(items), offset+limit)
		return web.JSON(map[string]any{"data": items[offset:end]})
	}

	query := baseQuery()
	if cc != "" {
		query = query.WhereEq("country_code", cc)
	}
	query = query.OrderByDesc("is_featured").OrderByDesc("posted_at").OrderByDesc("id")
	if profile == nil {
		windowSize := max(offset+limit, 150)
		items, qErr := query.Limit(windowSize).Get(r)
		if qErr != nil {
			return web.Fail(qErr)
		}
		sortVacanciesNewestFirst(items)
		diversified := diversifyVacanciesByCompany(items, 2)
		if offset >= len(diversified) {
			return web.JSON(map[string]any{"data": []models.Vacancy{}})
		}
		end := min(len(diversified), offset+limit)
		return web.JSON(map[string]any{"data": diversified[offset:end]})
	}

	items, qErr := query.Limit(100).Get(r)
	if qErr != nil {
		return web.Fail(qErr)
	}
	ranked := actions.RankVacanciesForProfile(items, profile)
	if offset >= len(ranked) {
		return web.JSON(map[string]any{"data": []models.Vacancy{}})
	}
	end := min(len(ranked), offset+limit)
	return web.JSON(map[string]any{"data": ranked[offset:end]})
}

// Show retrieves a single job vacancy by ID.
//
//	@Summary	Show a job vacancy
//	@Tags		Vacancies
//	@Produce	json
//	@Param		vacancy	path		int	true	"Vacancy ID"
//	@Success	200		{object}	VacancyResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Router		/v1/vacancies/{vacancy} [get]
func Show(r *web.Request) *web.Response {
	vacancy, err := model.FromRoute[models.Vacancy](r, "vacancy")
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": vacancy})
}

func sortVacanciesNewestFirst(items []models.Vacancy) {
	slices.SortStableFunc(items, func(a, b models.Vacancy) int {
		if a.IsFeatured != b.IsFeatured {
			if a.IsFeatured {
				return -1
			}
			return 1
		}
		aDate, bDate := "", ""
		if a.PostedAt != nil {
			aDate = strings.TrimSpace(*a.PostedAt)
		}
		if b.PostedAt != nil {
			bDate = strings.TrimSpace(*b.PostedAt)
		}
		if aDate != bDate {
			if aDate == "" {
				return 1
			}
			if bDate == "" {
				return -1
			}
			return strings.Compare(bDate, aDate)
		}
		return cmp.Compare(b.ID, a.ID)
	})
}

func diversifyVacanciesByCompany(items []models.Vacancy, maxPerRound int) []models.Vacancy {
	if len(items) <= maxPerRound || maxPerRound <= 0 {
		return items
	}

	queues := make(map[string][]models.Vacancy)
	order := make([]string, 0)
	for _, item := range items {
		key := strings.ToLower(strings.TrimSpace(item.Company))
		if _, exists := queues[key]; !exists {
			order = append(order, key)
		}
		queues[key] = append(queues[key], item)
	}

	out := make([]models.Vacancy, 0, len(items))
	for len(out) < len(items) {
		for _, key := range order {
			q := queues[key]
			if len(q) == 0 {
				continue
			}
			take := min(maxPerRound, len(q))
			out = append(out, q[:take]...)
			queues[key] = q[take:]
		}
	}
	return out
}
