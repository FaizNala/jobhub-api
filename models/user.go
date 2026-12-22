package models

import (
	"context"
	"time"

	"go.laravel.com/auth"
)

type User struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	Email           string     `json:"email"`
	EmailVerifiedAt *time.Time `json:"email_verified_at"`
	Password        *string    `json:"-"`
	RememberToken   *string    `json:"-"`
	AvatarURL       *string    `json:"avatar_url"`
	IsAdmin         bool       `json:"is_admin,omitempty" db:",default"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`

	OAuthAccounts []OAuthAccount    `json:"oauth_accounts,omitzero" model:"has_many"`
	Subscription  *UserSubscription `json:"subscription,omitzero" model:"has_one"`
	CreditWallet  *CreditWallet     `json:"credit_wallet,omitzero" model:"has_one"`
}

func CurrentUser(ctx context.Context) *User {
	return auth.User[User](ctx)
}
