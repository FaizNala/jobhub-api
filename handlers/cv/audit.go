package cv

import (
	"errors"
	"net/http"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/app/ai"
	"app/app/billing"
	"app/models"
)

type AuditInput struct {
	VacancyID      int64  `json:"vacancy_id"`
	CVDocumentID   int64  `json:"cv_document_id"`
	IdempotencyKey string `json:"idempotency_key"`
}

func (f *AuditInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.IdempotencyKey, rule.Max(120)),
	)
}

type AuditsResponse struct {
	Data actions.CVAuditDashboard `json:"data"`
}

type AuditExecutionResponse struct {
	Data actions.CVAuditExecution `json:"data"`
}

// IndexAudits returns the user's saved AI CV audit history alongside current tier and credit quote metadata.
//
//	@Summary	List saved CV audits and AI quote
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Produce	json
//	@Success	200	{object}	AuditsResponse
//	@Failure	401	{object}	system.ErrorResponse
//	@Router		/v1/cv/audits [get]
func IndexAudits(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	dashboard, err := actions.LoadCVAuditDashboard(r, user)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{
		"data": dashboard,
	})
}

// StoreAudit executes an atomic credit-backed AI CV review against the user's profile and optional target vacancy.
//
//	@Summary	Run AI deep CV audit
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		AuditInput	true	"Audit parameters"
//	@Success	201		{object}	AuditExecutionResponse
//	@Success	200		{object}	AuditExecutionResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	402		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	409		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Failure	502		{object}	system.ErrorResponse
//	@Failure	503		{object}	system.ErrorResponse
//	@Router		/v1/cv/audit [post]
func StoreAudit(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	form, err := r.Validate[AuditInput]()
	if err != nil {
		return web.Fail(err)
	}

	outcome, err := actions.ExecuteCVAuditForDocument(r, user, form.VacancyID, form.CVDocumentID, form.IdempotencyKey)
	if err != nil {
		var shortErr *actions.InsufficientAuditCreditsError
		if errors.As(err, &shortErr) {
			reqCredits := max(1, (shortErr.RequiredMicroUSD+models.MicroUSDPerCredit-1)/models.MicroUSDPerCredit)
			availCredits := shortErr.AvailableMicroUSD / models.MicroUSDPerCredit
			return web.JSON(map[string]any{
				"message":           "Insufficient AI credits for this audit. Top up your wallet or upgrade your plan to continue.",
				"required_credits":  reqCredits,
				"available_credits": availCredits,
			}).WithStatus(http.StatusPaymentRequired)
		}
		if errors.Is(err, billing.ErrInsufficientCredits) {
			return web.JSON(map[string]any{
				"message": "Insufficient AI credits. Top up your wallet or upgrade your plan to continue.",
			}).WithStatus(http.StatusPaymentRequired)
		}
		if errors.Is(err, actions.ErrAuditInProgress) {
			return web.JSON(map[string]any{
				"message": "A CV audit with this request key is already in progress.",
			}).WithStatus(http.StatusConflict)
		}
		if errors.Is(err, ai.ErrAINotConfigured) || errors.Is(err, actions.ErrAuditModelNotFound) {
			return web.JSON(map[string]any{
				"message": "AI review service is not configured right now.",
			}).WithStatus(http.StatusServiceUnavailable)
		}
		if errors.Is(err, ai.ErrUpstreamUnavailable) || errors.Is(err, ai.ErrInvalidStructuredOutput) {
			return web.JSON(map[string]any{
				"message": "AI provider could not complete the review cleanly. No credits were deducted.",
			}).WithStatus(http.StatusBadGateway)
		}
		return web.Fail(err)
	}

	status := http.StatusCreated
	if outcome.Replayed {
		status = http.StatusOK
	}

	return web.JSON(map[string]any{"data": outcome}).WithStatus(status)
}
