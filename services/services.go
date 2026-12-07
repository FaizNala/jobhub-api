package services

import (
	"context"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
)

type AuthConfig struct {
	TokenTTL time.Duration
}

type GoogleAuthConfig struct {
	ClientIDs        []string
	ClientSecret     string
	TokenInfoURL     string
	TokenExchangeURL string
	Timeout          time.Duration
}

type Services struct {
	SwaggerEnabled bool
	Auth           AuthConfig
	GoogleAuth     GoogleAuthConfig
}

func New(env *config.Env, app *laravel.App) Services {
	isProd := env.String("APP_ENV", string(config.Production)) == string(config.Production)

	tokenDays := env.Int("AUTH_TOKEN_TTL_DAYS", 30)
	if tokenDays <= 0 {
		tokenDays = 30
	}

	clientIDs := env.List("GOOGLE_CLIENT_IDS")
	if len(clientIDs) == 0 {
		clientIDs = env.List("GOOGLE_CLIENT_ID")
	}

	return Services{
		SwaggerEnabled: env.Bool("SWAGGER_ENABLED", !isProd),
		Auth: AuthConfig{
			TokenTTL: time.Duration(tokenDays) * 24 * time.Hour,
		},
		GoogleAuth: GoogleAuthConfig{
			ClientIDs:        clientIDs,
			ClientSecret:     env.String("GOOGLE_CLIENT_SECRET", ""),
			TokenInfoURL:     env.String("GOOGLE_TOKEN_INFO_URL", "https://oauth2.googleapis.com/tokeninfo"),
			TokenExchangeURL: env.String("GOOGLE_TOKEN_EXCHANGE_URL", "https://oauth2.googleapis.com/token"),
			Timeout:          10 * time.Second,
		},
	}
}

func From(ctx context.Context) *Services {
	return laravel.ServicesOf[*Services](ctx)
}
