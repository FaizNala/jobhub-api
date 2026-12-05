package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createApplicationEventsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "application_events", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("application_id")
		table.String("type")
		table.String("from_stage").Nullable()
		table.String("to_stage").Nullable()
		table.Timestamp("created_at")
	}); err != nil {
		return err
	}

	// Add foreign key via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE application_events
		ADD CONSTRAINT fk_application_events_application_id FOREIGN KEY (application_id) REFERENCES applications(id) ON DELETE CASCADE
	`); err != nil {
		return err
	}

	// Add JSONB payload column
	if _, err := db.Exec(ctx, `
		ALTER TABLE application_events ADD COLUMN payload jsonb DEFAULT 'null'::jsonb
	`); err != nil {
		return err
	}

	// Convert created_at to timestamptz
	if err := setTimestamptz(ctx, "application_events", "created_at"); err != nil {
		return err
	}

	// Index for efficient event queries
	if _, err := db.Exec(ctx, `CREATE INDEX idx_application_events_app_created ON application_events(application_id, created_at)`); err != nil {
		return err
	}

	return nil
}
