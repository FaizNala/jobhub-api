package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createAiModelsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "ai_models", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.String("provider")
		table.String("model_key")
		table.String("display_name")
		table.String("tier")
		table.Integer("context_window")
		table.Integer("max_output_tokens")
		table.Boolean("supports_cache").Default(false)
		table.Boolean("is_active").Default(true)
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Add composite unique constraint via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE ai_models ADD CONSTRAINT uk_ai_models_provider_key UNIQUE (provider, model_key)
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "ai_models", "created_at", "updated_at"); err != nil {
		return err
	}

	return nil
}
