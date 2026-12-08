package billing

import (
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

type WalletResponse struct {
	Data actions.BillingWalletSnapshot `json:"data"`
}

// Wallet retrieves the authenticated user's active subscription plan and credit wallet balances.
//
//	@Summary	Show billing wallet and subscription
//	@Tags		Billing
//	@Security	BearerAuth
//	@Produce	json
//	@Success	200	{object}	WalletResponse
//	@Failure	401	{object}	system.ErrorResponse
//	@Router		/v1/billing/wallet [get]
func Wallet(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	subView, walletView, err := actions.LoadBillingSnapshot(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{
		"data": actions.BillingWalletSnapshot{
			Subscription: subView,
			Wallet:       walletView,
		},
	})
}
