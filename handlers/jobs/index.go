package jobs

import (
	"strings"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// Index lists active vacancies with category, search, limit, and offset filters.
//
//	@Summary	List job vacancies
//	@Tags		Jobs
//	@Produce	json
//	@Param		category	query		string	false	"Category filter (all, remote, tech, design, finance)"
//	@Param		search		query		string	false	"Search by title, company, or location"
//	@Param		limit		query		int		false	"Max items (1-100)"
//	@Param		offset		query		int		false	"Offset"
//	@Success	200			{object}	VacanciesResponse
//	@Router		/v1/jobs [get]
func Index(r *web.Request) *web.Response {
	filters, err := r.Query[ListFilters]()
	if err != nil {
		return web.Fail(err)
	}

	query := model.Query[models.Vacancy]().WhereEq("is_active", true)

	category := strings.ToLower(strings.TrimSpace(filters.Category))
	if category != "" && category != "all" {
		if category == "remote" {
			query = query.WhereEq("workplace_type", models.WorkplaceRemote)
		} else {
			query = query.WhereEq("category", category)
		}
	}

	if search := strings.TrimSpace(filters.Search); search != "" {
		pattern := "%" + search + "%"
		query = query.WhereGroup(func(q *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
			return q.WhereLike("title", pattern, false).
				OrWhereLike("company", pattern, false).
				OrWhereLike("location", pattern, false)
		})
	}

	limit := filters.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	query = query.OrderByDesc("is_featured").OrderByDesc("id").Limit(limit)
	if filters.Offset > 0 {
		query = query.Offset(filters.Offset)
	}

	items, err := query.Get(r)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": items})
}

// Show retrieves a single job vacancy by ID.
//
//	@Summary	Show a job vacancy
//	@Tags		Jobs
//	@Produce	json
//	@Param		vacancy	path		int	true	"Vacancy ID"
//	@Success	200		{object}	VacancyResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Router		/v1/jobs/{vacancy} [get]
func Show(r *web.Request) *web.Response {
	vacancy, err := model.FromRoute[models.Vacancy](r, "vacancy")
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": vacancy})
}
