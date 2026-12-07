package main

import (
	laravel "go.laravel.com"

	"app/bootstrap"
)

// @title						JobHub API
// @version						1.0
// @description					API backend for JobHub.
// @BasePath					/api
// @schemes						http https
// @securityDefinitions.apikey	BearerAuth
// @in							header
// @name						Authorization
// @description					Format: Bearer <token>
func main() {
	laravel.Run(bootstrap.Options())
}
