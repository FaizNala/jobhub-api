package vacancies

import (
	"errors"
	"net/http"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

type DeckActionInput struct {
	VacancyID int64  `json:"vacancy_id"`
	Action    string `json:"action"`
}

func (f *DeckActionInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Action, rule.Required, rule.In(models.DeckActionPass, models.DeckActionSave)),
	)
}

type DeckActionResponse struct {
	Data struct {
		Quota actions.DailyDeckQuota `json:"quota"`
	} `json:"data"`
}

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

// StoreDeckAction records a pass or save decision in today's Match Deck and enforces dynamic daily_deck_limit.
//
//	@Summary	Record Match Deck swipe decision
//	@Tags		Vacancies
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		DeckActionInput	true	"Deck decision"
//	@Success	200		{object}	DeckActionResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Failure	429		{object}	system.ErrorResponse
//	@Router		/v1/vacancies/daily-deck/actions [post]
func StoreDeckAction(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	form, err := r.Validate[DeckActionInput]()
	if err != nil {
		return web.Fail(err)
	}
	if form.VacancyID <= 0 {
		return web.Invalid("vacancy_id", "A valid vacancy_id is required.")
	}

	quota, err := actions.RecordDeckAction(r, user, form.VacancyID, form.Action)
	if err != nil {
		if errors.Is(err, actions.ErrDailyDeckLimitReached) {
			return web.JSON(map[string]any{
				"message": "Daily Match Deck limit reached. Upgrade to Pro for more daily curated matches.",
				"quota":   quota,
			}).WithStatus(http.StatusTooManyRequests)
		}
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": map[string]any{"quota": quota}})
}

// DestroyDeckAction undoes today's Match Deck decision for a vacancy and restores 1 slot.
//
//	@Summary	Undo Match Deck swipe decision
//	@Tags		Vacancies
//	@Security	BearerAuth
//	@Produce	json
//	@Param		vacancy	path		int	true	"Vacancy ID"
//	@Success	200		{object}	DeckActionResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Router		/v1/vacancies/daily-deck/actions/{vacancy} [delete]
func DestroyDeckAction(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	vac, err := model.FromRoute[models.Vacancy](r, "vacancy")
	if err != nil {
		return web.Fail(err)
	}
	quota, err := actions.UndoDeckAction(r, user, vac.ID)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": map[string]any{"quota": quota}})
}
