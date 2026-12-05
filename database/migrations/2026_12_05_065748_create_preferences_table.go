package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createPreferencesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "preferences", func(table *schema.Blueprint) {
		table.UUID("user_id").Primary()
		table.Timestamp("updated_at")
	}); err != nil {
		return err
	}

	// Add foreign key via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE preferences
		ADD CONSTRAINT fk_preferences_user_id FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
	`); err != nil {
		return err
	}

	// Add text[] array and JSONB columns via raw SQL (Blueprint may not support array types)
	if _, err := db.Exec(ctx, `
		ALTER TABLE preferences
		ADD COLUMN target_roles text[] DEFAULT '{}',
		ADD COLUMN work_models text[] DEFAULT '{}'
	`); err != nil {
		return err
	}

	// Add JSONB and numeric columns
	if _, err := db.Exec(ctx, `
		ALTER TABLE preferences
		ADD COLUMN locations jsonb DEFAULT 'null'::jsonb,
		ADD COLUMN salary_min bigint,
		ADD COLUMN salary_max bigint,
		ADD COLUMN currency varchar
	`); err != nil {
		return err
	}

	// Convert updated_at to timestamptz
	if err := setTimestamptz(ctx, "preferences", "updated_at"); err != nil {
		return err
	}

	return nil
}
