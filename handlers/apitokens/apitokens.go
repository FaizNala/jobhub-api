package apitokens

import (
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

func User(r *web.Request) (*models.User, error) {
	return actions.FindUserByBearerToken(r, r.BearerToken())
}
