package cv

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"go.laravel.com/model"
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

type ApplyAuditInput struct {
	RewriteIndices  []int    `json:"rewrite_indices"`
	AddKeywords     []string `json:"add_keywords"`
	ExpectedVersion *int     `json:"expected_version"`
}

func (f *ApplyAuditInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.RewriteIndices, rule.Max(10)),
		rule.Field(&f.AddKeywords, rule.Max(20)),
	)
}

type AuditsResponse struct {
	Data actions.CVAuditDashboard `json:"data"`
}

type AuditDetailResponse struct {
	Data actions.CVAuditView `json:"data"`
}

type AuditExecutionResponse struct {
	Data actions.CVAuditExecution `json:"data"`
}

type ApplyAuditResponse struct {
	Data actions.ApplyCVAuditFixesResult `json:"data"`
}

// IndexAudits returns the user's saved AI CV audit history alongside current tier and credit quote metadata.
//
//	@Summary	List saved CV audits and AI quote
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Produce	json
//	@Param		cv_document_id	query		int	false	"Filter by CV document ID"
//	@Param		vacancy_id		query		int	false	"Filter by vacancy ID"
//	@Success	200				{object}	AuditsResponse
//	@Failure	401				{object}	system.ErrorResponse
//	@Router		/v1/cv/audits [get]
func IndexAudits(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	var cvDocID, vacancyID int64
	if raw := r.URL.Query().Get("cv_document_id"); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			cvDocID = parsed
		}
	}
	if raw := r.URL.Query().Get("vacancy_id"); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			vacancyID = parsed
		}
	}
	dashboard, err := actions.LoadCVAuditDashboardFiltered(r, user, cvDocID, vacancyID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{
		"data": dashboard,
	})
}

// ShowAudit returns a single owned CV audit enriched with staleness and apply eligibility flags.
//
//	@Summary	Get single CV audit detail
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Produce	json
//	@Param		audit	path		int	true	"Audit ID"
//	@Success	200		{object}	AuditDetailResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Router		/v1/cv/audits/{audit} [get]
func ShowAudit(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	audit, err := model.FromRoute[models.CVAudit](r, "audit")
	if err != nil {
		return web.Fail(err)
	}
	if audit.UserID != user.ID {
		return web.Abort(http.StatusNotFound)
	}
	view, err := actions.LoadCVAuditView(r, user, audit.ID)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": view})
}

// ApplyAudit applies selected bullet rewrites and keywords from a saved audit at zero AI credit cost.
//
//	@Summary	Apply saved CV audit fixes (0 credits)
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		audit	path		int				true	"Audit ID"
//	@Param		payload	body		ApplyAuditInput	false	"Rewrite indices and keywords to apply"
//	@Success	200		{object}	ApplyAuditResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	403		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	409		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Router		/v1/cv/audits/{audit}/apply [post]
func ApplyAudit(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	audit, err := model.FromRoute[models.CVAudit](r, "audit")
	if err != nil {
		return web.Fail(err)
	}
	if audit.UserID != user.ID {
		return web.Abort(http.StatusNotFound)
	}
	form, err := r.Validate[ApplyAuditInput]()
	if err != nil {
		return web.Fail(err)
	}

	result, err := actions.ApplyCVAuditFixes(r, user, audit.ID, actions.ApplyCVAuditFixesInput{
		RewriteIndices:  form.RewriteIndices,
		AddKeywords:     form.AddKeywords,
		ExpectedVersion: form.ExpectedVersion,
		ApplyAll:        len(form.RewriteIndices) == 0 && len(form.AddKeywords) == 0,
	})
	if err != nil {
		if errors.Is(err, actions.ErrCVDocumentReadOnly) {
			return web.JSON(map[string]any{
				"message": "This CV is read-only under your current plan. Upgrade or switch to an active CV to apply fixes.",
			}).WithStatus(http.StatusForbidden)
		}
		if errors.Is(err, actions.ErrCVVersionConflict) {
			return web.JSON(map[string]any{
				"message": "This CV was edited after the audit loaded. Refresh and try again.",
			}).WithStatus(http.StatusConflict)
		}
		if errors.Is(err, actions.ErrTailoredCVEntityLock) {
			return web.JSON(map[string]any{
				"message": "Tailored CVs cannot add new entities not in the base CV.",
			}).WithStatus(http.StatusUnprocessableEntity)
		}
		if errors.Is(err, actions.ErrAuditTargetCVMissing) {
			return web.JSON(map[string]any{
				"message": "The CV linked to this audit is no longer available.",
			}).WithStatus(http.StatusNotFound)
		}
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": result})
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
		if errors.Is(err, actions.ErrAuditEmptyCV) {
			return web.JSON(map[string]any{
				"message": "Add content to your CV before running an AI deep audit.",
			}).WithStatus(http.StatusUnprocessableEntity)
		}
		if errors.Is(err, actions.ErrTailoredAuditVacancyMismatch) {
			return web.JSON(map[string]any{
				"message": "A tailored CV can only be audited against its target vacancy.",
			}).WithStatus(http.StatusUnprocessableEntity)
		}
		if errors.Is(err, actions.ErrTailorVacancyDetailsPending) {
			return web.JSON(map[string]any{
				"message": "Full job description isn't available yet. Try again in a moment or open the original posting.",
			}).WithStatus(http.StatusUnprocessableEntity)
		}
		if errors.Is(err, actions.ErrTailorVacancyDetailsUnavailable) {
			return web.JSON(map[string]any{
				"message": "This listing doesn't include a job description or requirements to audit against.",
			}).WithStatus(http.StatusUnprocessableEntity)
		}
		if errors.Is(err, actions.ErrAuditInProgress) || errors.Is(err, actions.ErrAuditKeyConflict) {
			return web.JSON(map[string]any{
				"message": "A CV audit with this request key is already in progress or used for another target.",
			}).WithStatus(http.StatusConflict)
		}
		if errors.Is(err, ai.ErrAINotConfigured) || errors.Is(err, actions.ErrAuditModelNotFound) {
			return web.JSON(map[string]any{
				"message": "AI review service is not configured right now.",
			}).WithStatus(http.StatusServiceUnavailable)
		}
		if errors.Is(err, ai.ErrUpstreamUnavailable) || errors.Is(err, ai.ErrInvalidStructuredOutput) {
			slog.Warn("cv audit failed", "user_id", user.ID, "cv_document_id", form.CVDocumentID, "vacancy_id", form.VacancyID, "err", err)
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
