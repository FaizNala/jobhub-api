package models

import (
	"context"
	"database/sql"
	"time"

	"go.laravel.com/auth"
)

type User struct {
	ID        string         `json:"id" db:"id"`
	Email     string         `json:"email" db:"email"`
	Name      string         `json:"name" db:"name"`
	Locale    string         `json:"locale" db:"locale"`
	Country   sql.NullString `json:"country" db:"country"`
	Timezone  string         `json:"timezone" db:"timezone"`
	CreatedAt time.Time      `json:"created_at" db:"created_at"`
	UpdatedAt time.Time      `json:"updated_at" db:"updated_at"`
	DeletedAt sql.NullTime   `json:"deleted_at" db:"deleted_at"`
}

// CurrentUser returns the authenticated user from context
func CurrentUser(ctx context.Context) *User {
	return auth.User[User](ctx)
}

// IsDeleted checks if user is soft-deleted
func (u *User) IsDeleted() bool {
	return u.DeletedAt.Valid
}

type UserJSON struct {
	ID       string `json:"id"`
	Email    string `json:"email"`
	Name     string `json:"name"`
	Locale   string `json:"locale"`
	Timezone string `json:"timezone"`
}

// ToJSON converts User to JSON response
func (u *User) ToJSON() UserJSON {
	return UserJSON{
		ID:       u.ID,
		Email:    u.Email,
		Name:     u.Name,
		Locale:   u.Locale,
		Timezone: u.Timezone,
	}
}

