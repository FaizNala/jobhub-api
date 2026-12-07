package feature_test

import (
	"fmt"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/database/factories"
	"app/models"
	"app/tests"
)

func TestJobListingsCanBeListedAndFiltered(t *testing.T) {
	client := tests.New(t)
	first := client.Create(factories.JobListing, func(j *models.JobListing) {
		j.Title = "Backend Go Developer"
		j.Company = "Acme Labs"
		j.Status = "open"
	})
	client.Create(factories.JobListing, func(j *models.JobListing) {
		j.Title = "Frontend Engineer"
		j.Company = "Beta Studio"
		j.Status = "closed"
	})

	client.GetJSON("/api/v1/job-listings?status=open&search=acme").
		AssertOK().
		AssertJSONCount("data", 1).
		AssertJSONPath("data.0.id", int(first.ID)).
		AssertJSONPath("data.0.title", "Backend Go Developer")
}

func TestJobListingsMutationsRequireAuthentication(t *testing.T) {
	client := tests.New(t)
	listing := client.Create(factories.JobListing)

	client.PostJSON("/api/v1/job-listings", map[string]any{
		"title":    "Senior Go Engineer",
		"company":  "JobHub",
		"location": "Jakarta",
	}).AssertUnauthorized()

	client.PatchJSON(fmt.Sprintf("/api/v1/job-listings/%d", listing.ID), map[string]any{
		"status": "closed",
	}).AssertUnauthorized()

	client.DeleteJSON(fmt.Sprintf("/api/v1/job-listings/%d", listing.ID), nil).AssertUnauthorized()
}

func TestJobListingsCanBeCreated(t *testing.T) {
	client := tests.New(t)
	token := issueJobListingBearerToken(client)

	res := client.WithToken(token).PostJSON("/api/v1/job-listings", map[string]any{
		"title":           "Senior Go Engineer",
		"company":         "JobHub",
		"location":        "Jakarta",
		"employment_type": "full_time",
		"salary_min":      15000000,
		"salary_max":      25000000,
		"is_remote":       true,
	}).
		AssertCreated().
		AssertJSON(map[string]any{
			"title":           "Senior Go Engineer",
			"company":         "JobHub",
			"location":        "Jakarta",
			"employment_type": "full_time",
			"status":          "open",
			"is_remote":       true,
		})

	created := res.JSON[models.JobListing]()

	client.AssertDatabaseHas("job_listings", db.Values{
		"id":      created.ID,
		"title":   "Senior Go Engineer",
		"company": "JobHub",
	})
}

func TestCreatingAJobListingRequiresValidInput(t *testing.T) {
	client := tests.New(t)
	token := issueJobListingBearerToken(client)

	client.WithToken(token).PostJSON("/api/v1/job-listings", map[string]any{
		"employment_type": "freelance",
		"salary_min":      2000,
		"salary_max":      1000,
	}).AssertInvalid("title", "company", "location", "employment_type")

	client.WithToken(token).PostJSON("/api/v1/job-listings", map[string]any{
		"title":      "Go Engineer",
		"company":    "JobHub",
		"location":   "Remote",
		"salary_min": 2000,
		"salary_max": 1000,
	}).AssertInvalid("salary_max")
}

func TestJobListingsCanBeShownAndMissingOnesReturnNotFound(t *testing.T) {
	client := tests.New(t)
	listing := client.Create(factories.JobListing, func(j *models.JobListing) {
		j.Title = "Platform Engineer"
	})

	client.GetJSON(fmt.Sprintf("/api/v1/job-listings/%d", listing.ID)).
		AssertOK().
		AssertJSONPath("title", "Platform Engineer")

	client.GetJSON("/api/v1/job-listings/999999").AssertNotFound()
}

func TestJobListingsCanBePartiallyUpdated(t *testing.T) {
	client := tests.New(t)
	token := issueJobListingBearerToken(client)
	listing := client.Create(factories.JobListing, func(j *models.JobListing) {
		j.Title = "Junior Go Engineer"
		j.Status = "open"
	})

	client.WithToken(token).PatchJSON(fmt.Sprintf("/api/v1/job-listings/%d", listing.ID), map[string]any{
		"status":    "closed",
		"is_remote": true,
	}).
		AssertOK().
		AssertJSON(map[string]any{
			"id":        listing.ID,
			"title":     "Junior Go Engineer",
			"status":    "closed",
			"is_remote": true,
		})

	client.AssertDatabaseHas("job_listings", db.Values{
		"id":        listing.ID,
		"title":     "Junior Go Engineer",
		"status":    "closed",
		"is_remote": true,
	})
}

func TestJobListingsCanBeDeleted(t *testing.T) {
	client := tests.New(t)
	token := issueJobListingBearerToken(client)
	listing := client.Create(factories.JobListing)

	client.WithToken(token).DeleteJSON(fmt.Sprintf("/api/v1/job-listings/%d", listing.ID), nil).AssertNoContent()

	client.AssertDatabaseMissing("job_listings", db.Values{
		"id": listing.ID,
	})
}

func issueJobListingBearerToken(client *laraveltest.Client) string {
	res := client.PostJSON("/api/v1/auth/register", map[string]any{
		"email":    "jobwriter@example.com",
		"password": "valid-password-1",
	}).AssertCreated()

	type envelope struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	return res.JSON[envelope]().Data.Token
}
