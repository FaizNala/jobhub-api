package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createIntegrationsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "integrations", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("user_id")
		table.String("provider")
		table.String("status")
		table.Timestamp("last_synced_at").Nullable()
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Add foreign key and composite unique constraint via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE integrations
		ADD CONSTRAINT fk_integrations_user_id FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
		ADD CONSTRAINT uk_integrations_user_provider UNIQUE (user_id, provider)
	`); err != nil {
		return err
	}

	// Add text[] array and bytea columns
	if _, err := db.Exec(ctx, `
		ALTER TABLE integrations
		ADD COLUMN scopes text[] DEFAULT '{}',
		ADD COLUMN token_enc bytea
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "integrations", "last_synced_at", "created_at", "updated_at"); err != nil {
		return err
	}

	return nil
}
