package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/handlers/joblistings"
	"app/handlers/system"
)

func API(route *routing.Router, cfg *config.Config) {
	route.Get("/version", system.Version).Name("api.version")

	route.Get("/job-listings", joblistings.Index).Name("job-listings.index")
	route.Post("/job-listings", joblistings.Store).Name("job-listings.store")
	route.Get("/job-listings/{job_listing}", joblistings.Show).Name("job-listings.show")
	route.Patch("/job-listings/{job_listing}", joblistings.Update).Name("job-listings.update")
	route.Delete("/job-listings/{job_listing}", joblistings.Destroy).Name("job-listings.destroy")
}
