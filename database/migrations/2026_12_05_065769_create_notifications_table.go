package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createNotificationsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "notifications", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("user_id")
		table.String("type")
		table.Timestamp("sent_at").Nullable()
		table.Timestamp("read_at").Nullable()
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Add foreign key via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE notifications
		ADD CONSTRAINT fk_notifications_user_id FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
	`); err != nil {
		return err
	}

	// Add JSONB payload column
	if _, err := db.Exec(ctx, `
		ALTER TABLE notifications ADD COLUMN payload jsonb DEFAULT 'null'::jsonb
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "notifications", "sent_at", "read_at", "created_at", "updated_at"); err != nil {
		return err
	}

	return nil
}
