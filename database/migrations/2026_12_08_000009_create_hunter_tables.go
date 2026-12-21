package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createHunterTables(ctx context.Context) error {
	if err := schema.Create(ctx, "hunter_sessions", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.String("title").Default("New Hunt")
		table.Text("last_snippet").Nullable()
		table.Integer("jobs_found_count").Default(0)
		table.JSONB("focus_context").Nullable()
		table.Timestamps()

		table.Index("user_id", "updated_at")
	}); err != nil {
		return err
	}

	return schema.Create(ctx, "hunter_messages", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("session_id").References("hunter_sessions").CascadeOnDelete()
		table.String("role")
		table.Text("content")
		table.JSONB("steps").Default("[]")
		table.JSONB("jobs").Default("[]")
		table.JSONB("suggested_prompts").Default("[]")
		table.JSONB("context_meta").Nullable()
		table.BigInteger("hold_id").Nullable()
		table.String("model_used").Nullable()
		table.BigInteger("prompt_tokens").Default(0)
		table.BigInteger("completion_tokens").Default(0)
		table.BigInteger("cached_tokens").Default(0)
		table.BigInteger("cost_micro_usd").Default(0)
		table.String("idempotency_key").Nullable()
		table.Timestamps()

		table.Unique("session_id", "idempotency_key")
		table.Index("session_id", "id")
	})
}
