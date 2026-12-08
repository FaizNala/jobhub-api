package billingpackages

import (
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/system"
	"app/models"
)

var _ = system.ErrorResponse{}

type PackagesResponse struct {
	Data []models.TopupPackage `json:"data"`
}

// Index lists active AI credit top-up packages ordered by display order.
//
//	@Summary	List top-up packages
//	@Tags		Billing
//	@Produce	json
//	@Success	200	{object}	PackagesResponse
//	@Router		/v1/billing/packages [get]
func Index(r *web.Request) *web.Response {
	packages, err := model.Query[models.TopupPackage]().
		WhereEq("is_active", true).
		OrderBy("sort_order").
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": packages})
}
