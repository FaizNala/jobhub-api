package routes

import (
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/app/billing"
	authhandler "app/handlers/auth"
	billinghandler "app/handlers/billing"
	"app/handlers/cv"
	"app/handlers/hunter"
	"app/handlers/pipeline"
	"app/handlers/system"
	"app/handlers/vacancies"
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

	v1.Get("/vacancies", vacancies.Index).Name("vacancies.index")
	v1.Get("/vacancies/{vacancy}", vacancies.Show).Name("vacancies.show")

	v1.Prefix("/billing").Group(func(route *routing.Router) {
		route.Get("/plans", billinghandler.Plans).Name("billing.plans.index")
		route.Get("/packages", billinghandler.Packages).Name("billing.packages.index")
		route.Post("/webhook/{provider}", billinghandler.Webhook).Name("billing.webhook.store")
	})

	scraperWebhookLimits := web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
		limits := r.Limits()
		limits.Fields = 10000
		r.SetLimits(limits)
		return next(r)
	})
	v1.Get("/internal/scraper/targets", vacancies.ListScrapeTargets).Name("internal.scraper.targets")
	v1.Post("/internal/scraper/targets/{target}/ack", vacancies.AckScrapeTarget).Name("internal.scraper.targets.ack")
	v1.Post("/internal/scraper/webhook", vacancies.IngestWebhook).
		Middleware(scraperWebhookLimits).
		Name("internal.scraper.webhook")
	v1.Get("/internal/scraper/unhydrated", vacancies.ListUnhydratedVacancies).Name("internal.scraper.unhydrated")
	v1.Post("/internal/scraper/hydrate", vacancies.HydrateVacancies).
		Middleware(scraperWebhookLimits).
		Name("internal.scraper.hydrate")

	protected := v1.Middleware(auth.Via(authhandler.ResolveTokenUser), middleware.ThrottlePerMinute(60))
	protected.Prefix("/auth").Group(func(route *routing.Router) {
		route.Get("/session", authhandler.Session)
		route.Post("/logout", authhandler.Logout)
		route.Post("/logout-all", authhandler.LogoutAll)
	})

	protected.Get("/vacancies/daily-deck", vacancies.DailyDeck).Name("vacancies.daily-deck")
	protected.Post("/vacancies/daily-deck/actions", vacancies.StoreDeckAction).Name("vacancies.daily-deck.actions.store")
	protected.Delete("/vacancies/daily-deck/actions/{vacancy}", vacancies.DestroyDeckAction).Name("vacancies.daily-deck.actions.destroy")
	protected.Post("/vacancies", vacancies.Store).Name("vacancies.store")
	protected.Put("/vacancies/{vacancy}", vacancies.Update).Name("vacancies.update")
	protected.Patch("/vacancies/{vacancy}", vacancies.Update)
	protected.Delete("/vacancies/{vacancy}", vacancies.Destroy).Name("vacancies.destroy")

	protected.Prefix("/pipeline").Group(func(route *routing.Router) {
		route.Get("/", pipeline.Index).Name("pipeline.index")
		route.Post("/", pipeline.Store).Name("pipeline.store")
		route.Get("/{item}", pipeline.Show).Name("pipeline.show")
		route.Put("/{item}/stage", pipeline.UpdateStage).Name("pipeline.stage.update")
		route.Post("/{item}/notes", pipeline.StoreNote).Name("pipeline.notes.store")
		route.Put("/{item}/draft", pipeline.UpdateDraft).Name("pipeline.draft.update")
		route.Post("/{item}/draft/generate", pipeline.GenerateDraft).Middleware(middleware.ThrottlePerMinute(10)).Timeout(60 * time.Second).Name("pipeline.draft.generate")
		route.Delete("/{item}", pipeline.Destroy).Name("pipeline.destroy")
	})

	protected.Prefix("/cv").Group(func(route *routing.Router) {
		route.Get("/profile", cv.ShowProfile).Name("cv.profile.show")
		route.Put("/profile", cv.UpdateProfile).Name("cv.profile.update")
		route.Get("/documents", cv.IndexDocuments).Name("cv.documents.index")
		route.Post("/documents", cv.StoreDocument).Name("cv.documents.store")
		route.Get("/documents/{document}", cv.ShowDocument).Name("cv.documents.show")
		route.Put("/documents/{document}", cv.UpdateDocument).Name("cv.documents.update")
		route.Delete("/documents/{document}", cv.DestroyDocument).Name("cv.documents.destroy")
		route.Post("/documents/{document}/set-primary", cv.SetPrimaryDocument).Name("cv.documents.set-primary")
		route.Get("/snapshots/{snapshot}", cv.ShowSnapshot).Name("cv.snapshots.show")
		route.Post("/calculate-ats", cv.ScoreATS).Name("cv.calculate-ats")
		route.Post("/tailor", cv.StoreTailor).Middleware(middleware.ThrottlePerMinute(10)).Timeout(90 * time.Second).Name("cv.tailor.store")
		route.Get("/audits", cv.IndexAudits).Name("cv.audits.index")
		route.Get("/audits/{audit}", cv.ShowAudit).Name("cv.audits.show")
		route.Post("/audits/{audit}/apply", cv.ApplyAudit).Name("cv.audits.apply")
		route.Post("/audit", cv.StoreAudit).Middleware(middleware.ThrottlePerMinute(10)).Timeout(90 * time.Second).Name("cv.audit.store")
	})

	protected.Prefix("/billing").Group(func(route *routing.Router) {
		route.Get("/wallet", billinghandler.Wallet).Name("billing.wallet.show")
		route.Get("/ledger", billinghandler.Ledger).Name("billing.ledger.index")
		route.Post("/checkout", billinghandler.Checkout).Name("billing.checkout.store")
	})

	protected.Prefix("/hunter").Group(func(route *routing.Router) {
		route.Get("/sessions", hunter.IndexSessions).Name("hunter.sessions.index")
		route.Post("/sessions", hunter.StoreSession).Name("hunter.sessions.store")
		route.Patch("/sessions/{session}", hunter.UpdateSession).Name("hunter.sessions.update")
		route.Delete("/sessions/{session}", hunter.DestroySession).Name("hunter.sessions.destroy")
		route.Get("/sessions/{session}/messages", hunter.IndexMessages).Name("hunter.messages.index")
		route.Delete("/sessions/{session}/messages", hunter.ClearMessages).Name("hunter.messages.clear")
		route.Post("/prompt", hunter.StorePrompt).Middleware(middleware.ThrottlePerMinute(10), billing.HasCredits{MinMicroUSD: 1000}).Timeout(90 * time.Second).Name("hunter.prompt.store")
		route.Post("/sessions/{session}/stream", hunter.StreamPrompt).Middleware(middleware.ThrottlePerMinute(10), billing.HasCredits{MinMicroUSD: 1000}).Name("hunter.prompt.stream")
	})
}
