package system

import (
	laravel "go.laravel.com"
	"go.laravel.com/web"
)

type VersionResponse struct {
	Laravel string `json:"laravel" example:"0.1.1"`
}

type ErrorResponse struct {
	Message string `json:"message" example:"Not Found"`
}

type ValidationErrorResponse struct {
	Message string              `json:"message" example:"The title field is required."`
	Errors  map[string][]string `json:"errors"`
}

// Version returns the installed Laravel for Go version.
//
//	@Summary		API version
//	@Description	Returns the installed Laravel for Go framework version.
//	@Tags			System
//	@Produce		json
//	@Success		200	{object}	VersionResponse
//	@Router			/version [get]
func Version(*web.Request) *web.Response {
	return web.JSON(VersionResponse{Laravel: laravel.Version})
}
