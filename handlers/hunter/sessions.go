package hunter

import (
	"net/http"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/system"
	"app/models"
)

var _ = system.ErrorResponse{}

type CreateSessionInput struct {
	Title string `json:"title"`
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

	session, err := actions.CreateHunterSession(r, user, input.Title)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": session}).WithStatus(http.StatusCreated)
}

func loadOwnedSession(r *web.Request, user *models.User) (*models.HunterSession, *web.Response) {
	session, err := model.FromRoute[models.HunterSession](r, "session")
	if err != nil {
		return nil, web.Fail(err)
	}
	if session.UserID != user.ID {
		return nil, web.Abort(http.StatusNotFound)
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
	session, failResp := loadOwnedSession(r, user)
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
	session, failResp := loadOwnedSession(r, user)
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
	session, failResp := loadOwnedSession(r, user)
	if failResp != nil {
		return failResp
	}

	if err := actions.ClearHunterMessages(r, user, session.ID); err != nil {
		return web.Fail(err)
	}
	return web.NoContent()
}
