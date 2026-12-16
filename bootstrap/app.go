package bootstrap

import (
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/middleware"
	"go.laravel.com/web"

	"app/commands"
	"app/database/migrations"
	"app/database/schema"
	"app/database/seeders"
	"app/jobs"
	"app/listeners"
	"app/routes"
	"app/services"
)

func Options() laravel.Options {
	return laravel.Options{
		Routes: laravel.Routes{
			API:    routes.API,
			Bare:   routes.Docs,
			Health: "/up",
		},

		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
			m.Replace(middleware.HandleCORS{MaxAge: time.Hour})
			m.API.Append(web.MiddlewareFunc(ensureUTF8JSON))
		},

		Drivers:    []db.Driver{postgres.Driver},
		Migrations: migrations.All,
		Schema:     schema.Dumps,
		Seeders:    seeders.All,

		Commands:  commands.All,
		Schedule:  commands.Schedule,
		Listeners: listeners.All,
		Jobs:      jobs.All,

		Services: laravel.BuildServices(services.New),
	}
}

func ensureUTF8JSON(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	if res != nil && res.Header != nil && strings.EqualFold(res.Header.Get("Content-Type"), "application/json") {
		res.WithHeader("Content-Type", "application/json; charset=utf-8")
	}
	return res
}
