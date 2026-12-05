package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createLoginCodesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "login_codes", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.String("email")
		table.String("code_hash")
		table.Timestamp("expires_at")
		table.Integer("attempts").Default(0)
		table.Timestamp("consumed_at").Nullable()
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "login_codes", "expires_at", "consumed_at", "created_at", "updated_at"); err != nil {
		return err
	}

	// Index for efficient lookups
	if _, err := db.Exec(ctx, `CREATE INDEX idx_login_codes_email_created ON login_codes(email, created_at)`); err != nil {
		return err
	}

	return nil
}
