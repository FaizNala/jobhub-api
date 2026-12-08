package billingledger

import (
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/system"
	"app/models"
)

var _ = system.ErrorResponse{}

type LedgerFilters struct {
	Limit int `json:"limit"`
}

type LedgerResponse struct {
	Data []models.CreditLedgerEntry `json:"data"`
}

// Index returns the authenticated user's immutable credit ledger history newest first.
//
//	@Summary	List credit ledger entries
//	@Tags		Billing
//	@Security	BearerAuth
//	@Produce	json
//	@Param		limit	query		int	false	"Max entries (1-100)"
//	@Success	200		{object}	LedgerResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Router		/v1/billing/ledger [get]
func Index(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	filters, err := r.Query[LedgerFilters]()
	if err != nil {
		return web.Fail(err)
	}

	limit := filters.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}

	entries, err := model.Query[models.CreditLedgerEntry]().
		WhereEq("user_id", user.ID).
		OrderByDesc("id").
		Limit(limit).
		Get(r)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": entries})
}
