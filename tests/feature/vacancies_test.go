package feature_test

import (
	"fmt"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/database/factories"
	"app/models"
	"app/tests"
)

func TestVacanciesCanBeListedWithFiltersAndShown(t *testing.T) {
	client := tests.New(t)

	uber := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Senior React Native Engineer"
		v.Company = "Uber"
		v.Category = "tech"
		v.WorkplaceType = models.WorkplaceHybrid
		v.IsFeatured = true
	})
	spotify := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Product Mobile Designer"
		v.Company = "Spotify"
		v.Category = "design"
		v.WorkplaceType = models.WorkplaceRemote
	})

	res := client.GetJSON("/api/v1/vacancies?category=tech").
		AssertOK().
		AssertJSONCount("data", 1).
		AssertJSONPath("data.0.id", int(uber.ID))
	if ct := res.Header.Get("Content-Type"); !strings.Contains(strings.ToLower(ct), "charset=utf-8") {
		t.Fatalf("expected UTF-8 charset on vacancies Content-Type, got %q", ct)
	}

	client.GetJSON("/api/v1/vacancies?category=remote").
		AssertOK().
		AssertJSONCount("data", 1).
		AssertJSONPath("data.0.id", int(spotify.ID))

	client.GetJSON("/api/v1/vacancies?search=uber").
		AssertOK().
		AssertJSONCount("data", 1).
		AssertJSONPath("data.0.company", "Uber")

	client.GetJSON(fmt.Sprintf("/api/v1/vacancies/%d", uber.ID)).
		AssertOK().
		AssertJSONPath("data.title", "Senior React Native Engineer")

	client.GetJSON("/api/v1/vacancies/999999").AssertNotFound()
}

func TestVacancyMutationsRequireAuthenticationAndPersistCRUD(t *testing.T) {
	client := tests.New(t)
	regularToken := issueVacanciesTestToken(client, "vacancies-user@example.com")
	adminToken := issueVacanciesTestToken(client, "vacancies-admin@example.com")

	if _, err := db.Table("users").WhereEq("email", "vacancies-admin@example.com").Update(client.Context(), db.Values{"is_admin": true}); err != nil {
		t.Fatalf("promote admin user: %v", err)
	}

	client.PostJSON("/api/v1/vacancies", map[string]any{
		"title": "Go Engineer",
	}).AssertUnauthorized()

	client.WithToken(regularToken).PostJSON("/api/v1/vacancies", map[string]any{
		"title":           "Unauthorized Go Engineer",
		"company":         "EvilCorp",
		"location":        "Remote",
		"workplace_type":  models.WorkplaceRemote,
		"employment_type": models.EmploymentFullTime,
		"salary":          "$190k/yr",
		"category":        "tech",
	}).AssertForbidden()

	client.WithToken(adminToken).PostJSON("/api/v1/vacancies", map[string]any{
		"title":           "",
		"workplace_type":  "InvalidType",
		"employment_type": "Part-time",
	}).AssertUnprocessable().AssertInvalid("title", "workplace_type")

	createdRes := client.WithToken(adminToken).PostJSON("/api/v1/vacancies", map[string]any{
		"title":           "Staff Go Engineer",
		"company":         "Stripe",
		"location":        "Remote",
		"workplace_type":  models.WorkplaceRemote,
		"employment_type": models.EmploymentFullTime,
		"salary":          "$190k/yr",
		"category":        "finance",
		"tags":            []string{"Go", "PostgreSQL"},
		"requirements":    []string{"Go", "Distributed Systems"},
	}).AssertCreated().
		AssertJSONPath("data.company_initial", "S").
		AssertJSONPath("data.title", "Staff Go Engineer")

	type envelope struct {
		Data models.Vacancy `json:"data"`
	}
	created := createdRes.JSON[envelope]().Data

	client.WithToken(regularToken).PutJSON(fmt.Sprintf("/api/v1/vacancies/%d", created.ID), map[string]any{
		"title": "Tampered",
	}).AssertForbidden()
	client.WithToken(regularToken).DeleteJSON(fmt.Sprintf("/api/v1/vacancies/%d", created.ID), nil).AssertForbidden()

	client.WithToken(adminToken).PutJSON(fmt.Sprintf("/api/v1/vacancies/%d", created.ID), map[string]any{
		"title":  "Principal Go Engineer",
		"salary": "$220k/yr",
	}).AssertOK().
		AssertJSONPath("data.title", "Principal Go Engineer").
		AssertJSONPath("data.salary", "$220k/yr")

	client.AssertDatabaseHas("vacancies", db.Values{
		"id":    created.ID,
		"title": "Principal Go Engineer",
	})

	client.WithToken(adminToken).DeleteJSON(fmt.Sprintf("/api/v1/vacancies/%d", created.ID), nil).AssertNoContent()
	client.AssertDatabaseMissing("vacancies", db.Values{"id": created.ID})
}

func issueVacanciesTestToken(client *laraveltest.Client, email string) string {
	res := client.PostJSON("/api/v1/auth/register", map[string]any{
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
