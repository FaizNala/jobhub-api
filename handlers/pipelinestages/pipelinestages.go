package pipelinestages

import (
	"go.laravel.com/auth"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/pipeline"
	"app/handlers/system"
	"app/models"
)

var (
	_ = pipeline.PipelineItemResponse{}
	_ = system.ValidationErrorResponse{}
)

type StageInput struct {
	Stage string `json:"stage"`
}

func (f *StageInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Stage, rule.Required, rule.In(
			models.StageScouted,
			models.StageShortlisted,
			models.StageApplied,
			models.StageInterviewing,
			models.StageOffered,
			models.StageRejected,
		)),
	)
}

// Update changes the Kanban stage of a user's pipeline item.
//
//	@Summary	Update pipeline stage
//	@Tags		Pipeline
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		item	path		int			true	"Pipeline item ID"
//	@Param		payload	body		StageInput	true	"Target stage"
//	@Success	200		{object}	pipeline.PipelineItemResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Router		/v1/pipeline/{item}/stage [put]
func Update(r *web.Request) *web.Response {
	item, err := model.FromRoute[models.PipelineItem](r, "item")
	if err != nil {
		return web.Fail(err)
	}
	if err := auth.Authorize(r, models.UpdatePipelineItem(&item)); err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[StageInput]()
	if err != nil {
		return web.Fail(err)
	}

	if err := actions.TransitionPipelineStage(r, &item, form.Stage); err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": item})
}
