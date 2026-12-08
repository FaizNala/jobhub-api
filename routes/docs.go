package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/handlers/system"
)

func Docs(route *routing.Router, cfg *config.Config) {
	route.Get("/docs", system.DocsRedirect).Name("docs.index")
	route.Get("/docs/openapi.json", system.DocsSpec).Name("docs.spec")
	route.Get("/docs/{path...}", system.DocsUI).Name("docs.ui")
}
