package auth

import (
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

// ResolveTokenUser resolves the authenticated user from an incoming Bearer token.
func ResolveTokenUser(r *web.Request) (*models.User, error) {
	return actions.FindUserByBearerToken(r, r.BearerToken())
}
