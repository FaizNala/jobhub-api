package billingwebhooks

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"go.laravel.com/web"

	"app/app/billing"
	"app/handlers/system"
	"app/models"
	"app/services"
)

var _ = system.ErrorResponse{}

type WebhookPayload struct {
	ExternalOrderID string `json:"external_order_id"`
	Status          string `json:"status"`
}

type WebhookResponse struct {
	Data struct {
		Transaction *models.PaymentTransaction `json:"transaction"`
		Credited    bool                       `json:"credited"`
	} `json:"data"`
}

// Store verifies provider webhook HMAC signature and idempotently settles payment transactions.
//
//	@Summary	Handle payment gateway webhook
//	@Tags		Billing
//	@Accept		json
//	@Produce	json
//	@Param		provider			path		string			true	"Payment provider"
//	@Param		X-JobHub-Signature	header		string			true	"HMAC-SHA256 hex digest (sha256=...)"
//	@Param		payload				body		WebhookPayload	true	"Webhook event payload"
//	@Success	200					{object}	WebhookResponse
//	@Failure	401					{object}	system.ErrorResponse
//	@Failure	404					{object}	system.ErrorResponse
//	@Failure	422					{object}	system.ValidationErrorResponse
//	@Router		/v1/billing/webhook/{provider} [post]
func Store(r *web.Request) *web.Response {
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		return web.Fail(err)
	}

	secret := services.From(r).Billing.WebhookSecret
	sig := r.Header.Get("X-JobHub-Signature")
	if !billing.VerifyWebhookSignature(secret, sig, rawBody) {
		return web.JSON(map[string]any{"message": "Invalid webhook signature."}).
			WithStatus(http.StatusUnauthorized)
	}

	var parsed WebhookPayload
	if err := json.Unmarshal(rawBody, &parsed); err != nil {
		return web.Invalid("payload", "Malformed JSON webhook payload.")
	}
	if parsed.ExternalOrderID == "" {
		return web.Invalid("external_order_id", "external_order_id is required.")
	}

	var rawMap map[string]any
	_ = json.Unmarshal(rawBody, &rawMap)

	tx, credited, err := billing.SettlePaymentWebhook(r, billing.WebhookEvent{
		Provider:        r.PathValue("provider"),
		ExternalOrderID: parsed.ExternalOrderID,
		Status:          parsed.Status,
		RawPayload:      rawMap,
	})
	if err != nil {
		if errors.Is(err, billing.ErrTransactionNotFound) {
			return web.JSON(map[string]any{"message": "Transaction not found."}).
				WithStatus(http.StatusNotFound)
		}
		return web.Fail(err)
	}

	return web.JSON(map[string]any{
		"data": map[string]any{
			"transaction": tx,
			"credited":    credited,
		},
	})
}
