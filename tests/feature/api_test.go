package feature_test

import (
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"

	"app/tests"
)

func TestTheAPIReportsLaravelsVersion(t *testing.T) {
	client := tests.New(t)

	client.GetJSON("/api/version").AssertOK().AssertJSON(map[string]string{"laravel": laravel.Version})
}

func TestSwaggerDocsAreServedWhenEnabled(t *testing.T) {
	client := tests.New(t)

	client.Get("/docs").
		AssertRedirect("/docs/index.html").
		AssertOK().
		AssertSee("SwaggerUIBundle")

	client.GetJSON("/docs/openapi.json").
		AssertOK().
		AssertHeaderContains("Content-Type", "application/json").
		AssertJSONPath("info.title", "JobHub API").
		AssertJSONPath("basePath", "/api").
		AssertJSONPath("paths./version.get.summary", "API version").
		AssertJSONPath("paths./v1/job-listings.get.summary", "List job listings").
		AssertJSONPath("paths./v1/job-listings.post.summary", "Create a job listing").
		AssertJSONPath("paths./v1/auth/register.post.summary", "Register with email and password").
		AssertJSONPath("paths./v1/auth/google.post.summary", "Authenticate with Google")
}

func TestSwaggerDocsReturnNotFoundWhenDisabled(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"SWAGGER_ENABLED": "false",
	}))

	client.Get("/docs").AssertNotFound()
	client.Get("/docs/index.html").AssertNotFound()
	client.Get("/docs/openapi.json").AssertNotFound()
}
