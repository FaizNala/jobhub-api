package pipelinenotes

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

type NoteInput struct {
	Note string `json:"note"`
}

func (f *NoteInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Note, rule.Required, rule.Max(2000)),
	)
}

// Store appends a candidate note to a user's pipeline item.
//
//	@Summary	Add pipeline note
//	@Tags		Pipeline
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		item	path		int			true	"Pipeline item ID"
//	@Param		payload	body		NoteInput	true	"Note text"
//	@Success	200		{object}	pipeline.PipelineItemResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Router		/v1/pipeline/{item}/notes [post]
func Store(r *web.Request) *web.Response {
	item, err := model.FromRoute[models.PipelineItem](r, "item")
	if err != nil {
		return web.Fail(err)
	}
	if err := auth.Authorize(r, models.UpdatePipelineItem(&item)); err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[NoteInput]()
	if err != nil {
		return web.Fail(err)
	}

	if err := actions.AppendPipelineNote(r, &item, form.Note); err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": item})
}
