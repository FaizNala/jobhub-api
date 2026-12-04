package services

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/config"
)

type Services struct {
	SwaggerEnabled bool
}

func New(env *config.Env, app *laravel.App) Services {
	isProd := env.String("APP_ENV", string(config.Production)) == string(config.Production)

	return Services{
		SwaggerEnabled: env.Bool("SWAGGER_ENABLED", !isProd),
	}
}

func From(ctx context.Context) *Services {
	return laravel.ServicesOf[*Services](ctx)
}
