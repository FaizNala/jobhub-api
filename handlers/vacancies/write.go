package vacancies

import (
	"cmp"
	"net/http"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/app/scraper"
	"app/handlers/system"
	"app/models"
)

var _ = system.ValidationErrorResponse{}

// Store creates a new job vacancy record.
//
//	@Summary	Create a job vacancy
//	@Tags		Vacancies
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		VacancyInput	true	"Vacancy payload"
//	@Success	201		{object}	VacancyResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Router		/v1/vacancies [post]
func Store(r *web.Request) *web.Response {
	if err := auth.Authorize(r, models.ManageVacancies()); err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[VacancyInput]()
	if err != nil {
		return web.Fail(err)
	}

	now := date.Now(r).UTC()
	vacancy := models.Vacancy{
		Title:           strings.TrimSpace(form.Title),
		Company:         strings.TrimSpace(form.Company),
		CompanyInitial:  deriveCompanyInitial(form.CompanyInitial, form.Company),
		Location:        strings.TrimSpace(form.Location),
		WorkplaceType:   form.WorkplaceType,
		EmploymentType:  form.EmploymentType,
		Salary:          strings.TrimSpace(form.Salary),
		Category:        strings.ToLower(strings.TrimSpace(form.Category)),
		Tags:            db.NewJSON(nonNilStrings(form.Tags)),
		CardVariant:     cmp.Or(strings.TrimSpace(form.CardVariant), "default"),
		BrandColor:      form.BrandColor,
		IsFeatured:      form.IsFeatured,
		InterviewStages: db.NewJSON(toModelStages(form.InterviewStages)),
		Description:     form.Description,
		Requirements:    db.NewJSON(nonNilStrings(form.Requirements)),
		PostedAt:        form.PostedAt,
		PostedAtTS:      scraper.ParsePostedAtTS(form.PostedAt, now),
		SourceProvider:  "manual",
		IsActive:        true,
	}
	if err := model.Create(r, &vacancy); err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": vacancy}).WithStatus(http.StatusCreated)
}

// Update modifies an existing job vacancy.
//
//	@Summary	Update a job vacancy
//	@Tags		Vacancies
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		vacancy	path		int				true	"Vacancy ID"
//	@Param		payload	body		UpdateVacancyInput	true	"Fields to update"
//	@Success	200		{object}	VacancyResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Router		/v1/vacancies/{vacancy} [put]
func Update(r *web.Request) *web.Response {
	if err := auth.Authorize(r, models.ManageVacancies()); err != nil {
		return web.Fail(err)
	}
	vacancy, err := model.FromRoute[models.Vacancy](r, "vacancy")
	if err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[UpdateVacancyInput]()
	if err != nil {
		return web.Fail(err)
	}

	values := db.Values{
		"title":           form.Title,
		"company":         form.Company,
		"company_initial": form.CompanyInitial,
		"location":        form.Location,
		"workplace_type":  form.WorkplaceType,
		"employment_type": form.EmploymentType,
		"salary":          form.Salary,
		"category":        form.Category,
		"card_variant":    form.CardVariant,
		"brand_color":     form.BrandColor,
		"is_featured":     form.IsFeatured,
		"description":     form.Description,
		"posted_at":       form.PostedAt,
	}
	if postedAt, ok := form.PostedAt.Get(); ok {
		values["posted_at_ts"] = scraper.ParsePostedAtTS(postedAt, date.Now(r).UTC())
	}
	if v, ok := form.Tags.Get(); ok {
		values["tags"] = db.NewJSON(nonNilStrings(v))
	}
	if v, ok := form.Requirements.Get(); ok {
		values["requirements"] = db.NewJSON(nonNilStrings(v))
	}
	if v, ok := form.InterviewStages.Get(); ok {
		values["interview_stages"] = db.NewJSON(toModelStages(v))
	}

	if err := model.Update(r, &vacancy, values); err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": vacancy})
}

// Destroy deletes an existing job vacancy.
//
//	@Summary	Delete a job vacancy
//	@Tags		Vacancies
//	@Security	BearerAuth
//	@Param		vacancy	path	int	true	"Vacancy ID"
//	@Success	204
//	@Failure	401	{object}	system.ErrorResponse
//	@Failure	404	{object}	system.ErrorResponse
//	@Router		/v1/vacancies/{vacancy} [delete]
func Destroy(r *web.Request) *web.Response {
	if err := auth.Authorize(r, models.ManageVacancies()); err != nil {
		return web.Fail(err)
	}
	vacancy, err := model.FromRoute[models.Vacancy](r, "vacancy")
	if err != nil {
		return web.Fail(err)
	}

	if err := model.Delete(r, &vacancy); err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

func deriveCompanyInitial(explicit, company string) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		return trimmed
	}
	if trimmed := strings.TrimSpace(company); trimmed != "" {
		return strings.ToUpper(trimmed[:1])
	}
	return "J"
}

func nonNilStrings(items []string) []string {
	if items == nil {
		return []string{}
	}
	return items
}

func toModelStages(stages []InterviewStageInput) []models.InterviewStage {
	if len(stages) == 0 {
		return []models.InterviewStage{}
	}
	out := make([]models.InterviewStage, len(stages))
	for i, s := range stages {
		out[i] = models.InterviewStage{
			StageNumber:  s.StageNumber,
			Title:        s.Title,
			Description:  s.Description,
			Duration:     s.Duration,
			ColorVariant: cmp.Or(s.ColorVariant, "lime"),
		}
	}
	return out
}
