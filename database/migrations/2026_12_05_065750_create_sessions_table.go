package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createSessionsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "sessions", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("user_id")
		table.String("refresh_hash")
		table.String("device").Nullable()
		table.Timestamp("expires_at").Nullable()
		table.Timestamp("revoked_at").Nullable()
		table.Timestamp("created_at")
	}); err != nil {
		return err
	}

	// Add foreign key via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE sessions
		ADD CONSTRAINT fk_sessions_user_id FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "sessions", "expires_at", "revoked_at", "created_at"); err != nil {
		return err
	}

	// Index for user_id lookups
	if _, err := db.Exec(ctx, `CREATE INDEX idx_sessions_user_id ON sessions(user_id)`); err != nil {
		return err
	}

	return nil
}
