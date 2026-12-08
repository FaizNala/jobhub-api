package routes

import (
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"

	"app/handlers/apitokens"
	"app/handlers/atsmatches"
	authhandler "app/handlers/auth"
	"app/handlers/billingcheckouts"
	"app/handlers/billingledger"
	"app/handlers/billingpackages"
	"app/handlers/billingplans"
	"app/handlers/billingwallets"
	"app/handlers/billingwebhooks"
	"app/handlers/cvprofiles"
	"app/handlers/jobs"
	"app/handlers/pipeline"
	"app/handlers/pipelinenotes"
	"app/handlers/pipelinestages"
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

	v1.Get("/jobs", jobs.Index).Name("jobs.index")
	v1.Get("/jobs/{vacancy}", jobs.Show).Name("jobs.show")

	v1.Prefix("/billing").Group(func(route *routing.Router) {
		route.Get("/plans", billingplans.Index).Name("billing.plans.index")
		route.Get("/packages", billingpackages.Index).Name("billing.packages.index")
		route.Post("/webhook/{provider}", billingwebhooks.Store).Name("billing.webhook.store")
	})

	protected := v1.Middleware(auth.Via(apitokens.User), middleware.ThrottlePerMinute(60))
	protected.Prefix("/auth").Group(func(route *routing.Router) {
		route.Get("/session", authhandler.Session)
		route.Post("/logout", authhandler.Logout)
		route.Post("/logout-all", authhandler.LogoutAll)
	})

	protected.Post("/jobs", jobs.Store).Name("jobs.store")
	protected.Put("/jobs/{vacancy}", jobs.Update).Name("jobs.update")
	protected.Patch("/jobs/{vacancy}", jobs.Update)
	protected.Delete("/jobs/{vacancy}", jobs.Destroy).Name("jobs.destroy")

	protected.Prefix("/pipeline").Group(func(route *routing.Router) {
		route.Get("/", pipeline.Index).Name("pipeline.index")
		route.Post("/", pipeline.Store).Name("pipeline.store")
		route.Get("/{item}", pipeline.Show).Name("pipeline.show")
		route.Put("/{item}/stage", pipelinestages.Update).Name("pipeline.stage.update")
		route.Post("/{item}/notes", pipelinenotes.Store).Name("pipeline.notes.store")
		route.Delete("/{item}", pipeline.Destroy).Name("pipeline.destroy")
	})

	protected.Prefix("/cv").Group(func(route *routing.Router) {
		route.Get("/profile", cvprofiles.Show).Name("cv.profile.show")
		route.Put("/profile", cvprofiles.Update).Name("cv.profile.update")
		route.Post("/calculate-ats", atsmatches.Store).Name("cv.calculate-ats")
	})

	protected.Prefix("/billing").Group(func(route *routing.Router) {
		route.Get("/wallet", billingwallets.Show).Name("billing.wallet.show")
		route.Get("/ledger", billingledger.Index).Name("billing.ledger.index")
		route.Post("/checkout", billingcheckouts.Store).Name("billing.checkout.store")
	})
}
