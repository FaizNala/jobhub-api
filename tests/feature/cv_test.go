package feature_test

import (
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/database/factories"
	"app/models"
	"app/tests"
)

func TestUsersCanManageCVProfileAndCalculateDeterministicATS(t *testing.T) {
	client := tests.New(t)
	client.GetJSON("/api/v1/cv/profile").AssertUnauthorized()

	token := issueCVToken(client, "cv-owner@example.com", "Nala Developer")

	client.WithToken(token).GetJSON("/api/v1/cv/profile").
		AssertOK().
		AssertJSONPath("data.full_name", "Nala Developer").
		AssertJSONPath("data.contact.email", "cv-owner@example.com")

	client.WithToken(token).PutJSON("/api/v1/cv/profile", map[string]any{
		"headline":    "Senior Go & Mobile Engineer",
		"summary":     "Built distributed Go APIs, PostgreSQL transaction engines, and React Native apps for 6+ years.",
		"location":    "Jakarta, Indonesia",
		"skills":      []string{"Go", "PostgreSQL", "TypeScript"},
		"hard_skills": []string{"Go", "PostgreSQL", "React Native"},
		"preferences": map[string]any{
			"target_roles":     []string{"Staff Go Engineer"},
			"min_compensation": "$150k/yr",
			"work_models":      []string{"Remote"},
			"target_locations": []string{"Remote"},
		},
		"experiences": []map[string]any{
			{
				"id":         "exp-1",
				"company":    "JobHub",
				"role":       "Senior Backend Engineer",
				"period":     "2023 - Present",
				"highlights": []string{"Cut p95 API latency by 45%"},
			},
		},
	}).AssertOK().
		AssertJSONPath("data.headline", "Senior Go & Mobile Engineer").
		AssertJSONPath("data.hard_skills.0", "Go")

	// Partial update preserves headline and experiences while updating location.
	client.WithToken(token).PutJSON("/api/v1/cv/profile", map[string]any{
		"location": "Singapore",
	}).AssertOK().
		AssertJSONPath("data.location", "Singapore").
		AssertJSONPath("data.headline", "Senior Go & Mobile Engineer").
		AssertJSONCount("data.experiences", 1)

	vacancy := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Company = "Stripe"
		v.Tags = db.NewJSON([]string{"Go", "PostgreSQL"})
		v.Requirements = db.NewJSON([]string{"Kubernetes"})
	})

	client.WithToken(token).PostJSON("/api/v1/cv/calculate-ats", map[string]any{
		"job_id": vacancy.ID,
	}).AssertOK().
		AssertJSONPath("data.matched_keywords.0", "Go").
		AssertJSONPath("data.matched_keywords.1", "PostgreSQL").
		AssertJSONPath("data.missing_keywords.0", "Kubernetes")
}

func issueCVToken(client *laraveltest.Client, email, name string) string {
	res := client.PostJSON("/api/v1/auth/register", map[string]any{
		"name":     name,
		"email":    email,
		"password": "valid-password-1",
	}).AssertCreated()

	type envelope struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	return res.JSON[envelope]().Data.Token
}
