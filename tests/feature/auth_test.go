package feature_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"

	"app/database/factories"
	"app/models"
	"app/tests"
)

func TestUsersCanRegisterWithEmailAndReceiveFreeWallet(t *testing.T) {
	client := tests.New(t)

	res := client.PostJSON("/api/v1/auth/register", map[string]any{
		"name":        "Faiz Nala",
		"email":       "Faiz@Example.com",
		"password":    "super-secret-pass",
		"device_name": "Pixel 9",
	}).AssertCreated().
		AssertJSONPath("data.user.email", "faiz@example.com").
		AssertJSONPath("data.user.name", "Faiz Nala").
		AssertJSONPath("data.subscription.plan_slug", models.PlanSlugFree).
		AssertJSONPath("data.wallet.available_credits", 0).
		AssertJSONMissingPath("data.user.password")

	type envelope struct {
		Data struct {
			Token string `json:"token"`
			User  struct {
				ID int64 `json:"id"`
			} `json:"user"`
		} `json:"data"`
	}
	payload := res.JSON[envelope]()
	if payload.Data.Token == "" {
		t.Fatal("expected non-empty bearer token")
	}

	client.AssertDatabaseHas("users", db.Values{
		"id":    payload.Data.User.ID,
		"email": "faiz@example.com",
	})
	client.AssertDatabaseHas("user_subscriptions", db.Values{
		"user_id": payload.Data.User.ID,
		"status":  models.SubscriptionStatusActive,
	})
	client.AssertDatabaseHas("credit_wallets", db.Values{
		"user_id":                     payload.Data.User.ID,
		"monthly_allowance_micro_usd": 0,
	})

	client.WithToken(payload.Data.Token).
		GetJSON("/api/v1/auth/session").
		AssertOK().
		AssertJSONPath("data.user.email", "faiz@example.com").
		AssertJSONPath("data.subscription.plan_slug", models.PlanSlugFree)
}

func TestRegistrationValidatesInputAndUniqueEmail(t *testing.T) {
	client := tests.New(t)
	existing := client.Create(factories.User)

	client.PostJSON("/api/v1/auth/register", map[string]any{
		"email":    "not-an-email",
		"password": "short",
	}).AssertUnprocessable().AssertInvalid("email", "password")

	client.PostJSON("/api/v1/auth/register", map[string]any{
		"email":    existing.Email,
		"password": "valid-password-123",
	}).AssertUnprocessable().AssertInvalid("email")
}

func TestUsersCanLoginAndThrottleFailedAttempts(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)

	loginRes := client.PostJSON("/api/v1/auth/login", map[string]any{
		"email":    user.Email,
		"password": "password",
	}).AssertOK().AssertJSONPath("data.user.email", user.Email)

	type envelope struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	token := loginRes.JSON[envelope]().Data.Token
	client.WithToken(token).GetJSON("/api/v1/auth/session").AssertOK()

	for range 5 {
		client.PostJSON("/api/v1/auth/login", map[string]any{
			"email":    user.Email,
			"password": "wrong-password",
		}).AssertUnprocessable().AssertInvalid("email")
	}

	client.PostJSON("/api/v1/auth/login", map[string]any{
		"email":    user.Email,
		"password": "password",
	}).AssertTooManyRequests()
}

func TestGuestsAreRejectedAndLogoutRevokesToken(t *testing.T) {
	client := tests.New(t)

	client.GetJSON("/api/v1/auth/session").AssertUnauthorized()

	reg := client.PostJSON("/api/v1/auth/register", map[string]any{
		"email":    "logout@example.com",
		"password": "strong-password-1",
	}).AssertCreated()

	type envelope struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	token := reg.JSON[envelope]().Data.Token

	client.WithToken(token).PostJSON("/api/v1/auth/logout", nil).AssertOK()
	client.WithToken(token).GetJSON("/api/v1/auth/session").AssertUnauthorized()
}

func TestUsersCanSignUpAndLoginWithGoogleIDToken(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"GOOGLE_CLIENT_IDS": "google-web-client-id",
	}))

	exp := fmt.Sprintf("%d", client.Now().Add(time.Hour).Unix())
	googleHTTP := httpclienttest.New(client).
		Respond("oauth2.googleapis.com/tokeninfo*", httpclienttest.JSON(map[string]any{
			"sub":            "google-sub-123",
			"email":          "Alex.Google@example.com",
			"email_verified": "true",
			"name":           "Alex Google",
			"picture":        "https://lh3.googleusercontent.com/avatar.png",
			"aud":            "google-web-client-id",
			"iss":            "https://accounts.google.com",
			"exp":            exp,
		}))

	first := client.PostJSON("/api/v1/auth/google", map[string]any{
		"id_token":    "fake-google-id-token",
		"device_name": "Expo iOS",
	}).AssertCreated().
		AssertJSONPath("data.user.email", "alex.google@example.com").
		AssertJSONPath("data.user.linked_providers.0", models.ProviderGoogle).
		AssertJSONPath("data.subscription.plan_slug", models.PlanSlugFree).
		AssertJSONPath("data.wallet.available_credits", 0)

	client.AssertDatabaseCount("oauth_accounts", 1)
	client.AssertDatabaseHas("oauth_accounts", db.Values{
		"provider":    models.ProviderGoogle,
		"provider_id": "google-sub-123",
	})

	type envelope struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	client.WithToken(first.JSON[envelope]().Data.Token).
		GetJSON("/api/v1/auth/session").
		AssertOK().
		AssertJSONPath("data.user.linked_providers.0", models.ProviderGoogle)

	client.PostJSON("/api/v1/auth/google", map[string]any{
		"id_token": "fake-google-id-token",
	}).AssertOK()

	client.AssertDatabaseCount("users", 1)
	client.AssertDatabaseCount("oauth_accounts", 1)
	googleHTTP.AssertSentCount(2)
}

func TestUsersCanSignInWithGoogleOAuthCodeExchange(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"GOOGLE_CLIENT_IDS": "google-expo-client-id",
	}))

	exp := fmt.Sprintf("%d", client.Now().Add(time.Hour).Unix())
	httpclienttest.New(client).
		Respond("oauth2.googleapis.com/token", httpclienttest.JSON(map[string]any{
			"id_token": "exchanged-id-token",
		})).
		Respond("oauth2.googleapis.com/tokeninfo*", httpclienttest.JSON(map[string]any{
			"sub":            "google-sub-pkce",
			"email":          "pkce@example.com",
			"email_verified": "true",
			"name":           "PKCE User",
			"aud":            "google-expo-client-id",
			"iss":            "https://accounts.google.com",
			"exp":            exp,
		}))

	client.PostJSON("/api/v1/auth/oauth", map[string]any{
		"provider":      "google",
		"code":          "oauth-auth-code",
		"code_verifier": "pkce-verifier",
		"redirect_uri":  "jobhub://auth",
	}).AssertCreated().
		AssertJSONPath("data.user.email", "pkce@example.com").
		AssertJSONPath("data.user.linked_providers.0", models.ProviderGoogle)

	client.PostJSON("/api/v1/auth/oauth", map[string]any{
		"provider": "google",
		"code":     strings.Repeat("x", 2049),
	}).AssertUnprocessable().AssertInvalid("code")
}

func TestGoogleLinkingClearsUnverifiedPasswordAndRejectsInvalidTokens(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"GOOGLE_CLIENT_IDS": "google-client-1",
	}))

	unverified := client.Create(factories.User.State(factories.Unverified))
	exp := fmt.Sprintf("%d", client.Now().Add(time.Hour).Unix())

	httpclienttest.New(client).
		Respond("oauth2.googleapis.com/tokeninfo*", httpclienttest.NewSequence(
			httpclienttest.JSON(map[string]any{
				"sub":            "google-linked-sub",
				"email":          unverified.Email,
				"email_verified": "true",
				"aud":            "google-client-1",
				"iss":            "https://accounts.google.com",
				"exp":            exp,
			}),
			httpclienttest.JSON(map[string]any{
				"sub":            "google-unverified-sub",
				"email":          "unverified@example.com",
				"email_verified": "false",
				"aud":            "google-client-1",
				"iss":            "https://accounts.google.com",
				"exp":            exp,
			}),
			httpclienttest.JSON(map[string]any{
				"sub":            "google-wrong-aud",
				"email":          "wrong@example.com",
				"email_verified": "true",
				"aud":            "other-app-client-id",
				"iss":            "https://accounts.google.com",
				"exp":            exp,
			}),
		))

	client.PostJSON("/api/v1/auth/google", map[string]any{
		"id_token": "valid-google-token",
	}).AssertOK().
		AssertJSONPath("data.user.id", unverified.ID).
		AssertJSONPath("data.user.linked_providers.0", models.ProviderGoogle)

	// Prior unverified password must no longer work after Google account linking.
	client.PostJSON("/api/v1/auth/login", map[string]any{
		"email":    unverified.Email,
		"password": "password",
	}).AssertUnprocessable().AssertInvalid("email")

	client.PostJSON("/api/v1/auth/google", map[string]any{
		"id_token": "unverified-email-token",
	}).AssertUnprocessable().AssertInvalid("id_token")

	client.PostJSON("/api/v1/auth/google", map[string]any{
		"id_token": "wrong-aud-token",
	}).AssertUnprocessable().AssertInvalid("id_token")
}
