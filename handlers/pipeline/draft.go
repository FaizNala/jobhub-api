package pipeline

import (
	"go.laravel.com/auth"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

type DraftInput struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

func (f *DraftInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.To, rule.Max(254)),
		rule.Field(&f.Subject, rule.Max(200)),
		rule.Field(&f.Body, rule.Max(4000)),
	)
}

// UpdateDraft stores or clears the candidate email draft attached to a pipeline item.
//
//	@Summary	Update pipeline item email draft
//	@Tags		Pipeline
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		item	path		int			true	"Pipeline item ID"
//	@Param		payload	body		DraftInput	true	"Email draft fields"
//	@Success	200		{object}	PipelineItemResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Router		/v1/pipeline/{item}/draft [put]
func UpdateDraft(r *web.Request) *web.Response {
	item, err := model.FromRoute[models.PipelineItem](r, "item")
	if err != nil {
		return web.Fail(err)
	}
	if err := auth.Authorize(r, models.UpdatePipelineItem(&item)); err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[DraftInput]()
	if err != nil {
		return web.Fail(err)
	}

	draft := models.PipelineEmailDraft{
		To:      form.To,
		Subject: form.Subject,
		Body:    form.Body,
	}
	if err := actions.UpdatePipelineDraft(r, &item, draft); err != nil {
		return web.Fail(err)
	}

	single := []models.PipelineItem{item}
	actions.RefreshPipelineScores(r, models.CurrentUser(r), single)
	return web.JSON(map[string]any{"data": single[0]})
}
