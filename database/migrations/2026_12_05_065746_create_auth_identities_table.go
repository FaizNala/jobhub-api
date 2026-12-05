package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createAuthIdentitiesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "auth_identities", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("user_id")
		table.String("provider")
		table.String("provider_uid")
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Add foreign key and composite unique constraint via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE auth_identities
		ADD CONSTRAINT fk_auth_identities_user_id FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
		ADD CONSTRAINT uk_auth_identities_provider UNIQUE (provider, provider_uid)
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "auth_identities", "created_at", "updated_at"); err != nil {
		return err
	}

	return nil
}
