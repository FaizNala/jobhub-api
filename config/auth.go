package config

import (
	"time"
)

// Auth configuration
type Auth struct {
	JWTSecret              string
	AccessTokenExpiry      time.Duration
	RefreshTokenExpiry     time.Duration
	LoginCodeExpiry        time.Duration
	MaxLoginAttempts       int
	WelcomeCreditUnits     int64
}

// OAuth providers configuration
type OAuth struct {
	GoogleClientID string
	AppleKeyID     string
	AppleTeamID    string
	AppleKeyPath   string
}

// API configuration
type API struct {
	Version          string
	Timezone         string
	DeckQuotaPerDay  int
	SessionsPageSize int
}

// Mailer configuration (from env)
type Mail struct {
	From string
	Driver string // log, smtp, sendgrid, resend
}

// Get default config (should be called from bootstrap with env vars)
func DefaultAuth() Auth {
	return Auth{
		AccessTokenExpiry:  15 * time.Minute,
		RefreshTokenExpiry: 7 * 24 * time.Hour,
		LoginCodeExpiry:    10 * time.Minute,
		MaxLoginAttempts:   5,
		WelcomeCreditUnits: 0, // Default no welcome credit
	}
}

func DefaultAPI() API {
	return API{
		Version:          "v1",
		Timezone:         "UTC",
		DeckQuotaPerDay:  20,
		SessionsPageSize: 50,
	}
}
