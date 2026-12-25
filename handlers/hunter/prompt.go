package hunter

import (
	"errors"
	"io"
	"net/http"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/app/ai"
	"app/app/billing"
	"app/models"
)

const maxHunterAttachmentBytes = 5 << 20

type PromptInput struct {
	SessionID      int64       `json:"session_id"`
	Prompt         string      `json:"prompt"`
	IdempotencyKey string      `json:"idempotency_key"`
	PipelineItemID int64       `json:"pipeline_item_id"`
	VacancyID      int64       `json:"vacancy_id"`
	CVDocumentID   int64       `json:"cv_document_id"`
	AuditID        int64       `json:"audit_id"`
	File           *web.Upload `json:"file"`
}

func (f *PromptInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Prompt, rule.When(f.File == nil, rule.Required, rule.Min(2)), rule.Max(12000)),
		rule.Field(&f.IdempotencyKey, rule.Max(120)),
		rule.Field(&f.File, rule.Max(5120), rule.Extensions("pdf"), rule.Mimes("pdf")),
	)
}

type PromptResponse struct {
	Data actions.HunterExecutionOutcome `json:"data"`
}

// StorePrompt runs Hunter AI discovery synchronously and returns the saved agent reply.
//
//	@Summary	Send Hunter AI prompt (JSON fallback)
//	@Tags		Hunter Agent
//	@Security	BearerAuth
//	@Accept		json,mpfd
//	@Produce	json
//	@Param		payload	body		PromptInput	true	"Hunter prompt payload"
//	@Success	201		{object}	PromptResponse
//	@Success	200		{object}	PromptResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	402		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	409		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Failure	502		{object}	system.ErrorResponse
//	@Failure	503		{object}	system.ErrorResponse
//	@Router		/v1/hunter/prompt [post]
func StorePrompt(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	form, err := r.Validate[PromptInput]()
	if err != nil {
		return web.Fail(err)
	}

	attachment, errResp := readOptionalPDFAttachment(form.File)
	if errResp != nil {
		return errResp
	}

	prep, err := actions.PrepareHunterExecutionWithFocus(
		r,
		user,
		form.SessionID,
		form.Prompt,
		form.IdempotencyKey,
		attachment,
		actions.HunterFocusInput{
			PipelineItemID: form.PipelineItemID,
			VacancyID:      form.VacancyID,
			CVDocumentID:   form.CVDocumentID,
			AuditID:        form.AuditID,
		},
	)
	if err != nil {
		return mapHunterPrepError(err)
	}

	outcome, err := actions.RunHunterExecution(r, prep, actions.HunterStreamCallbacks{})
	if err != nil {
		return mapHunterExecError(err)
	}

	status := http.StatusCreated
	if outcome.Replayed {
		status = http.StatusOK
	}
	return web.JSON(map[string]any{"data": outcome}).WithStatus(status)
}

// StreamPrompt reserves credits up front and streams live Hunter discovery updates as SSE.
//
//	@Summary	Stream Hunter AI discovery via SSE
//	@Tags		Hunter Agent
//	@Security	BearerAuth
//	@Accept		json,mpfd
//	@Produce	text/event-stream
//	@Param		session	path		int			true	"Session ID"
//	@Param		payload	body		PromptInput	true	"Hunter prompt payload"
//	@Success	200		{string}	string		"SSE stream (step, jobs, delta, done, error)"
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	402		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	409		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Failure	503		{object}	system.ErrorResponse
//	@Router		/v1/hunter/sessions/{session}/stream [post]
func StreamPrompt(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	session, failResp := authorizeOwnedSession(r, models.UpdateHunterSession)
	if failResp != nil {
		return failResp
	}

	form, err := r.Validate[PromptInput]()
	if err != nil {
		return web.Fail(err)
	}

	attachment, errResp := readOptionalPDFAttachment(form.File)
	if errResp != nil {
		return errResp
	}

	prep, err := actions.PrepareHunterExecutionWithFocus(
		r,
		user,
		session.ID,
		form.Prompt,
		form.IdempotencyKey,
		attachment,
		actions.HunterFocusInput{
			PipelineItemID: form.PipelineItemID,
			VacancyID:      form.VacancyID,
			CVDocumentID:   form.CVDocumentID,
			AuditID:        form.AuditID,
		},
	)
	if err != nil {
		return mapHunterPrepError(err)
	}

	if prep.ReplayOutcome != nil {
		return web.StreamEvents(func(send func(web.Event) error) error {
			return send(web.Event{Name: "done", Data: prep.ReplayOutcome})
		})
	}

	return web.StreamEvents(func(send func(web.Event) error) error {
		outcome, runErr := actions.RunHunterExecution(r, prep, actions.HunterStreamCallbacks{
			OnStep: func(step models.HunterStatusStep) error {
				return send(web.Event{Name: "step", Data: step})
			},
			OnJobs: func(vacancies []models.Vacancy) error {
				return send(web.Event{Name: "jobs", Data: map[string]any{"jobs": vacancies}})
			},
			OnDelta: func(delta string) error {
				return send(web.Event{Name: "delta", Data: map[string]any{"text": delta}})
			},
		})
		if runErr != nil {
			msg := "Couldn't finish hunting right now. No credits were used."
			if actions.IsHunterPartialSettlement(runErr) {
				msg = "Couldn't finish hunting right now. Only completed AI steps were billed."
			}
			_ = send(web.Event{
				Name: "error",
				Data: map[string]any{
					"message": msg,
				},
			})
			return nil
		}

		return send(web.Event{Name: "done", Data: outcome})
	})
}

func readOptionalPDFAttachment(upload *web.Upload) (*ai.HunterAttachment, *web.Response) {
	if upload == nil {
		return nil, nil
	}
	file, err := upload.Open()
	if err != nil {
		return nil, web.Fail(err)
	}
	data, readErr := io.ReadAll(io.LimitReader(file, maxHunterAttachmentBytes+1))
	_ = file.Close()
	if readErr != nil {
		return nil, web.Fail(readErr)
	}
	if len(data) > maxHunterAttachmentBytes {
		return nil, web.Abortf(http.StatusUnprocessableEntity, "Uploaded PDF exceeds the 5 MB limit.")
	}
	return &ai.HunterAttachment{
		Name: upload.Name,
		Data: data,
	}, nil
}

func mapHunterPrepError(err error) *web.Response {
	var shortErr *actions.InsufficientAuditCreditsError
	if errors.As(err, &shortErr) {
		reqCredits := max(1, (shortErr.RequiredMicroUSD+models.MicroUSDPerCredit-1)/models.MicroUSDPerCredit)
		availCredits := shortErr.AvailableMicroUSD / models.MicroUSDPerCredit
		return web.JSON(map[string]any{
			"message":           "Not enough credits to run Hunter right now.",
			"required_credits":  reqCredits,
			"available_credits": availCredits,
		}).WithStatus(http.StatusPaymentRequired)
	}
	if errors.Is(err, billing.ErrInsufficientCredits) {
		return web.JSON(map[string]any{
			"message": "Not enough credits to run Hunter right now.",
		}).WithStatus(http.StatusPaymentRequired)
	}
	if errors.Is(err, actions.ErrHunterInProgress) {
		return web.JSON(map[string]any{
			"message": "A Hunter request is already running. Please wait a moment.",
		}).WithStatus(http.StatusConflict)
	}
	if errors.Is(err, ai.ErrAINotConfigured) || errors.Is(err, actions.ErrAuditModelNotFound) {
		return web.JSON(map[string]any{
			"message": "Hunter AI service is not configured right now.",
		}).WithStatus(http.StatusServiceUnavailable)
	}
	return web.Fail(err)
}

func mapHunterExecError(err error) *web.Response {
	if errors.Is(err, ai.ErrAINotConfigured) || errors.Is(err, actions.ErrAuditModelNotFound) {
		return web.JSON(map[string]any{
			"message": "Hunter AI service is not configured right now.",
		}).WithStatus(http.StatusServiceUnavailable)
	}
	if errors.Is(err, ai.ErrUpstreamUnavailable) || errors.Is(err, ai.ErrInvalidStructuredOutput) {
		msg := "Couldn't finish hunting right now. No credits were used."
		if actions.IsHunterPartialSettlement(err) {
			msg = "Couldn't finish hunting right now. Only completed AI steps were billed."
		}
		return web.JSON(map[string]any{
			"message": msg,
		}).WithStatus(http.StatusBadGateway)
	}
	return web.Fail(err)
}
