package vacancies

import (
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
		exact, exactErr := baseQuery().WhereEq("country_code", cc).OrderByDesc("is_featured").OrderByDesc("id").Limit(100).Get(r)
		if exactErr != nil {
			return web.Fail(exactErr)
		}
		remote, remErr := baseQuery().WhereEq("workplace_type", models.WorkplaceRemote).WhereNull("country_code").OrderByDesc("is_featured").OrderByDesc("id").Limit(100).Get(r)
		if remErr != nil {
			return web.Fail(remErr)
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
	query = query.OrderByDesc("is_featured").OrderByDesc("id")
	if profile == nil {
		if offset > 0 {
			query = query.Offset(offset)
		}
		items, qErr := query.Limit(limit).Get(r)
		if qErr != nil {
			return web.Fail(qErr)
		}
		return web.JSON(map[string]any{"data": items})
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
