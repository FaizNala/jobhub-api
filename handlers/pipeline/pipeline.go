package pipeline

import (
	"cmp"
	"errors"
	"net/http"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/system"
	"app/models"
)

var _ = system.ValidationErrorResponse{}

type ListFilters struct {
	Stage string `json:"stage"`
}

type StoreInput struct {
	VacancyID    int64    `json:"vacancy_id"`
	JobID        int64    `json:"job_id"`
	CVDocumentID *int64   `json:"cv_document_id"`
	Stage        string   `json:"stage"`
	Notes        []string `json:"notes"`
}

func (f *StoreInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Stage, rule.In(
			models.StageScouted,
			models.StageShortlisted,
			models.StageApplied,
			models.StageInterviewing,
			models.StageOffered,
			models.StageRejected,
		)),
	)
}

type PipelineListResponse struct {
	Data []models.PipelineItem `json:"data"`
}

type PipelineItemResponse struct {
	Data models.PipelineItem `json:"data"`
}

// Index lists the current user's pipeline items filtered by stage.
//
//	@Summary	List pipeline items
//	@Tags		Pipeline
//	@Security	BearerAuth
//	@Produce	json
//	@Param		stage	query		string	false	"Stage filter"
//	@Success	200		{object}	PipelineListResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Router		/v1/pipeline [get]
func Index(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	filters, err := r.Query[ListFilters]()
	if err != nil {
		return web.Fail(err)
	}

	query := model.Query[models.PipelineItem]().
		WhereEq("user_id", user.ID).
		With("vacancy")

	stage := strings.ToLower(strings.TrimSpace(filters.Stage))
	if stage != "" && stage != "all" {
		query = query.WhereEq("stage", stage)
	}

	items, err := query.OrderByDesc("updated_at").OrderByDesc("id").Get(r)
	if err != nil {
		return web.Fail(err)
	}

	actions.RefreshPipelineScores(r, user, items)
	return web.JSON(map[string]any{"data": items})
}

// Show retrieves a single pipeline item owned by the current user.
//
//	@Summary	Show a pipeline item
//	@Tags		Pipeline
//	@Security	BearerAuth
//	@Produce	json
//	@Param		item	path		int	true	"Pipeline item ID"
//	@Success	200		{object}	PipelineItemResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Router		/v1/pipeline/{item} [get]
func Show(r *web.Request) *web.Response {
	item, err := model.FromRoute[models.PipelineItem](r, "item")
	if err != nil {
		return web.Fail(err)
	}
	if err := auth.Authorize(r, models.ViewPipelineItem(&item)); err != nil {
		return web.Fail(err)
	}

	if vacancy, findErr := model.Find[models.Vacancy](r, item.VacancyID); findErr == nil {
		item.Vacancy = &vacancy
	}

	single := []models.PipelineItem{item}
	actions.RefreshPipelineScores(r, models.CurrentUser(r), single)
	return web.JSON(map[string]any{"data": single[0]})
}

// Store adds a vacancy to the current user's pipeline or updates an existing entry.
//
//	@Summary	Add vacancy to pipeline
//	@Tags		Pipeline
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		StoreInput	true	"Pipeline item payload"
//	@Success	200		{object}	PipelineItemResponse
//	@Success	201		{object}	PipelineItemResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Router		/v1/pipeline [post]
func Store(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	form, err := r.Validate[StoreInput]()
	if err != nil {
		return web.Fail(err)
	}

	vacancyID := cmp.Or(form.VacancyID, form.JobID)
	if vacancyID <= 0 {
		return web.Invalid("vacancy_id", "A valid vacancy_id or job_id is required.")
	}

	item, created, err := actions.UpsertPipelineItemWithCV(r, user, vacancyID, form.Stage, form.Notes, form.CVDocumentID)
	if err != nil {
		if errors.Is(err, actions.ErrPipelineSnapshotLocked) {
			return web.JSON(map[string]any{
				"message": "Cannot change the CV on an applied role with a frozen snapshot.",
			}).WithStatus(http.StatusConflict)
		}
		return web.Fail(err)
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	return web.JSON(map[string]any{"data": item}).WithStatus(status)
}

// Destroy deletes a pipeline item owned by the current user.
//
//	@Summary	Remove pipeline item
//	@Tags		Pipeline
//	@Security	BearerAuth
//	@Param		item	path	int	true	"Pipeline item ID"
//	@Success	204
//	@Failure	401	{object}	system.ErrorResponse
//	@Failure	404	{object}	system.ErrorResponse
//	@Router		/v1/pipeline/{item} [delete]
func Destroy(r *web.Request) *web.Response {
	item, err := model.FromRoute[models.PipelineItem](r, "item")
	if err != nil {
		return web.Fail(err)
	}
	if err := auth.Authorize(r, models.DeletePipelineItem(&item)); err != nil {
		return web.Fail(err)
	}

	if err := model.Delete(r, &item); err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}
