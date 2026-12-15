package feature_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"

	"app/tests"
)

func TestTheAPIReportsLaravelsVersion(t *testing.T) {
	client := tests.New(t)

	client.GetJSON("/api/version").AssertOK().AssertJSON(map[string]string{"laravel": laravel.Version})
}

func TestCORSAllowsExpoWebOriginsOnPreflight(t *testing.T) {
	client := tests.New(t)

	req := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/login", nil)
	req.Header.Set("Origin", "http://localhost:8081")
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	req.Header.Set("Access-Control-Request-Headers", "authorization,content-type")

	client.Do(req).
		AssertNoContent().
		AssertHeader("Access-Control-Allow-Origin", "*").
		AssertHeader("Access-Control-Max-Age", "3600")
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
		AssertJSONPath("paths./v1/auth/register.post.summary", "Register with email and password").
		AssertJSONPath("paths./v1/auth/google.post.summary", "Authenticate with Google").
		AssertJSONPath("paths./v1/vacancies.get.summary", "List job vacancies").
		AssertJSONPath("paths./v1/pipeline.get.summary", "List pipeline items").
		AssertJSONPath("paths./v1/cv/profile.get.summary", "Get candidate CV profile")
}

func TestSwaggerDocsReturnNotFoundWhenDisabled(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"SWAGGER_ENABLED": "false",
	}))

	client.Get("/docs").AssertNotFound()
	client.Get("/docs/index.html").AssertNotFound()
	client.Get("/docs/openapi.json").AssertNotFound()
}
