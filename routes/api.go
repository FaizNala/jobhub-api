package routes

import (
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"

	"app/handlers/apitokens"
	authhandler "app/handlers/auth"
	"app/handlers/joblistings"
	"app/handlers/system"
)

func API(route *routing.Router, cfg *config.Config) {
	route.Get("/version", system.Version).Name("api.version")

	v1 := route.Prefix("/v1")

	v1.Prefix("/auth").Group(func(route *routing.Router) {
		route.Post("/register", authhandler.Register).Middleware(middleware.ThrottlePerMinute(10))
		route.Post("/login", authhandler.Login)
		route.Post("/google", authhandler.Google).Middleware(middleware.ThrottlePerMinute(20))
		route.Post("/oauth", authhandler.OAuth).Middleware(middleware.ThrottlePerMinute(20))
	})

	v1.Get("/job-listings", joblistings.Index).Name("job-listings.index")
	v1.Get("/job-listings/{job_listing}", joblistings.Show).Name("job-listings.show")

	protected := v1.Middleware(auth.Via(apitokens.User), middleware.ThrottlePerMinute(60))
	protected.Prefix("/auth").Group(func(route *routing.Router) {
		route.Get("/session", authhandler.Session)
		route.Post("/logout", authhandler.Logout)
		route.Post("/logout-all", authhandler.LogoutAll)
	})

	protected.Post("/job-listings", joblistings.Store).Name("job-listings.store")
	protected.Patch("/job-listings/{job_listing}", joblistings.Update).Name("job-listings.update")
	protected.Delete("/job-listings/{job_listing}", joblistings.Destroy).Name("job-listings.destroy")
}
