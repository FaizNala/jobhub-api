package hunter

import (
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/system"
	"app/models"
)

var _ = system.ErrorResponse{}

type CreateSessionInput struct {
	Title        string                     `json:"title"`
	FocusContext *models.HunterSessionFocus `json:"focus_context,omitempty"`
}

type UpdateSessionInput struct {
	FocusContext *models.HunterSessionFocus `json:"focus_context"`
	ClearFocus   bool                       `json:"clear_focus"`
}

type SessionsResponse struct {
	Data []models.HunterSession `json:"data"`
}

type SessionResponse struct {
	Data models.HunterSession `json:"data"`
}

type MessagesResponse struct {
	Data []models.HunterMessage `json:"data"`
}

// IndexSessions lists all Hunter chat sessions owned by the current user.
//
//	@Summary	List Hunter sessions
//	@Tags		Hunter Agent
//	@Security	BearerAuth
//	@Produce	json
//	@Success	200	{object}	SessionsResponse
//	@Failure	401	{object}	system.ErrorResponse
//	@Router		/v1/hunter/sessions [get]
func IndexSessions(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	sessions, err := actions.ListHunterSessions(r, user)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": sessions})
}

// StoreSession creates a new Hunter conversation session for the current user.
//
//	@Summary	Create Hunter session
//	@Tags		Hunter Agent
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		CreateSessionInput	false	"Session title"
//	@Success	201		{object}	SessionResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Router		/v1/hunter/sessions [post]
func StoreSession(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	input, err := r.Validate[CreateSessionInput]()
	if err != nil {
		return web.Fail(err)
	}

	session, err := actions.CreateHunterSessionWithFocus(r, user, input.Title, input.FocusContext)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": session}).WithStatus(http.StatusCreated)
}

// UpdateSession persists updated focus_context metadata on an owned Hunter session.
//
//	@Summary	Update Hunter session focus
//	@Tags		Hunter Agent
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		session	path		int					true	"Session ID"
//	@Param		payload	body		UpdateSessionInput	true	"Focus context update"
//	@Success	200		{object}	SessionResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Router		/v1/hunter/sessions/{session} [patch]
func UpdateSession(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	session, failResp := authorizeOwnedSession(r, models.UpdateHunterSession)
	if failResp != nil {
		return failResp
	}

	input, err := r.Validate[UpdateSessionInput]()
	if err != nil {
		return web.Fail(err)
	}

	nextFocus := input.FocusContext
	if input.ClearFocus {
		nextFocus = nil
	}
	updated, err := actions.UpdateHunterSessionFocus(r, user, session.ID, nextFocus)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": updated})
}

func authorizeOwnedSession(
	r *web.Request,
	ability func(*models.HunterSession) auth.Ability[models.User],
) (*models.HunterSession, *web.Response) {
	session, err := model.FromRoute[models.HunterSession](r, "session")
	if err != nil {
		return nil, web.Fail(err)
	}
	if err := auth.Authorize(r, ability(&session)); err != nil {
		return nil, web.Fail(err)
	}
	return &session, nil
}

// DestroySession deletes an owned Hunter session and its messages.
//
//	@Summary	Delete Hunter session
//	@Tags		Hunter Agent
//	@Security	BearerAuth
//	@Param		session	path	int	true	"Session ID"
//	@Success	204
//	@Failure	401	{object}	system.ErrorResponse
//	@Failure	404	{object}	system.ErrorResponse
//	@Router		/v1/hunter/sessions/{session} [delete]
func DestroySession(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	session, failResp := authorizeOwnedSession(r, models.DeleteHunterSession)
	if failResp != nil {
		return failResp
	}

	if err := actions.DeleteHunterSession(r, user, session.ID); err != nil {
		return web.Fail(err)
	}
	return web.NoContent()
}

// IndexMessages lists persisted messages inside an owned Hunter session.
//
//	@Summary	List Hunter session messages
//	@Tags		Hunter Agent
//	@Security	BearerAuth
//	@Produce	json
//	@Param		session	path		int	true	"Session ID"
//	@Success	200		{object}	MessagesResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	404		{object}	system.ErrorResponse
//	@Router		/v1/hunter/sessions/{session}/messages [get]
func IndexMessages(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	session, failResp := authorizeOwnedSession(r, models.ViewHunterSession)
	if failResp != nil {
		return failResp
	}

	messages, err := actions.ListHunterMessages(r, user, session.ID)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": messages})
}

// ClearMessages deletes history inside an owned Hunter session and resets starter prompt.
//
//	@Summary	Clear Hunter session messages
//	@Tags		Hunter Agent
//	@Security	BearerAuth
//	@Param		session	path	int	true	"Session ID"
//	@Success	204
//	@Failure	401	{object}	system.ErrorResponse
//	@Failure	404	{object}	system.ErrorResponse
//	@Router		/v1/hunter/sessions/{session}/messages [delete]
func ClearMessages(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	session, failResp := authorizeOwnedSession(r, models.UpdateHunterSession)
	if failResp != nil {
		return failResp
	}

	if err := actions.ClearHunterMessages(r, user, session.ID); err != nil {
		return web.Fail(err)
	}
	return web.NoContent()
}
