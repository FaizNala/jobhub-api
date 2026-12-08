package billing

import (
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// HasCredits guards AI routes so users with empty wallets receive HTTP 402 before execution.
type HasCredits struct {
	MinMicroUSD int64
}

func (m HasCredits) Handle(r *web.Request, next web.Next) *web.Response {
	user := models.CurrentUser(r)
	if user == nil {
		return web.JSON(map[string]any{"message": "Unauthenticated."}).WithStatus(http.StatusUnauthorized)
	}

	wallet, err := model.Query[models.CreditWallet]().WhereEq("user_id", user.ID).First(r)
	if err != nil {
		if db.IsNotFound(err) {
			return paymentRequiredResponse()
		}
		return web.Fail(err)
	}

	minRequired := max(1, m.MinMicroUSD)
	if wallet.AvailableMicroUSD() < minRequired {
		return paymentRequiredResponse()
	}

	return next(r)
}

func paymentRequiredResponse() *web.Response {
	return web.JSON(map[string]any{
		"message": "Insufficient AI credits. Top up your wallet or upgrade your plan to continue.",
	}).WithStatus(http.StatusPaymentRequired)
}
