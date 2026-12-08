package billing

import (
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/system"
	"app/models"
)

var (
	_ = system.ErrorResponse{}
	_ = system.ValidationErrorResponse{}
)

type PlansResponse struct {
	Data []models.Plan `json:"data"`
}

// Plans lists active subscription plans ordered by price.
//
//	@Summary	List subscription plans
//	@Tags		Billing
//	@Produce	json
//	@Success	200	{object}	PlansResponse
//	@Router		/v1/billing/plans [get]
func Plans(r *web.Request) *web.Response {
	plans, err := model.Query[models.Plan]().
		WhereEq("is_active", true).
		OrderBy("price_cents").
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": plans})
}
