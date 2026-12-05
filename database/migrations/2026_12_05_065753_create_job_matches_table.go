package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createJobMatchesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "job_matches", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("user_id")
		table.UUID("job_id")
		table.Decimal("score", 5, 2)
		table.Date("deck_date")
		table.String("status").Default("pending")
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Add foreign keys and composite unique constraint via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE job_matches
		ADD CONSTRAINT fk_job_matches_user_id FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
		ADD CONSTRAINT fk_job_matches_job_id FOREIGN KEY (job_id) REFERENCES jobs(id) ON DELETE CASCADE,
		ADD CONSTRAINT uk_job_matches_user_job UNIQUE (user_id, job_id)
	`); err != nil {
		return err
	}

	// Add JSONB reasons column
	if _, err := db.Exec(ctx, `
		ALTER TABLE job_matches ADD COLUMN reasons jsonb DEFAULT 'null'::jsonb
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "job_matches", "created_at", "updated_at"); err != nil {
		return err
	}

	// Index for efficient deck queries: (user_id, deck_date, status)
	if _, err := db.Exec(ctx, `CREATE INDEX idx_job_matches_deck ON job_matches(user_id, deck_date, status)`); err != nil {
		return err
	}

	return nil
}
