package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createEmailSignalsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "email_signals", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("user_id")
		table.UUID("application_id").Nullable()
		table.String("gmail_msg_id")
		table.String("sender")
		table.String("category")
		table.String("detected_stage").Nullable()
		table.Boolean("confirmed").Default(false)
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Add foreign keys and composite unique constraint via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE email_signals
		ADD CONSTRAINT fk_email_signals_user_id FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
		ADD CONSTRAINT fk_email_signals_application_id FOREIGN KEY (application_id) REFERENCES applications(id) ON DELETE SET NULL,
		ADD CONSTRAINT uk_email_signals_user_gmail_msg UNIQUE (user_id, gmail_msg_id)
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "email_signals", "created_at", "updated_at"); err != nil {
		return err
	}

	return nil
}
