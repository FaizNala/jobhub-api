package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createMessagesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "messages", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("conversation_id")
		table.String("role")
		table.Timestamp("created_at")
	}); err != nil {
		return err
	}

	// Add foreign key via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE messages
		ADD CONSTRAINT fk_messages_conversation_id FOREIGN KEY (conversation_id) REFERENCES conversations(id) ON DELETE CASCADE
	`); err != nil {
		return err
	}

	// Add JSONB content column
	if _, err := db.Exec(ctx, `
		ALTER TABLE messages ADD COLUMN content jsonb DEFAULT 'null'::jsonb
	`); err != nil {
		return err
	}

	// Convert created_at to timestamptz
	if err := setTimestamptz(ctx, "messages", "created_at"); err != nil {
		return err
	}

	// Index for conversation message queries
	if _, err := db.Exec(ctx, `CREATE INDEX idx_messages_conversation_created ON messages(conversation_id, created_at)`); err != nil {
		return err
	}

	return nil
}
