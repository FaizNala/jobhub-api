package pipeline

import (
	"errors"
	"log/slog"
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/app/ai"
	"app/app/billing"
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

type GenerateDraftInput struct {
	CVDocumentID   int64  `json:"cv_document_id"`
	IdempotencyKey string `json:"idempotency_key"`
}

func (f *GenerateDraftInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.IdempotencyKey, rule.Max(120)),
	)
}

type GenerateDraftResponse struct {
	Data actions.PipelineDraftExecution `json:"data"`
}

// GenerateDraft generates a stage-aware, CV-grounded email draft and saves it to the pipeline item.
//
//	@Summary	Generate AI email draft for a pipeline item
//	@Tags		Pipeline
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		item	path		int					true	"Pipeline item ID"
//	@Param		payload	body		GenerateDraftInput	false	"Draft generation parameters"
//	@Success	200		{object}	GenerateDraftResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	402		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	409		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Failure	502		{object}	system.ErrorResponse
//	@Failure	503		{object}	system.ErrorResponse
//	@Router		/v1/pipeline/{item}/draft/generate [post]
func GenerateDraft(r *web.Request) *web.Response {
	item, err := model.FromRoute[models.PipelineItem](r, "item")
	if err != nil {
		return web.Fail(err)
	}
	if err := auth.Authorize(r, models.UpdatePipelineItem(&item)); err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[GenerateDraftInput]()
	if err != nil {
		return web.Fail(err)
	}

	user := models.CurrentUser(r)
	outcome, err := actions.ExecuteGeneratePipelineDraft(r, user, &item, actions.GeneratePipelineDraftInput{
		CVDocumentID:   form.CVDocumentID,
		IdempotencyKey: form.IdempotencyKey,
	})
	if err != nil {
		var shortErr *actions.InsufficientAuditCreditsError
		if errors.As(err, &shortErr) {
			reqCredits := max(1, (shortErr.RequiredMicroUSD+models.MicroUSDPerCredit-1)/models.MicroUSDPerCredit)
			availCredits := shortErr.AvailableMicroUSD / models.MicroUSDPerCredit
			return web.JSON(map[string]any{
				"message":           "Insufficient AI credits to generate an email draft. At least 5 credits are required.",
				"required_credits":  reqCredits,
				"available_credits": availCredits,
			}).WithStatus(http.StatusPaymentRequired)
		}
		if errors.Is(err, billing.ErrInsufficientCredits) {
			return web.JSON(map[string]any{
				"message": "Insufficient AI credits to generate an email draft. Top up your wallet or upgrade your plan to continue.",
			}).WithStatus(http.StatusPaymentRequired)
		}
		if errors.Is(err, actions.ErrDraftGenerateInProgress) || errors.Is(err, actions.ErrDraftGenerateKeyConflict) {
			return web.JSON(map[string]any{
				"message": "An email draft generation request with this key is already running or was used for another item.",
			}).WithStatus(http.StatusConflict)
		}
		if errors.Is(err, ai.ErrAINotConfigured) || errors.Is(err, actions.ErrAuditModelNotFound) {
			return web.JSON(map[string]any{
				"message": "AI email drafting service is not configured right now.",
			}).WithStatus(http.StatusServiceUnavailable)
		}
		if errors.Is(err, ai.ErrUpstreamUnavailable) || errors.Is(err, ai.ErrInvalidStructuredOutput) {
			slog.Warn("pipeline email draft generation failed upstream or parse", "user_id", user.ID, "pipeline_item_id", item.ID, "cv_document_id", form.CVDocumentID, "error", err)
			return web.JSON(map[string]any{
				"message": "AI provider could not generate an email draft cleanly. No credits were deducted.",
			}).WithStatus(http.StatusBadGateway)
		}
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": outcome}).WithStatus(http.StatusOK)
}
