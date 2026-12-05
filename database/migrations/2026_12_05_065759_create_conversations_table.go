package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createConversationsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "conversations", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("user_id")
		table.UUID("model_id").Nullable()
		table.String("title").Nullable()
		table.Timestamp("last_message_at").Nullable()
		table.Timestamp("archived_at").Nullable()
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Add foreign keys via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE conversations
		ADD CONSTRAINT fk_conversations_user_id FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
		ADD CONSTRAINT fk_conversations_model_id FOREIGN KEY (model_id) REFERENCES ai_models(id) ON DELETE SET NULL
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "conversations", "last_message_at", "archived_at", "created_at", "updated_at"); err != nil {
		return err
	}

	// Index for user conversations ordered by recency
	if _, err := db.Exec(ctx, `CREATE INDEX idx_conversations_user_recent ON conversations(user_id, last_message_at DESC)`); err != nil {
		return err
	}

	return nil
}
