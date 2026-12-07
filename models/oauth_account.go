package models

import "time"

const ProviderGoogle = "google"

type OAuthAccount struct {
	ID         int64     `json:"id"`
	UserID     int64     `json:"user_id"`
	Provider   string    `json:"provider"`
	ProviderID string    `json:"-"`
	AvatarURL  *string   `json:"avatar_url"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`

	User *User `json:"user,omitzero" model:"belongs_to"`
}

func (OAuthAccount) TableName() string {
	return "oauth_accounts"
}
