package cv

import (
	"cmp"

	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/actions"
	"app/app/ats"
	"app/models"
)

type CalculateInput struct {
	VacancyID          int64    `json:"vacancy_id"`
	JobID              int64    `json:"job_id"`
	CVDocumentID       int64    `json:"cv_document_id"`
	TargetRequirements []string `json:"target_requirements"`
}

func (f *CalculateInput) Rules() validation.Rules {
	return validation.For(f)
}

type ATSResponse struct {
	Data ats.MatchResult `json:"data"`
}

// ScoreATS computes deterministic ATS keyword match metrics without calling an LLM.
//
//	@Summary	Calculate deterministic ATS match score
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		CalculateInput	true	"Target vacancy or requirements"
//	@Success	200		{object}	ATSResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Router		/v1/cv/calculate-ats [post]
func ScoreATS(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	form, err := r.Validate[CalculateInput]()
	if err != nil {
		return web.Fail(err)
	}

	vacancyID := cmp.Or(form.VacancyID, form.JobID)
	if vacancyID <= 0 && len(form.TargetRequirements) == 0 {
		return web.Invalid("job_id", "Either job_id or target_requirements is required.")
	}

	result, err := actions.CalculateATSForDocument(r, user, vacancyID, form.CVDocumentID, form.TargetRequirements)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": result})
}
