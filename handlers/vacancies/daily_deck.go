package vacancies

import (
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

// DailyDeck returns a personalized Match Deck scored across the user's eligible Role CVs.
//
//	@Summary	Get personalized Daily Match Deck
//	@Tags		Vacancies
//	@Security	BearerAuth
//	@Produce	json
//	@Param		limit			query		int		false	"Max items (1-50, default 20)"
//	@Param		cv_document_id	query		int		false	"Optional owned CV document ID to scope matches"
//	@Param		include_tracked	query		bool	false	"Include vacancies already saved in pipeline"
//	@Success	200				{object}	DailyDeckResponse
//	@Failure	401				{object}	system.ErrorResponse
//	@Failure	404				{object}	system.ErrorResponse
//	@Router		/v1/vacancies/daily-deck [get]
func DailyDeck(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	filters, err := r.Query[DailyDeckFilters]()
	if err != nil {
		return web.Fail(err)
	}

	result, err := actions.BuildDailyMatchDeck(r, user, actions.DailyDeckInput{
		Limit:           filters.Limit,
		CVDocumentID:    filters.CVDocumentID,
		ExcludePipeline: !filters.IncludeTracked,
	})
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": result})
}
