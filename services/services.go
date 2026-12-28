package services

import (
	"cmp"
	"context"
	"strings"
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

type BillingConfig struct {
	Provider      string
	GatewayURL    string
	GatewayKey    string
	WebhookSecret string
	Timeout       time.Duration
}

type AIConfig struct {
	BaseURL                     string
	APIKey                      string
	Model                       string
	DeepModel                   string
	Timeout                     time.Duration
	StandardInputMicroUSDPer1M  int64
	StandardOutputMicroUSDPer1M int64
	DeepInputMicroUSDPer1M      int64
	DeepOutputMicroUSDPer1M     int64
}

type ScraperConfig struct {
	InternalURL    string
	WebhookSecret  string
	SerpAPIKey     string
	DailySearchCap int
	MaxBatchSize   int
	Timeout        time.Duration
	ProviderDelay  time.Duration
	IsTesting      bool
}

type Services struct {
	SwaggerEnabled bool
	Auth           AuthConfig
	GoogleAuth     GoogleAuthConfig
	Billing        BillingConfig
	AI             AIConfig
	Scraper        ScraperConfig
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

	defaultWebhookSecret := "dev-webhook-secret"
	if isProd {
		defaultWebhookSecret = ""
	}

	aiTimeoutSec := env.Int("AI_TIMEOUT_SECONDS", 45)
	if aiTimeoutSec <= 0 {
		aiTimeoutSec = 45
	}

	dailySearchCap := env.Int("SCRAPER_DAILY_SEARCH_CAP", 10)
	if dailySearchCap <= 0 {
		dailySearchCap = 10
	}

	providerDelay := 2 * time.Second
	if env.String("APP_ENV", "") == string(config.Testing) {
		providerDelay = 0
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
		Billing: BillingConfig{
			Provider:      cmp.Or(env.String("BILLING_PROVIDER", "sandbox"), "sandbox"),
			GatewayURL:    env.String("BILLING_GATEWAY_URL", ""),
			GatewayKey:    env.String("BILLING_GATEWAY_KEY", ""),
			WebhookSecret: env.String("BILLING_WEBHOOK_SECRET", defaultWebhookSecret),
			Timeout:       10 * time.Second,
		},
		AI: AIConfig{
			BaseURL:                     cmp.Or(env.String("AI_BASE_URL", "https://openrouter.ai/api/v1"), "https://openrouter.ai/api/v1"),
			APIKey:                      env.String("AI_API_KEY", ""),
			Model:                       env.String("AI_MODEL", ""),
			DeepModel:                   env.String("AI_DEEP_MODEL", ""),
			Timeout:                     time.Duration(aiTimeoutSec) * time.Second,
			StandardInputMicroUSDPer1M:  positiveInt64Or(int64(env.Int("AI_STANDARD_INPUT_MICRO_USD_PER_1M", 150_000)), 150_000),
			StandardOutputMicroUSDPer1M: positiveInt64Or(int64(env.Int("AI_STANDARD_OUTPUT_MICRO_USD_PER_1M", 600_000)), 600_000),
			DeepInputMicroUSDPer1M:      positiveInt64Or(int64(env.Int("AI_DEEP_INPUT_MICRO_USD_PER_1M", 3_000_000)), 3_000_000),
			DeepOutputMicroUSDPer1M:     positiveInt64Or(int64(env.Int("AI_DEEP_OUTPUT_MICRO_USD_PER_1M", 15_000_000)), 15_000_000),
		},
		Scraper: ScraperConfig{
			InternalURL:    strings.TrimRight(strings.TrimSpace(env.String("SCRAPER_INTERNAL_URL", "")), "/"),
			WebhookSecret:  env.String("SCRAPER_WEBHOOK_SECRET", defaultWebhookSecret),
			SerpAPIKey:     env.String("SCRAPER_SERPAPI_KEY", ""),
			DailySearchCap: dailySearchCap,
			MaxBatchSize:   100,
			Timeout:        15 * time.Second,
			ProviderDelay:  providerDelay,
			IsTesting:      env.String("APP_ENV", "") == string(config.Testing),
		},
	}
}

func From(ctx context.Context) *Services {
	return laravel.ServicesOf[*Services](ctx)
}

func positiveInt64Or(v, fallback int64) int64 {
	if v > 0 {
		return v
	}
	return fallback
}
