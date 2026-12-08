package billingwallets

import (
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/system"
	"app/models"
)

var _ = system.ErrorResponse{}

type WalletResponse struct {
	Data actions.BillingWalletSnapshot `json:"data"`
}

// Show retrieves the authenticated user's active subscription plan and credit wallet balances.
//
//	@Summary	Show billing wallet and subscription
//	@Tags		Billing
//	@Security	BearerAuth
//	@Produce	json
//	@Success	200	{object}	WalletResponse
//	@Failure	401	{object}	system.ErrorResponse
//	@Router		/v1/billing/wallet [get]
func Show(r *web.Request) *web.Response {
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
