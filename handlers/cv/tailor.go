package cv

import (
	"cmp"
	"errors"
	"log/slog"
	"net/http"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/app/ai"
	"app/app/billing"
	"app/models"
)

type TailorInput struct {
	VacancyID          int64  `json:"vacancy_id"`
	JobID              int64  `json:"job_id"`
	SourceCVID         int64  `json:"source_cv_id"`
	AuditID            int64  `json:"audit_id"`
	CustomInstructions string `json:"custom_instructions"`
	IdempotencyKey     string `json:"idempotency_key"`
}

func (f *TailorInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.CustomInstructions, rule.Max(400)),
		rule.Field(&f.IdempotencyKey, rule.Max(120)),
	)
}

type TailorExecutionResponse struct {
	Data actions.CVTailorExecution `json:"data"`
}

// StoreTailor generates or refreshes a grounded AI tailored CV for a specific active vacancy.
//
//	@Summary	Tailor a CV for a target vacancy
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		TailorInput	true	"Tailoring parameters"
//	@Success	201		{object}	TailorExecutionResponse
//	@Success	200		{object}	TailorExecutionResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	402		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Failure	502		{object}	system.ErrorResponse
//	@Failure	503		{object}	system.ErrorResponse
//	@Router		/v1/cv/tailor [post]
func StoreTailor(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	form, err := r.Validate[TailorInput]()
	if err != nil {
		return web.Fail(err)
	}

	vacancyID := cmp.Or(form.VacancyID, form.JobID)
	if vacancyID <= 0 {
		return web.Invalid("vacancy_id", "A valid vacancy_id or job_id is required.")
	}

	outcome, err := actions.ExecuteCVTailor(r, user, actions.TailorCVInput{
		VacancyID:          vacancyID,
		SourceCVID:         form.SourceCVID,
		AuditID:            form.AuditID,
		CustomInstructions: form.CustomInstructions,
		IdempotencyKey:     form.IdempotencyKey,
	})
	if err != nil {
		var shortErr *actions.InsufficientAuditCreditsError
		if errors.As(err, &shortErr) {
			reqCredits := max(1, (shortErr.RequiredMicroUSD+models.MicroUSDPerCredit-1)/models.MicroUSDPerCredit)
			availCredits := shortErr.AvailableMicroUSD / models.MicroUSDPerCredit
			return web.JSON(map[string]any{
				"message":           "Insufficient AI credits to tailor a CV. At least 25 credits are required.",
				"required_credits":  reqCredits,
				"available_credits": availCredits,
			}).WithStatus(http.StatusPaymentRequired)
		}
		if errors.Is(err, billing.ErrInsufficientCredits) {
			return web.JSON(map[string]any{
				"message": "Insufficient AI credits to tailor a CV. Top up your wallet or upgrade your plan to continue.",
			}).WithStatus(http.StatusPaymentRequired)
		}
		if errors.Is(err, actions.ErrTailorInProgress) || errors.Is(err, actions.ErrAuditKeyConflict) {
			return web.JSON(map[string]any{
				"message": "A CV tailoring request with this key is already running or was used for another target.",
			}).WithStatus(http.StatusConflict)
		}
		if errors.Is(err, actions.ErrTailorSourceRequired) {
			return web.JSON(map[string]any{
				"message": "Create or fill a base CV before tailoring for a vacancy.",
			}).WithStatus(http.StatusUnprocessableEntity)
		}
		if errors.Is(err, actions.ErrTailorSourceMustBeBase) {
			return web.JSON(map[string]any{
				"message": "Only a base Role CV can be used as the tailoring source.",
			}).WithStatus(http.StatusUnprocessableEntity)
		}
		if errors.Is(err, actions.ErrTailorVacancyDetailsPending) {
			return web.JSON(map[string]any{
				"message": "Full job description isn't available yet. Try again in a moment or open the original posting.",
			}).WithStatus(http.StatusUnprocessableEntity)
		}
		if errors.Is(err, actions.ErrTailorVacancyDetailsUnavailable) {
			return web.JSON(map[string]any{
				"message": "This listing doesn't include a job description or requirements to tailor against.",
			}).WithStatus(http.StatusUnprocessableEntity)
		}
		if errors.Is(err, ai.ErrAINotConfigured) || errors.Is(err, actions.ErrAuditModelNotFound) {
			return web.JSON(map[string]any{
				"message": "AI tailoring service is not configured right now.",
			}).WithStatus(http.StatusServiceUnavailable)
		}
		if errors.Is(err, ai.ErrUpstreamUnavailable) || errors.Is(err, ai.ErrInvalidStructuredOutput) {
			slog.Warn("cv tailor failed upstream or parse", "user_id", user.ID, "vacancy_id", vacancyID, "source_cv_id", form.SourceCVID, "error", err)
			return web.JSON(map[string]any{
				"message": "AI provider could not complete CV tailoring cleanly. No credits were deducted.",
			}).WithStatus(http.StatusBadGateway)
		}
		return web.Fail(err)
	}

	status := http.StatusCreated
	if outcome.Updated {
		status = http.StatusOK
	}
	return web.JSON(map[string]any{"data": outcome}).WithStatus(status)
}
