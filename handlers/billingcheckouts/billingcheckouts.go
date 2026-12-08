package billingcheckouts

import (
	"errors"
	"net/http"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/app/billing"
	"app/handlers/system"
	"app/models"
)

var _ = system.ValidationErrorResponse{}

type CheckoutInput struct {
	Kind           string `json:"kind"`
	TargetSlug     string `json:"target_slug"`
	IdempotencyKey string `json:"idempotency_key"`
}

func (f *CheckoutInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Kind, rule.Required, rule.In(models.PaymentKindTopup, models.PaymentKindSubscription)),
		rule.Field(&f.TargetSlug, rule.Required, rule.Max(100)),
		rule.Field(&f.IdempotencyKey, rule.Max(120)),
	)
}

type CheckoutResponse struct {
	Data models.PaymentTransaction `json:"data"`
}

// Store creates an idempotent payment checkout session for a plan upgrade or credit top-up package.
//
//	@Summary	Create billing checkout session
//	@Tags		Billing
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		CheckoutInput	true	"Checkout request"
//	@Success	201		{object}	CheckoutResponse
//	@Success	200		{object}	CheckoutResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Router		/v1/billing/checkout [post]
func Store(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	form, err := r.Validate[CheckoutInput]()
	if err != nil {
		return web.Fail(err)
	}

	tx, created, err := billing.CreateCheckout(r, billing.CheckoutParams{
		User:           user,
		Kind:           form.Kind,
		TargetSlug:     form.TargetSlug,
		IdempotencyKey: form.IdempotencyKey,
	})
	if err != nil {
		if errors.Is(err, billing.ErrTargetNotFound) {
			return web.JSON(map[string]any{"message": "Requested plan or top-up package not found."}).
				WithStatus(http.StatusNotFound)
		}
		if errors.Is(err, billing.ErrUnsupportedKind) {
			return web.Invalid("kind", "Unsupported checkout kind.")
		}
		return web.Fail(err)
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	return web.JSON(map[string]any{"data": tx}).WithStatus(status)
}
