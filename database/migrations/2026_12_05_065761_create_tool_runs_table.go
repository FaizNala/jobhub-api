package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createToolRunsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "tool_runs", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("message_id")
		table.String("tool")
		table.String("status")
		table.Integer("latency_ms").Nullable()
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Add foreign key via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE tool_runs
		ADD CONSTRAINT fk_tool_runs_message_id FOREIGN KEY (message_id) REFERENCES messages(id) ON DELETE CASCADE
	`); err != nil {
		return err
	}

	// Add JSONB input/output columns
	if _, err := db.Exec(ctx, `
		ALTER TABLE tool_runs
		ADD COLUMN input jsonb DEFAULT 'null'::jsonb,
		ADD COLUMN output jsonb DEFAULT 'null'::jsonb
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "tool_runs", "created_at", "updated_at"); err != nil {
		return err
	}

	return nil
}
