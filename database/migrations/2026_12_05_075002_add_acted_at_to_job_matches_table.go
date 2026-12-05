package migrations

import (
	"context"

	"go.laravel.com/db"
)

func addActedAtToJobMatchesTable(ctx context.Context) error {
	// Add acted_at column untuk tracking waktu terakhir swipe (untuk Undo feature)
	if _, err := db.Exec(ctx, `
		ALTER TABLE job_matches ADD COLUMN acted_at timestamptz
	`); err != nil {
		return err
	}

	// Create index untuk efficient Undo queries
	if _, err := db.Exec(ctx, `
		CREATE INDEX idx_job_matches_user_acted_at ON job_matches(user_id, acted_at DESC)
	`); err != nil {
		return err
	}

	return nil
}
