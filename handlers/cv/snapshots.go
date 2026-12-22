package cv

import (
	"net/http"

	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

type CVSnapshotResponse struct {
	Data models.CVSnapshot `json:"data"`
}

// ShowSnapshot retrieves an immutable CV snapshot owned by the authenticated user.
//
//	@Summary	Show a CV snapshot
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Produce	json
//	@Param		snapshot	path		int	true	"CV snapshot ID"
//	@Success	200			{object}	CVSnapshotResponse
//	@Failure	401			{object}	system.ErrorResponse
//	@Failure	404			{object}	system.ErrorResponse
//	@Router		/v1/cv/snapshots/{snapshot} [get]
func ShowSnapshot(r *web.Request) *web.Response {
	snapID, ok := parseRouteID(r, "snapshot")
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	snap, err := actions.FindOwnedCVSnapshot(r, models.CurrentUser(r), snapID)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": snap})
}
