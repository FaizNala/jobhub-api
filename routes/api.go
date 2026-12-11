package routes

import (
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"

	"app/app/billing"
	authhandler "app/handlers/auth"
	billinghandler "app/handlers/billing"
	"app/handlers/cv"
	"app/handlers/hunter"
	"app/handlers/jobs"
	"app/handlers/pipeline"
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
		route.Get("/plans", billinghandler.Plans).Name("billing.plans.index")
		route.Get("/packages", billinghandler.Packages).Name("billing.packages.index")
		route.Post("/webhook/{provider}", billinghandler.Webhook).Name("billing.webhook.store")
	})

	protected := v1.Middleware(auth.Via(authhandler.ResolveTokenUser), middleware.ThrottlePerMinute(60))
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
		route.Put("/{item}/stage", pipeline.UpdateStage).Name("pipeline.stage.update")
		route.Post("/{item}/notes", pipeline.StoreNote).Name("pipeline.notes.store")
		route.Delete("/{item}", pipeline.Destroy).Name("pipeline.destroy")
	})

	protected.Prefix("/cv").Group(func(route *routing.Router) {
		route.Get("/profile", cv.ShowProfile).Name("cv.profile.show")
		route.Put("/profile", cv.UpdateProfile).Name("cv.profile.update")
		route.Post("/calculate-ats", cv.ScoreATS).Name("cv.calculate-ats")
		route.Get("/audits", cv.IndexAudits).Name("cv.audits.index")
		route.Post("/audit", cv.StoreAudit).Middleware(billing.HasCredits{MinMicroUSD: 1000}).Name("cv.audit.store")
	})

	protected.Prefix("/billing").Group(func(route *routing.Router) {
		route.Get("/wallet", billinghandler.Wallet).Name("billing.wallet.show")
		route.Get("/ledger", billinghandler.Ledger).Name("billing.ledger.index")
		route.Post("/checkout", billinghandler.Checkout).Name("billing.checkout.store")
	})

	protected.Prefix("/hunter").Group(func(route *routing.Router) {
		route.Get("/sessions", hunter.IndexSessions).Name("hunter.sessions.index")
		route.Post("/sessions", hunter.StoreSession).Name("hunter.sessions.store")
		route.Delete("/sessions/{session}", hunter.DestroySession).Name("hunter.sessions.destroy")
		route.Get("/sessions/{session}/messages", hunter.IndexMessages).Name("hunter.messages.index")
		route.Delete("/sessions/{session}/messages", hunter.ClearMessages).Name("hunter.messages.clear")
		route.Post("/prompt", hunter.StorePrompt).Middleware(billing.HasCredits{MinMicroUSD: 1000}).Name("hunter.prompt.store")
		route.Post("/sessions/{session}/stream", hunter.StreamPrompt).Middleware(billing.HasCredits{MinMicroUSD: 1000}).Name("hunter.prompt.stream")
	})
}
