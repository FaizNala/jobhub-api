package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createAiFeatureConfigsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "ai_feature_configs", func(table *schema.Blueprint) {
		table.String("feature").Primary()
		table.UUID("model_id")
		table.Integer("max_input_tokens")
		table.Integer("max_output_tokens")
		table.Boolean("cache_enabled").Default(false)
		table.BigInteger("min_charge_units").Default(0)
		table.Boolean("is_billable").Default(true)
		table.Timestamp("updated_at")
	}); err != nil {
		return err
	}

	// Add foreign key via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE ai_feature_configs
		ADD CONSTRAINT fk_ai_feature_configs_model_id FOREIGN KEY (model_id) REFERENCES ai_models(id) ON DELETE SET NULL
	`); err != nil {
		return err
	}

	// Convert updated_at to timestamptz
	if err := setTimestamptz(ctx, "ai_feature_configs", "updated_at"); err != nil {
		return err
	}

	// Add constraints for token limits
	if _, err := db.Exec(ctx, `
		ALTER TABLE ai_feature_configs ADD CONSTRAINT check_token_limits
		CHECK (max_input_tokens > 0 AND max_output_tokens > 0)
	`); err != nil {
		return err
	}

	// Add column comment
	if _, err := db.Exec(ctx, `
		COMMENT ON COLUMN ai_feature_configs.max_input_tokens IS 'Maximum input tokens for this feature; must be <= ai_models.context_window (validation in application)'
	`); err != nil {
		return err
	}

	return nil
}
