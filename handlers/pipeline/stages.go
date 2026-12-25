package pipeline

import (
	"errors"
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

type StageInput struct {
	Stage        string `json:"stage"`
	CVDocumentID *int64 `json:"cv_document_id"`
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

// UpdateStage changes the Kanban stage of a user's pipeline item.
//
//	@Summary	Update pipeline stage
//	@Tags		Pipeline
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		item	path		int			true	"Pipeline item ID"
//	@Param		payload	body		StageInput	true	"Target stage"
//	@Success	200		{object}	PipelineItemResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Router		/v1/pipeline/{item}/stage [put]
func UpdateStage(r *web.Request) *web.Response {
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

	if err := actions.TransitionPipelineStageWithCV(r, &item, form.Stage, form.CVDocumentID); err != nil {
		if errors.Is(err, actions.ErrPipelineSnapshotLocked) {
			return web.JSON(map[string]any{
				"message": "Cannot change the CV on an applied role with a frozen snapshot.",
			}).WithStatus(http.StatusConflict)
		}
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": item})
}
