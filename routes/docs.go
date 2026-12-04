package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/handlers/apidocs"
)

func Docs(route *routing.Router, cfg *config.Config) {
	route.Get("/docs", apidocs.Redirect).Name("docs.index")
	route.Get("/docs/openapi.json", apidocs.Spec).Name("docs.spec")
	route.Get("/docs/{path...}", apidocs.UI).Name("docs.ui")
}
