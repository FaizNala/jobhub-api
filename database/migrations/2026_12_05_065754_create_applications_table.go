package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createApplicationsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "applications", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("user_id")
		table.UUID("job_id")
		table.UUID("resume_id").Nullable()
		table.String("stage")
		table.String("apply_method").Nullable()
		table.Timestamp("applied_at").Nullable()
		table.Timestamp("next_event_at").Nullable()
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Add foreign keys and composite unique constraint via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE applications
		ADD CONSTRAINT fk_applications_user_id FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
		ADD CONSTRAINT fk_applications_job_id FOREIGN KEY (job_id) REFERENCES jobs(id) ON DELETE CASCADE,
		ADD CONSTRAINT fk_applications_resume_id FOREIGN KEY (resume_id) REFERENCES resumes(id) ON DELETE SET NULL,
		ADD CONSTRAINT uk_applications_user_job UNIQUE (user_id, job_id)
	`); err != nil {
		return err
	}

	// Add notes column via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE applications ADD COLUMN notes text
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "applications", "applied_at", "next_event_at", "created_at", "updated_at"); err != nil {
		return err
	}

	// Index for user_id and stage queries
	if _, err := db.Exec(ctx, `CREATE INDEX idx_applications_user_stage ON applications(user_id, stage)`); err != nil {
		return err
	}

	return nil
}
