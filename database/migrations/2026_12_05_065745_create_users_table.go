package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createUsersTable(ctx context.Context) error {
	if err := schema.Create(ctx, "users", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.String("email").Unique()
		table.String("name")
		table.String("locale").Default("id")
		table.String("country").Nullable()
		table.String("timezone").Default("UTC")
		table.Timestamps()
		table.SoftDeletes()
	}); err != nil {
		return err
	}

	// Convert email column to case-insensitive via collation
	if _, err := db.Exec(ctx, `
		ALTER TABLE users ALTER COLUMN email SET DATA TYPE text COLLATE "C" USING LOWER(email)
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "users", "created_at", "updated_at", "deleted_at"); err != nil {
		return err
	}

	// Create index for deleted_at (soft delete queries)
	if _, err := db.Exec(ctx, `CREATE INDEX idx_users_deleted_at ON users(deleted_at)`); err != nil {
		return err
	}

	return nil
}
