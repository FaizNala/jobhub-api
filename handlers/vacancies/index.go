package vacancies

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

// Index lists active vacancies using indexed SQL filtering, full-text search, and pagination.
//
//	@Summary	List job vacancies
//	@Tags		Vacancies
//	@Produce	json
//	@Param		category		query		string	false	"Category filter (all, remote, tech, product, design, marketing, sales, finance, operations, general)"
//	@Param		search			query		string	false	"Search by title, company, or location"
//	@Param		country			query		string	false	"ISO-2 country code filter (e.g. ID, SG, US)"
//	@Param		workplace_type	query		string	false	"Workplace type filter (Remote, Hybrid, On-Site)"
//	@Param		include_remote	query		bool	false	"Include worldwide Remote roles with country filter (default true)"
//	@Param		cv_document_id	query		int		false	"Optional owned CV document ID to score and apply workplace overrides"
//	@Param		limit			query		int		false	"Max items (1-100)"
//	@Param		offset			query		int		false	"Offset"
//	@Success	200				{object}	VacanciesResponse
//	@Failure	404				{object}	system.ErrorResponse
//	@Router		/v1/vacancies [get]
func Index(r *web.Request) *web.Response {
	filters, err := r.Query[ListFilters]()
	if err != nil {
		return web.Fail(err)
	}

	limit := filters.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	offset := max(0, filters.Offset)

	var (
		profile     *models.CandidateProfile
		eligibleCVs []models.CVDocument
		hasAuth     bool
	)
	if token := strings.TrimSpace(r.BearerToken()); token != "" {
		if user, uErr := actions.FindUserByBearerToken(r, token); uErr == nil && user != nil {
			loadedProfile, cvs, _, _, loadErr := actions.LoadUserMatchingCVs(r, user, filters.CVDocumentID)
			if loadErr != nil {
				return web.Fail(loadErr)
			}
			profile = loadedProfile
			eligibleCVs = cvs
			hasAuth = true
		}
	}

	explicitWorkplace := strings.TrimSpace(filters.WorkplaceType)
	var cvWorkplaces []string
	if explicitWorkplace == "" && filters.CVDocumentID > 0 && len(eligibleCVs) == 1 && eligibleCVs[0].WorkplaceTypesOverride != nil {
		cvWorkplaces = eligibleCVs[0].WorkplaceTypesOverride.V
	}

	cc := strings.ToUpper(strings.TrimSpace(filters.Country))
	includeRemote := filters.IncludeRemote == nil || *filters.IncludeRemote
	search := strings.TrimSpace(filters.Search)

	var allowedCountries []string
	if cc != "" {
		allowedCountries = []string{cc}
	} else if hasAuth && profile != nil {
		for code := range actions.ExtractProfileCountries(profile) {
			allowedCountries = append(allowedCountries, code)
		}
		slices.Sort(allowedCountries)
	}

	buildQuery := func(useFullText bool) *model.Builder[models.Vacancy] {
		q := model.Query[models.Vacancy]().WhereEq("is_active", true)

		category := strings.ToLower(strings.TrimSpace(filters.Category))
		if category != "" && category != "all" {
			if category == "remote" {
				q = q.WhereEq("workplace_type", models.WorkplaceRemote)
			} else {
				q = q.WhereEq("category", category)
			}
		}

		if explicitWorkplace != "" {
			q = q.WhereEq("workplace_type", explicitWorkplace)
		} else if len(cvWorkplaces) > 0 {
			q = q.WhereIn("workplace_type", cvWorkplaces)
		}

		if len(allowedCountries) > 0 {
			if includeRemote {
				q = q.WhereGroup(func(inner *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
					return inner.WhereIn("country_code", allowedCountries).OrWhereGroup(func(rem *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
						return rem.WhereEq("workplace_type", models.WorkplaceRemote).WhereNull("country_code")
					})
				})
			} else {
				q = q.WhereIn("country_code", allowedCountries)
			}
		}

		if search != "" {
			if useFullText {
				ft := db.FullText{
					Columns: []string{"title", "company", "location"},
					Terms:   search,
				}
				q = q.WhereFullText(ft).OrderByRelevance(ft)
			} else {
				pattern := "%" + search + "%"
				q = q.WhereGroup(func(inner *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
					return inner.WhereLike("title", pattern, false).
						OrWhereLike("company", pattern, false).
						OrWhereLike("location", pattern, false)
				})
			}
		}

		return q.OrderByDesc("is_featured").
			OrderByRaw("posted_at_ts DESC NULLS LAST").
			OrderByDesc("id")
	}

	useWideRankedPool := hasAuth && search == "" && offset == 0
	queryLimit := limit
	if useWideRankedPool {
		queryLimit = max(limit*4, 200)
	}

	var (
		items []models.Vacancy
		qErr  error
	)
	categoryFilter := strings.ToLower(strings.TrimSpace(filters.Category))
	if useWideRankedPool && explicitWorkplace == "" && len(cvWorkplaces) == 0 && (categoryFilter == "" || categoryFilter == "all") {
		targetCountries := make(map[string]struct{}, len(allowedCountries))
		for _, code := range allowedCountries {
			targetCountries[code] = struct{}{}
		}
		items, qErr = actions.LoadRelevantCandidatePool(r, profile, eligibleCVs, targetCountries, queryLimit)
	} else {
		items, qErr = buildQuery(search != "").Limit(queryLimit).Offset(offset).Get(r)
	}
	if qErr != nil {
		return web.Fail(qErr)
	}

	// Fall back once to substring LIKE for short single-word prefix searches that miss full-text stems.
	if search != "" && offset == 0 && len(items) == 0 && len(search) >= 2 && !strings.Contains(search, " ") {
		if fallback, fbErr := buildQuery(false).Limit(limit).Offset(offset).Get(r); fbErr == nil {
			items = fallback
		}
	}

	if hasAuth && len(items) > 0 {
		actions.AnnotateVacanciesWithMatchMeta(items, profile, eligibleCVs)
		if search == "" {
			freshCutoff := time.Now().UTC().Add(-3 * time.Minute)
			slices.SortStableFunc(items, func(a, b models.Vacancy) int {
				aScore, bScore := 0, 0
				if a.MatchMeta != nil {
					aScore = a.MatchMeta.Score
				}
				if b.MatchMeta != nil {
					bScore = b.MatchMeta.Score
				}
				if aScore != bScore {
					return cmp.Compare(bScore, aScore)
				}
				// Place hydrated listings slightly ahead of freshly scouted shells on equal fit score.
				aFreshShell := (a.Description == nil || strings.TrimSpace(*a.Description) == "") &&
					len(a.Requirements.V) == 0 && a.HydrationAttempts == 0 && a.CreatedAt.UTC().After(freshCutoff)
				bFreshShell := (b.Description == nil || strings.TrimSpace(*b.Description) == "") &&
					len(b.Requirements.V) == 0 && b.HydrationAttempts == 0 && b.CreatedAt.UTC().After(freshCutoff)
				if aFreshShell != bFreshShell {
					if aFreshShell {
						return 1
					}
					return -1
				}
				return 0
			})
			if useWideRankedPool && len(items) > limit {
				items = items[:limit]
			}
		}
	} else if search == "" && len(items) > 2 {
		items = actions.CapConsecutiveCompany(items, 2)
	}
	if items == nil {
		items = []models.Vacancy{}
	}
	return web.JSON(map[string]any{"data": items})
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
	if refreshed, ok := actions.HydrateVacancyOnDemand(r, &vacancy); ok && refreshed != nil {
		vacancy = *refreshed
	}

	return web.JSON(map[string]any{"data": vacancy})
}
